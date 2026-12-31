package acp

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/handshake"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/requests"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/submission"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// protocol is the sole owner of ACP JSON-RPC correlation, session state, and ordered DriverEvent emission.
type protocol struct {
	// handle owns the subprocess, channels, and error redaction helpers.
	handle *handle
	// snapshot holds the immutable launch configuration for this session.
	snapshot LaunchSnapshot
	profile  Profile
	session  Session
	// timeouts bounds handshake, session, and cancel RPC waits.
	timeouts timeouts
	// clientVersion is the Subfleet build version reported in initialize.
	clientVersion string
	// nextID allocates monotonically increasing JSON-RPC request IDs.
	nextID int64
	// initialized records whether the initialize handshake has completed for this subprocess.
	initialized bool
	// managedOpened records whether openManaged completed so subsequent stream loss reports to the actor.
	managedOpened bool
	// caps holds negotiated agent capabilities from initialize.
	caps handshake.AgentCapabilities
	// sessionID is the active native ACP session identifier once opened or resumed.
	sessionID    string
	pendingUsage map[string]execution.ContextUsage // Latest context report per candidate before session binding.
	usage        sessionUsageState                 // Cumulative session tokens/cost accumulator and pre-bind buffers.
	// commandActive suppresses ordinary event emission while a native slash command runs.
	commandActive bool
	// suppressUsage drops known-stale usage snapshots during compaction.
	suppressUsage bool
	// items tracks contiguous output block IDs for managed sessions.
	items managedItems
	// options stores the latest advertised ACP session configOptions.
	options  []handshake.ConfigOption
	thinking *thinkingCache
	// modelThinking caches profile-probed thinking tiers per model name.
	modelThinking map[string][]string
	// revision increments each time chat.Capabilities changes.
	revision int64
	// suppressReplay discards replayed history updates during session/load.
	suppressReplay bool
	// coalescer merges streaming chunks and tool state updates.
	coalescer *updates.Coalescer
	// sub tracks active turn, steering, retry, and permission ownership.
	sub submission.State
	// loss records the terminal stream or protocol error once detected.
	loss error
	// draining diverts emitted events into drained during Interrupt.
	draining bool
	// drained collects events captured while draining an interrupted turn.
	drained []executionuc.DriverEvent
	// retryTimer wakes the loop when a scheduled in-turn retry delay expires.
	retryTimer *time.Timer
	// pendingRetry holds the planned retry decision awaiting retryTimer.
	pendingRetry *submission.TurnRetryDecision
}

// run executes the serialized protocol-owner loop until handle context cancellation or stream loss.
func (h *handle) run(
	ctx, effectsCtx context.Context,
	snapshot LaunchSnapshot,
	profile Profile,
	sess Session,
	thinking *thinkingCache,
	limits timeouts,
	clientVersion string,
) {
	defer close(h.done)
	p := newProtocol(h, snapshot, profile, sess, thinking, limits, clientVersion)
	defer p.cancelRetryTimer()
	for p.loss == nil && ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-p.retryChan():
			p.fireRetry(effectsCtx)
		case frame, open := <-h.frames:
			if open {
				p.dispatchFrame(ctx, effectsCtx, frame)
			} else {
				p.cancelRetryTimer()
				p.loss = h.process.ExitCause(ctx, h.scanErr)
			}
			p.reportLoss(ctx)
		case cmd := <-h.commands:
			err := p.runCommand(ctx, cmd)
			p.reportLoss(ctx)
			cmd.result <- commandResult{
				drained: p.drained,
				err:     h.safeError(err),
			}
			p.draining, p.drained = false, nil
		}
	}
	h.endErr = h.safeError(errors.Join(p.loss, ctx.Err()))
}

// runCommand dispatches a caller operation on the sole protocol owner.
func (p *protocol) runCommand(ctx context.Context, cmd command) error {
	switch cmd.kind {
	case initCommand:
		return p.initialize(cmd.ctx)
	case openSessionCommand:
		return p.openNewSession(cmd.ctx)
	case openCommand:
		return p.openManaged(cmd.ctx, cmd.open)
	case nativeCommand:
		return p.command(cmd.ctx, cmd.action)
	case compactCommand:
		// Stop cancels the caller; Close also unblocks compaction while the handle is retiring.
		compactCtx, cancel := context.WithCancel(cmd.ctx)
		defer cancel()
		stop := context.AfterFunc(ctx, cancel)
		defer stop()
		return p.compact(compactCtx)
	case selectCommand:
		return p.selectSettings(cmd.ctx, cmd.choice)
	case steerCommand:
		return p.steer(cmd.ctx, cmd.action, cmd.input.Images)
	case resumeCommand:
		return p.confirmResume(cmd.ctx, cmd.backendID)
	case submitCommand:
		return p.submit(ctx, cmd.ctx, cmd.input)
	case interruptCommand:
		p.draining = true
		return p.interrupt(cmd.ctx)
	default:
		return nil
	}
}

// newProtocol initializes protocol state and binds coalescer and submission callbacks.
func newProtocol(
	h *handle,
	snapshot LaunchSnapshot,
	profile Profile,
	sess Session,
	thinking *thinkingCache,
	limits timeouts,
	clientVersion string,
) *protocol {
	coalescer := updates.NewCoalescer(
		profile.NormalizeToolCall,
		profile.NormalizeToolResult,
		sess.NewBlockFilter,
	)
	var committedUsage execution.SessionUsage
	if baseline, ok := h.request.SessionUsage.Get(); ok && baseline.Valid() {
		committedUsage = baseline
	}
	p := &protocol{
		handle:        h,
		snapshot:      snapshot,
		profile:       profile,
		session:       sess,
		timeouts:      limits,
		clientVersion: clientVersion,
		nextID:        0,
		initialized:   false,
		managedOpened: false,
		caps:          handshake.AgentCapabilities{},
		sessionID:     "",
		pendingUsage:  nil,
		usage: sessionUsageState{
			committed:       committedUsage,
			pendingTurn:     mo.None[execution.SessionUsage](),
			pendingBindCost: nil,
			pendingBindTurn: nil,
		},
		options:        nil,
		thinking:       thinking,
		modelThinking:  nil,
		revision:       0,
		commandActive:  false,
		suppressUsage:  false,
		items:          managedItems{},
		suppressReplay: false,
		coalescer:      coalescer,
		sub:            submission.State{},
		loss:           nil,
		draining:       false,
		drained:        nil,
		retryTimer:     nil,
		pendingRetry:   nil,
	}
	coalescer.StreamChunks = h.proof.IsSome()
	if filter, ok := sess.(StreamFilter); ok {
		coalescer.StreamPrefix = filter.StreamPrefix
	}
	var planRetry submission.TurnRetryPlanner
	if retrier, ok := sess.(TurnRetrier); ok {
		planRetry = func(req submission.TurnRetryRequest) submission.TurnRetryDecision {
			if p.draining {
				return submission.TurnRetryDecision{}
			}
			return retrier.PlanTurnRetry(req)
		}
	}
	p.sub = submission.State{
		Epoch:            h.request.Epoch,
		Managed:          h.proof.IsSome(),
		SupportsSteering: false,
		Instructions:     snapshot.Instructions,
		NativePrompt:     false,
		FirstPromptSent:  false,
		Coalescer:        coalescer,
		Classify:         sess.ClassifyTurn,
		PlanRetry:        planRetry,
		BeforeTurn:       sess.BeforeTurn,
		CloseOpenBlock:   p.closeOpenManagedBlock,
		OnPromptResult:   p.observePromptResult,
		NextID:           p.allocID,
		Write:            h.process.Input,
		Emit:             p.emit,
	}
	return p
}

// allocID allocates the next monotonically increasing JSON-RPC request ID.
func (p *protocol) allocID() int64 {
	p.nextID++
	return p.nextID
}

// resolveInstructionDelivery chooses between profile _meta delivery, standard ACP systemPrompt, or fallback.
func (p *protocol) resolveInstructionDelivery(resuming bool) (
	systemPrompt *handshake.SystemPromptAppend, meta any, native bool,
) {
	meta = p.profile.SessionMeta(p.caps, p.snapshot, resuming)
	if p.profile.SupportsNativeInstructions(p.caps, p.snapshot) {
		return nil, meta, true
	}
	if p.caps.NativeSystemPrompt && p.snapshot.Instructions != "" {
		return handshake.NewSystemPromptAppend(p.snapshot.Instructions), meta, true
	}
	return nil, meta, false
}

// confirmResume initializes ACP and reopens the saved session without starting a turn.
func (p *protocol) confirmResume(cmdCtx context.Context, savedID string) error {
	if p.sessionID != "" {
		if p.sub.Managed && savedID != p.sessionID {
			return executionuc.ErrStaleHandle
		}
		return nil
	}
	if err := p.initialize(cmdCtx); err != nil {
		return err
	}
	sysPrompt, meta, _ := p.resolveInstructionDelivery(true)
	open := func(ctx context.Context) (handshake.SessionResult, error) {
		attemptCtx, cancel := context.WithTimeout(ctx, p.timeouts.Session)
		defer cancel()
		return handshake.ResumeSession(
			attemptCtx,
			p.call,
			savedID,
			p.handle.request.PhysicalCWD,
			sysPrompt,
			meta,
			p.caps,
			p.profile.PreferResume(),
			func(suppress bool) { p.suppressReplay = suppress },
		)
	}
	apply := func(ctx context.Context, res handshake.SessionResult) error {
		if !p.profile.ReapplyOptionsOnResume() {
			return nil
		}
		optionCtx, cancel := context.WithTimeout(ctx, p.timeouts.Session)
		defer cancel()
		return handshake.ApplyOptions(
			optionCtx,
			p.call,
			res.SessionID,
			res.ConfigOptions,
			res.HasConfigOptions,
			p.snapshot.Model,
			p.snapshot.Thinking,
			p.snapshot.Mode,
			p.optionFallbacks(),
		)
	}
	res, err := p.openAndApply(cmdCtx, open, apply)
	if err != nil {
		return err
	}
	p.sessionID = res.SessionID
	p.flushPendingUsage(cmdCtx)
	p.sub.FirstPromptSent = true
	p.sub.SupportsSteering = p.profile.SupportsSteering(p.caps)
	return nil
}

// submit lazily initializes and opens a new session on first prompt, then dispatches or steers.
func (p *protocol) submit(ctx, cmdCtx context.Context, input executionuc.Input) error {
	if p.sessionID == "" {
		if err := p.openNewSession(cmdCtx); err != nil {
			return err
		}
	}
	writeCtx, cancel := context.WithTimeout(cmdCtx, p.timeouts.Session)
	defer cancel()
	profile, ok := p.profile.(CommandProfile)
	command := !p.sub.Managed &&
		((ok && profile.IsCommand(input.Text)) || p.coalescer.IsCommand(p.sessionID, input.Text))
	err := p.sub.Submit(ctx, writeCtx, p.sessionID, input, command)
	if !p.sub.RetryPending() {
		p.cancelRetryTimer()
	}
	if errors.Is(err, framing.ErrWriteFrame) && p.loss == nil {
		p.cancelRetryTimer()
		p.loss = p.withStderr(err)
	}
	return err
}

// openNewSession binds a backend session after applying its initial options.
func (p *protocol) openNewSession(cmdCtx context.Context) error {
	if p.sessionID != "" {
		return nil
	}
	if err := p.initialize(cmdCtx); err != nil {
		return err
	}
	sysPrompt, meta, nativePrompt := p.resolveInstructionDelivery(false)
	open := func(ctx context.Context) (handshake.SessionResult, error) {
		attemptCtx, cancel := context.WithTimeout(ctx, p.timeouts.Session)
		defer cancel()
		return handshake.OpenSession(attemptCtx, p.call, p.handle.request.PhysicalCWD, sysPrompt, meta)
	}
	apply := func(ctx context.Context, res handshake.SessionResult) error {
		optionCtx, cancel := context.WithTimeout(ctx, p.timeouts.Session)
		defer cancel()
		return handshake.ApplyOptions(
			optionCtx, p.call, res.SessionID, res.ConfigOptions, res.HasConfigOptions,
			p.snapshot.Model, p.snapshot.Thinking, p.snapshot.Mode, p.optionFallbacks(),
		)
	}
	res, err := p.openAndApply(cmdCtx, open, apply)
	if err != nil {
		return err
	}
	if emitErr := p.emit(
		cmdCtx,
		executionuc.NewBackendBoundEvent(p.handle.request.Epoch, res.SessionID).ForAttempt(p.handle.request.AttemptID),
	); emitErr != nil {
		return emitErr
	}
	p.sessionID = res.SessionID
	p.flushPendingUsage(cmdCtx)
	p.sub.NativePrompt = nativePrompt
	p.sub.SupportsSteering = p.profile.SupportsSteering(p.caps)
	return nil
}

// openAndApply opens or resumes a session, validates it through SessionValidator when implemented,
// and applies initial options. Callers bound each phase with p.timeouts.Session inside cmdCtx.
func (p *protocol) openAndApply(
	cmdCtx context.Context,
	open func(context.Context) (handshake.SessionResult, error),
	apply func(context.Context, handshake.SessionResult) error,
) (handshake.SessionResult, error) {
	validator, hasValidator := p.session.(SessionValidator)
	if hasValidator {
		validator.BeforeOpenSession()
	}
	res, err := open(cmdCtx)
	if err != nil {
		return handshake.SessionResult{}, err
	}
	if hasValidator {
		if valErr := validator.ValidateOpenedSession(res); valErr != nil {
			return handshake.SessionResult{}, valErr
		}
	}
	if applyErr := apply(cmdCtx, res); applyErr != nil {
		return handshake.SessionResult{}, applyErr
	}
	return res, nil
}

// optionFallbacks returns optional profile-defined configOption fallback IDs keyed by ACP category.
func (p *protocol) optionFallbacks() map[string][]string {
	if ofp, ok := p.profile.(OptionFallbackProfile); ok {
		return ofp.OptionFallbackIDs()
	}
	return nil
}

// initialize performs the bounded ACP initialize handshake once per subprocess.
func (p *protocol) initialize(cmdCtx context.Context) error {
	if p.initialized {
		return nil
	}
	initCtx, cancel := context.WithTimeout(cmdCtx, p.timeouts.Handshake)
	defer cancel()
	caps, err := handshake.Initialize(initCtx, p.call, p.clientVersion, p.profile.ClientCapabilities())
	if err != nil {
		return err
	}
	p.caps = caps
	p.initialized = true
	return nil
}

// interrupt sends session/cancel and drains frames up to the bounded cancellation deadline.
func (p *protocol) interrupt(cmdCtx context.Context) error {
	if p.sub.RetryPending() {
		p.cancelRetryTimer()
		return p.sub.CancelPendingRetry(cmdCtx)
	}
	if !p.sub.InFlight() || p.sessionID == "" {
		return nil
	}
	p.sub.BeginCancel()
	cancelCtx, cancel := context.WithTimeout(cmdCtx, p.timeouts.Cancel)
	defer cancel()
	if err := handshake.CancelNotification(cancelCtx, p.handle.process.Input, p.sessionID); err != nil {
		p.flushPending(cancelCtx)
		p.loss = p.withStderr(err)
		return p.loss
	}
	for p.sub.InFlight() && p.loss == nil {
		select {
		case <-cancelCtx.Done():
			p.flushPending(cancelCtx)
			return p.withStderr(fmt.Errorf("ACP session/cancel wait expired: %w", cancelCtx.Err()))
		case frame, open := <-p.handle.frames:
			if !open {
				p.flushPending(cancelCtx)
				p.loss = p.handle.process.ExitCause(cancelCtx, p.handle.scanErr)
				return p.loss
			}
			p.dispatchFrame(cancelCtx, cancelCtx, frame)
		}
	}
	if p.loss != nil {
		p.flushPending(cancelCtx)
	}
	return p.loss
}

// call writes one synchronous JSON-RPC request and waits for its correlated response under ctx.
func (p *protocol) call(ctx context.Context, method string, params any) (jsontext.Value, error) {
	if err := authorizePreparation(ctx, p.handle.request, p.handle.events); err != nil {
		return nil, err
	}
	return p.rpc(ctx, method, params)
}

// rpc writes a JSON-RPC request and pumps intervening frames until its correlated response arrives.
func (p *protocol) rpc(ctx context.Context, method string, params any) (jsontext.Value, error) {
	id := p.allocID()
	if err := framing.WriteRequest(ctx, p.handle.process.Input, id, method, params); err != nil {
		wrapped := p.withStderr(err)
		p.loss = wrapped
		return nil, wrapped
	}
	for {
		select {
		case <-ctx.Done():
			err := p.withStderr(fmt.Errorf("ACP %s timed out: %w", method, ctx.Err()))
			if p.sub.Managed {
				// A late command or setter could still affect subsequent prompts.
				p.loss = err
			}
			return nil, err
		case frame, open := <-p.handle.frames:
			if !open {
				p.loss = p.handle.process.ExitCause(ctx, p.handle.scanErr)
				return nil, p.loss
			}
			if frame.IsResponse() && framing.IDMatches(frame.ID, id) {
				return frame.Response(method)
			}
			p.dispatchFrame(ctx, ctx, frame)
			if p.loss != nil {
				return nil, p.loss
			}
		}
	}
}

// dispatchFrame routes one incoming JSON-RPC envelope (request, notification, or prompt response).
func (p *protocol) dispatchFrame(ctx, effectsCtx context.Context, frame framing.Envelope) {
	if frame.IsRequest() {
		p.dispatchRequest(ctx, effectsCtx, frame)
		return
	}
	if frame.IsNotification() {
		p.dispatchNotification(ctx, frame)
		return
	}
	if frame.IsResponse() {
		p.dispatchResponse(ctx, frame)
	}
}

// dispatchRequest keeps cancellation replies live when Stop revokes permission grants.
func (p *protocol) dispatchRequest(ctx, effectsCtx context.Context, frame framing.Envelope) {
	replyCtx, cancel := context.WithTimeout(ctx, p.timeouts.Cancel)
	defer cancel()
	grantCtx, stopGrant := context.WithTimeout(effectsCtx, p.timeouts.Cancel)
	defer stopGrant()
	var resolver requests.PermissionResolver
	if !p.draining && !p.sub.Managed {
		resolver = func(req requests.PermissionRequest) requests.PermissionDecision {
			decision := p.profile.ResolvePermission(req)
			if decision.OptionID != "" && p.sub.AuthorizePermission(grantCtx) != nil {
				decision.OptionID = ""
			}
			return decision
		}
	}
	diag, err := requests.Handle(replyCtx, grantCtx, p.handle.process.Input, frame, resolver)
	if p.sub.Managed && !p.draining {
		p.loss = errors.Join(fmt.Errorf("interactive ACP request not supported: %s", frame.Method), err)
		return
	}
	if diag != "" {
		_ = p.emit(ctx, executionuc.NewOutputEvent(p.handle.request.Epoch, execution.Progress{
			NestedTools: nil,
			Background:  false,
			ToolServer:  "",
			ToolOutput:  "",
			Kind:        execution.Diagnostic,
			Text:        diag,
			Tool:        "",
			ToolID:      "",
			Subject:     "",
			Args:        nil,
			Failed:      false,
		}))
	}
	if err != nil && p.loss == nil && ctx.Err() == nil && !errors.Is(err, context.Canceled) {
		p.loss = p.withStderr(err)
	}
}

// dispatchNotification routes one incoming ACP session/update notification through the coalescer.
func (p *protocol) dispatchNotification(ctx context.Context, frame framing.Envelope) {
	if frame.Method != framing.MethodSessionUpdate {
		return
	}
	p.observeUsage(ctx, frame.Params)
	if p.sub.Managed && p.controlUpdate(ctx, frame.Params) {
		return
	}
	if p.commandActive {
		p.coalescer.Handle(frame.Params, true)
		return
	}
	ev := p.coalescer.Handle(frame.Params, !p.suppressReplay && p.sub.InFlight())
	if closed, ok := ev.Closed.Get(); ok {
		if err := p.closeManagedBlock(ctx, closed); err != nil {
			return
		}
	}
	p.sub.NoteOutputs(ev.Outputs, ev.PriorTurns)
	for i := range ev.Outputs {
		outEv := executionuc.NewOutputEvent(p.handle.request.Epoch, ev.Outputs[i])
		outEv.PriorTurns = ev.PriorTurn(i)
		if err := p.emit(ctx, outEv); err != nil {
			return
		}
	}
}

// flushPending emits any buffered text or thinking chunks before terminal loss or cancel drain return.
func (p *protocol) flushPending(ctx context.Context) {
	if !p.sub.InFlight() {
		return
	}
	flushed := p.coalescer.Flush()
	for i := range flushed {
		_ = p.emit(ctx, executionuc.NewOutputEvent(p.handle.request.Epoch, flushed[i]))
	}
}

// withStderr attaches live process stderr diagnostics to timeout or write failure errors.
func (p *protocol) withStderr(err error) error {
	if err == nil || p.handle == nil || p.handle.process == nil {
		return err
	}
	stderr := strings.TrimSpace(p.handle.process.Stderr())
	if stderr == "" {
		return err
	}
	const stderrFormat = "%w\nstderr:\n%s"
	return fmt.Errorf(stderrFormat, err, stderr)
}

// reportLoss flushes pending output and publishes ProcessExit or ObservationLost when the stream terminates.
func (p *protocol) reportLoss(ctx context.Context) {
	// Before openManaged completes, OpenManaged owns pre-ready failure reporting and startup retries.
	if p.loss == nil || (p.sub.Managed && !p.managedOpened) {
		return
	}
	p.flushPending(ctx)
	event := executionuc.NewObservationLostEvent(p.handle.request.Epoch, p.loss)
	if _, reaped := errors.AsType[proc.ProcessExitError](p.loss); reaped {
		event = executionuc.NewExitEvent(p.handle.request.Epoch, p.loss)
	}
	event.Cause = p.handle.safeError(event.Cause)
	_ = p.emit(ctx, event)
}

// emit sends one DriverEvent to the actor stream or appends it to the interrupt drain slice.
func (p *protocol) emit(ctx context.Context, event executionuc.DriverEvent) error {
	if p.sub.Managed {
		if err := p.scopeManaged(ctx, &event); err != nil {
			return err
		}
	}
	if p.draining {
		p.drained = append(p.drained, event)
		return nil
	}
	return event.Publish(ctx, p.handle.events)
}
