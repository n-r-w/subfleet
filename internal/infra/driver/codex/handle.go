package codex

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/launch"
	codexquota "github.com/n-r-w/subfleet/internal/infra/driver/codex/quota"
	codexsession "github.com/n-r-w/subfleet/internal/infra/driver/codex/session"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/settlement"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/submission"
	"github.com/n-r-w/subfleet/internal/infra/driver/common"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// handle owns the native process and its serialized protocol loop.
type handle struct {
	// process owns the spawned Codex app-server subprocess and stdio pipes.
	process *proc.Process
	// commands serializes caller operations into the protocol loop goroutine.
	commands chan command
	// frames delivers decoded JSON-RPC envelopes from scan to the protocol loop.
	frames chan framing.Envelope
	// scanDone closes after scan finishes reading stdout and stores scanErr.
	scanDone chan struct{}
	// done closes after the protocol loop exits and stores endErr.
	done chan struct{}
	// cancel terminates scan and the protocol loop on Close.
	cancel context.CancelFunc
	// request holds the launch identity and epoch bound to this handle.
	request executionuc.LaunchRequest
	// events is the outbound driver event stream owned by the caller.
	events  chan<- executionuc.DriverEvent
	scanErr error // scanErr is published by closing frames.
	endErr  error // endErr is published by closing done.
}

// Verify the handle satisfies the execution contracts for managed sessions.
var (
	_ executionuc.AgentHandle      = (*handle)(nil)
	_ executionuc.ManagedSteerer   = (*handle)(nil)
	_ executionuc.ManagedSelector  = (*handle)(nil)
	_ executionuc.ManagedCompactor = (*handle)(nil)
)

// command holds one worker operation and an ordered reply after its observations.
type command struct {
	// ctx bounds the caller's RPC wait for this operation.
	ctx context.Context
	// kind selects which protocol loop branch executes this command.
	kind commandKind
	// backendID carries the saved native thread ID for resumeCommand.
	backendID string
	// input carries text and image payloads for submitCommand or steerCommand.
	input executionuc.Input
	// action carries the steering text and attempt identity for steerCommand.
	action chat.Action
	// selection carries the requested model and thinking effort for settingsCommand.
	selection chat.Selection
	// result receives the command's ordered reply and any drained events.
	result chan commandResult
}

// commandKind identifies which operation the protocol loop owns.
type commandKind uint8

const (
	resumeCommand    commandKind = iota // resumeCommand negotiates and verifies a saved thread.
	submitCommand                       // submitCommand acquires as needed and submits the prompt.
	steerCommand                        // steerCommand submits guidance into the active turn.
	settingsCommand                     // settingsCommand updates model and thinking on an idle thread.
	interruptCommand                    // interruptCommand drains an identified active turn.
	compactCommand                      // compactCommand rewrites context without a user turn.
)

// commandResult carries the final drain and original cause back to the worker.
type commandResult struct {
	// drained holds events collected during an explicit interrupt drain.
	drained []executionuc.DriverEvent
	// err is the command outcome, if any.
	err error
}

// protocol is the sole owner of RPC correlation, native identity and emitted event order.
type protocol struct {
	// handle owns the underlying subprocess, channels, and outbound event stream.
	handle *handle
	// plan holds the resolved launch settings and optional managed bridge configuration.
	plan launch.Plan
	// ops holds the version-routed lifecycle callbacks for this session.
	ops operations
	// transport manages correlated JSON-RPC framing over the app-server pipes.
	transport codexsession.Transport
	// submission tracks turn submission, steering, and interruption state.
	submission submission.State
	// active tracks observations for the currently executing native turn.
	active settlement.ObservedTurn
	// thread is the acquired native Codex thread identifier.
	thread string
	// seen records native turn IDs already accepted to reject duplicates.
	seen map[string]struct{}
	// uncertain retains an ambiguous submission error that fences further turns.
	uncertain error
	// loss retains the terminal transport or process failure, if observed.
	loss error
	// draining routes emitted events into drained during an explicit interrupt.
	draining bool
	// drained accumulates events emitted while draining is true.
	drained []executionuc.DriverEvent
}

// startHandle starts the stdout decoder and the protocol owner for one process.
func startHandle(
	ctx context.Context, process *proc.Process, plan launch.Plan, req executionuc.LaunchRequest,
	events chan<- executionuc.DriverEvent, ops operations,
) *handle {
	ctx, cancel := context.WithCancel(ctx)
	h := &handle{
		process:  process,
		commands: make(chan command),
		frames:   make(chan framing.Envelope),
		scanDone: make(chan struct{}),
		done:     make(chan struct{}),
		cancel:   cancel,
		request:  req,
		events:   events,
		scanErr:  nil,
		endErr:   nil,
	}
	go h.scan(ctx)
	go h.run(ctx, plan, ops)
	return h
}

// ConfirmResume acquires only the saved native thread before any follow-up is submitted.
func (h *handle) ConfirmResume(ctx context.Context, req executionuc.LaunchRequest) error {
	return h.execute(ctx, resumeCommand, req.BackendID, executionuc.Input{}).err
}

// Submit returns only after a correlated response commits acceptance or failure.
func (h *handle) Submit(ctx context.Context, input executionuc.Input, _ bool) error {
	return h.execute(ctx, submitCommand, "", input).err
}

// Steer never competes with the ordinary submission path.
func (h *handle) Steer(ctx context.Context, action chat.Action, images []chat.ImageInput) error {
	var input executionuc.Input
	input.Images = images
	return h.runCommand(ctx, command{
		kind:      steerCommand,
		action:    action,
		selection: chat.Selection{},
		ctx:       ctx,
		backendID: "",
		input:     input,
		result:    nil,
	}).err
}

// SelectSettings serializes native changes on the idle thread.
func (h *handle) SelectSettings(ctx context.Context, choice chat.Selection) error {
	return h.runCommand(ctx, command{
		kind:      settingsCommand,
		selection: choice,
		action:    chat.Action{},
		ctx:       ctx,
		backendID: "",
		input:     executionuc.Input{},
		result:    nil,
	}).err
}

// Compact serializes a native context rewrite on the acquired thread.
func (h *handle) Compact(ctx context.Context) error {
	return h.execute(ctx, compactCommand, "", executionuc.Input{}).err
}

// Interrupt drains final observations separately from its control acknowledgment.
func (h *handle) Interrupt(ctx context.Context) ([]executionuc.DriverEvent, error) {
	result := h.execute(ctx, interruptCommand, "", executionuc.Input{})
	return result.drained, result.err
}

// Close cancels dispatch and releases the exact owned process and pipes.
func (h *handle) Close() error {
	h.cancel()
	err := h.process.Close()
	<-h.done
	<-h.scanDone
	return err
}

// execute hands a command to its owner and waits for its bounded, ordered return.
func (h *handle) execute(
	ctx context.Context,
	kind commandKind,
	backendID string,
	input executionuc.Input,
) commandResult {
	return h.runCommand(ctx, command{
		kind:      kind,
		input:     input,
		backendID: backendID,
		selection: chat.Selection{},
		action:    chat.Action{},
		ctx:       ctx,
		result:    nil,
	})
}

// runCommand dispatches a command and waits for ordered observations before returning.
func (h *handle) runCommand(ctx context.Context, cmd command) commandResult {
	if cmd.kind != compactCommand {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, framing.RPCTimeout)
		defer cancel()
	}
	cmd.ctx = ctx
	cmd.result = make(chan commandResult, 1)
	select {
	case h.commands <- cmd:
		return <-cmd.result
	case <-h.done:
		return commandResult{
			drained: nil,
			err:     h.endErr,
		}
	case <-ctx.Done():
		return commandResult{
			drained: nil,
			err:     ctx.Err(),
		}
	}
}

// scan decodes LF-framed Codex messages and skips stdout that is not a JSON-RPC envelope.
func (h *handle) scan(ctx context.Context) {
	defer close(h.scanDone)
	defer close(h.frames)
	for line, readErr := range common.StdoutLines(h.process.Output) {
		if readErr != nil {
			h.scanErr = readErr
			return
		}
		var frame framing.Envelope
		if err := json.Unmarshal(line, &frame); err != nil ||
			(frame.Version != "" && frame.Version != framing.RPCVersion) {
			continue
		}
		select {
		case h.frames <- frame:
		case <-ctx.Done():
			return
		}
	}
}

// run keeps observation active even when the session worker is idle.
func (h *handle) run(ctx context.Context, plan launch.Plan, ops operations) {
	defer close(h.done)
	s := protocol{
		handle:     h,
		plan:       plan,
		ops:        ops,
		transport:  codexsession.Transport{},
		submission: submission.State{},
		active:     settlement.ObservedTurn{},
		thread:     "",
		seen:       make(map[string]struct{}),
		uncertain:  nil,
		loss:       nil,
		draining:   false,
		drained:    nil,
	}
	s.transport = codexsession.Transport{
		Process:       h.process,
		Frames:        h.frames,
		ReadScanErr:   func() error { return h.scanErr },
		AnswerRequest: ops.answerRequest,
		OnLoss:        func(err error) { s.loss = err },
		OnUsage:       nil,
		OnRateLimits:  nil,
	}
	if ops.loadQuotaPush != nil {
		subscriptionID := codexquota.ResolveEnv(plan.Env).SubscriptionID
		s.transport.OnRateLimits = func(obsCtx context.Context, raw jsontext.Value) error {
			sink := ops.loadQuotaPush()
			if sink == nil {
				return nil
			}
			obs, err := codexquota.DecodeRateLimitsNotification(subscriptionID, raw, time.Now().UTC())
			if err != nil {
				const (
					warnMsg           = "Ignoring malformed Codex rate limits notification"
					logKeySubID       = "subscription_id"
					logKeyPushFailure = "error"
				)
				slog.WarnContext(obsCtx, warnMsg, logKeySubID, subscriptionID, logKeyPushFailure, err)
				return nil
			}
			sink(obs)
			return nil
		}
	}
	if plan.Bridge.IsSome() {
		s.transport.OnUsage = s.emit
	}
	s.submission = submission.State{
		Transport: &s.transport,
		Guidance:  submission.Guidance{},
		Plan:      plan.Snapshot,
		Request:   h.request,
		Events:    h.events,
		Thread:    &s.thread,
		Seen:      s.seen,
		Uncertain: &s.uncertain,
		Loss:      &s.loss,
		Drained:   &s.drained,
		Acquire:   func(cmdCtx context.Context, saved string) error { return s.ops.acquire(&s, cmdCtx, saved) },
		Callbacks: submission.TurnCallbacks{
			StartTurn:        s.active.StartTurn,
			StartManagedTurn: s.active.StartManagedTurn,
			ActiveTurnID:     s.active.ActiveTurnID,
			MarkPartitioned:  s.active.MarkPartitioned,
			MarkTerminalOnly: s.active.MarkTerminalOnly,
			AdvanceSegment:   s.active.AdvanceSegment,
			ClearTurn:        s.active.ClearTurn,
			Observe: func(obsCtx context.Context, frame framing.Envelope) error {
				return s.ops.observe(&s, obsCtx)(frame)
			},
		},
	}
	for s.loss == nil && ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case frame, open := <-h.frames:
			if open {
				s.dispatchIdle(ctx, frame)
			} else {
				s.loss = h.process.ExitCause(ctx, h.scanErr)
			}
			s.reportLoss(ctx)
		case cmd := <-h.commands:
			err := s.execute(ctx, cmd)
			s.reportLoss(ctx)
			cmd.result <- commandResult{
				drained: s.drained,
				err:     err,
			}
			s.draining, s.drained = false, nil
		}
	}
	h.endErr = errors.Join(s.loss, ctx.Err())
}

// execute runs one command on the sole owner of the app-server connection.
func (s *protocol) execute(handleCtx context.Context, cmd command) error {
	switch cmd.kind {
	case resumeCommand:
		if s.thread == "" {
			err := s.ops.acquire(s, cmd.ctx, cmd.backendID)
			s.plan.Proof = "" // Discovery no longer needs to redact the launch proof.
			return err
		}
		if s.thread != cmd.backendID {
			return errors.New("managed Codex resume does not match the acquired thread")
		}
	case submitCommand:
		return s.ops.submit(s, handleCtx, cmd.ctx, cmd.input)
	case steerCommand:
		return s.submission.Steer(handleCtx, cmd.ctx, cmd.action, cmd.input.Images, s.active.Attempt())
	case settingsCommand:
		return s.selectSettings(cmd.ctx, cmd.selection)
	case interruptCommand:
		s.draining = true
		return s.ops.interrupt(s, cmd.ctx)
	case compactCommand:
		return s.submission.Compact(handleCtx, cmd.ctx)
	}
	return nil
}

// selectSettings applies a model and effort change only while no native turn is active.
func (s *protocol) selectSettings(ctx context.Context, choice chat.Selection) error {
	if s.active.ActiveTurnID() != "" {
		return executionuc.ErrStaleHandle
	}
	if err := s.transport.Select(ctx, choice); err != nil {
		return err
	}
	s.submission.Plan.Model = choice.Model
	s.submission.Plan.Effort = choice.Thinking
	return nil
}

// dispatchIdle treats an unrecoverable server-request response fault as loss of the protocol.
func (s *protocol) dispatchIdle(ctx context.Context, frame framing.Envelope) {
	if err := s.transport.Dispatch(ctx, frame, s.ops.observe(s, ctx)); err != nil && s.loss == nil && ctx.Err() == nil {
		s.loss = err
	}
}

// reportLoss publishes a stream fault after the command has processed its earlier frames.
func (s *protocol) reportLoss(ctx context.Context) {
	if s.loss == nil || ctx.Err() != nil {
		return
	}
	event := executionuc.NewObservationLostEvent(s.handle.request.Epoch, s.loss)
	if _, reaped := errors.AsType[proc.ProcessExitError](s.loss); reaped {
		event = executionuc.NewExitEvent(s.handle.request.Epoch, s.loss)
	}
	_ = s.emit(ctx, event)
}

// emit preserves order through the live event stream or the explicit stop drain.
func (s *protocol) emit(ctx context.Context, event executionuc.DriverEvent) error {
	if s.draining {
		s.drained = append(s.drained, event)
		return nil
	}
	return event.Publish(ctx, s.handle.events)
}
