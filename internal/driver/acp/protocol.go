package acp

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"strings"

	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/driver/acp/framing"
	"github.com/n-r-w/subfleet/internal/driver/acp/handshake"
	"github.com/n-r-w/subfleet/internal/driver/acp/requests"
	"github.com/n-r-w/subfleet/internal/driver/acp/submission"
	"github.com/n-r-w/subfleet/internal/driver/acp/updates"
	"github.com/n-r-w/subfleet/internal/driver/common"
	"github.com/n-r-w/subfleet/internal/usecase/session"
)

// protocol is the sole owner of ACP JSON-RPC correlation, session state, and ordered DriverEvent emission.
type protocol struct {
	handle         *handle
	snapshot       LaunchSnapshot
	profile        Profile
	timeouts       timeouts
	logPath        string
	logOffset      int64
	nextID         int64
	caps           handshake.AgentCapabilities
	sessionID      string
	suppressReplay bool
	coalescer      *updates.Coalescer
	sub            submission.State
	loss           error
	draining       bool
	drained        []session.DriverEvent
}

// run executes the serialized protocol-owner loop until handle context cancellation or stream loss.
func (h *handle) run(
	ctx context.Context,
	snapshot LaunchSnapshot,
	profile Profile,
	limits timeouts,
	logPath string,
) {
	defer close(h.done)
	p := newProtocol(h, snapshot, profile, limits, logPath)
	for p.loss == nil && ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case frame, open := <-h.frames:
			if open {
				p.dispatchFrame(ctx, frame)
			} else {
				p.loss = h.process.ExitCause(ctx, h.scanErr)
			}
			p.reportLoss(ctx)
		case cmd := <-h.commands:
			var err error
			switch cmd.kind {
			case resumeCommand:
				err = p.confirmResume(cmd.ctx, cmd.value)
			case submitCommand:
				err = p.submit(cmd.ctx, cmd.value)
			case interruptCommand:
				p.draining = true
				err = p.interrupt(cmd.ctx)
			}
			p.reportLoss(ctx)
			cmd.result <- commandResult{
				drained: p.drained,
				err:     err,
			}
			p.draining, p.drained = false, nil
		}
	}
	h.endErr = errors.Join(p.loss, ctx.Err())
}

// newProtocol initializes protocol state and binds coalescer and submission callbacks.
func newProtocol(
	h *handle,
	snapshot LaunchSnapshot,
	profile Profile,
	limits timeouts,
	logPath string,
) *protocol {
	coalescer := updates.NewCoalescer(
		profile.NormalizeToolCall,
		profile.NormalizeToolResult,
		profile.NewBlockFilter,
		profile.IgnoreUpdate,
	)
	p := &protocol{
		handle:         h,
		snapshot:       snapshot,
		profile:        profile,
		timeouts:       limits,
		logPath:        logPath,
		logOffset:      0,
		nextID:         0,
		caps:           handshake.AgentCapabilities{},
		sessionID:      "",
		suppressReplay: false,
		coalescer:      coalescer,
		sub:            submission.State{},
		loss:           nil,
		draining:       false,
		drained:        nil,
	}
	p.sub = submission.State{
		Epoch:            h.request.Epoch,
		SupportsSteering: false,
		Instructions:     snapshot.Instructions,
		NativePrompt:     false,
		FirstPromptSent:  false,
		Coalescer:        coalescer,
		Classify: func(in submission.TurnInput) submission.TurnOutcome {
			return profile.ClassifyTurn(in, p.logPath, p.logOffset)
		},
		BeforeTurn: func() {
			if dlp, ok := profile.(DiagnosticLogProfile); ok && p.logPath != "" {
				p.logOffset = dlp.LogOffset(p.logPath)
			}
		},
		NextID: p.allocID,
		Write:  h.process.Input,
		Emit:   p.emit,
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
		return nil
	}
	if err := p.initialize(cmdCtx); err != nil {
		return err
	}
	sessionCtx, cancel := context.WithTimeout(cmdCtx, p.timeouts.Session)
	defer cancel()
	sysPrompt, meta, _ := p.resolveInstructionDelivery(true)
	res, err := handshake.ResumeSession(
		sessionCtx,
		p.call,
		savedID,
		p.handle.request.PhysicalCWD,
		sysPrompt,
		meta,
		p.caps,
		p.profile.PreferResume(),
		func(suppress bool) { p.suppressReplay = suppress },
	)
	if err != nil {
		return err
	}
	p.sessionID = res.SessionID
	p.sub.FirstPromptSent = true
	p.sub.SupportsSteering = p.profile.SupportsSteering(p.caps)
	if p.profile.ReapplyOptionsOnResume() {
		return handshake.ApplyOptions(
			sessionCtx,
			p.call,
			p.sessionID,
			res.ConfigOptions,
			res.HasConfigOptions,
			p.snapshot.Model,
			p.snapshot.Thinking,
			p.snapshot.Mode,
		)
	}
	return nil
}

// submit lazily initializes and opens a new session on first prompt, then dispatches or steers.
func (p *protocol) submit(cmdCtx context.Context, prompt string) error {
	if p.sessionID == "" {
		if err := p.openNewSession(cmdCtx); err != nil {
			return err
		}
	}
	writeCtx, cancel := context.WithTimeout(cmdCtx, p.timeouts.Session)
	defer cancel()
	err := p.sub.Submit(writeCtx, p.sessionID, prompt)
	if err != nil && !isNonTransportRefusal(err) && p.loss == nil {
		p.loss = p.withStderr(err)
	}
	return err
}

// isNonTransportRefusal reports whether err is a local refusal that did not fail on the peer pipe.
func isNonTransportRefusal(err error) bool {
	if refusal, ok := errors.AsType[session.RefusalError](err); ok {
		return !errors.Is(refusal.Cause, context.DeadlineExceeded) &&
			!errors.Is(refusal.Cause, context.Canceled) &&
			!errors.Is(refusal.Cause, framing.ErrWriteFrame)
	}
	return false
}

// openNewSession binds a backend session after applying its initial options.
func (p *protocol) openNewSession(cmdCtx context.Context) error {
	if err := p.initialize(cmdCtx); err != nil {
		return err
	}
	catalog, hasCatalog := p.profile.(ModelCatalogStartupProfile)
	var retry startupRetrySettings
	retryActive := false
	if hasCatalog && p.snapshot.Model != "" {
		var err error
		retry, err = loadStartupRetry(p.snapshot.BackendSettings)
		if err != nil {
			return err
		}
		retryActive = retry.MaxAttempts > 1
	}
	sysPrompt, meta, nativePrompt := p.resolveInstructionDelivery(false)
	var (
		res handshake.SessionResult
		err error
	)
	if retryActive {
		res, err = p.openAndApplyWithRetry(cmdCtx, retry, catalog, sysPrompt, meta)
	} else {
		res, err = p.openAndApplyOnce(cmdCtx, sysPrompt, meta)
	}
	if err != nil {
		return err
	}
	if emitErr := p.emit(cmdCtx, session.NewBackendBoundEvent(p.handle.request.Epoch, res.SessionID)); emitErr != nil {
		return emitErr
	}
	p.sessionID = res.SessionID
	p.sub.NativePrompt = nativePrompt
	p.sub.SupportsSteering = p.profile.SupportsSteering(p.caps)
	return nil
}

// openAndApplyOnce opens a session and applies initial options under a single session timeout.
func (p *protocol) openAndApplyOnce(
	cmdCtx context.Context, sysPrompt *handshake.SystemPromptAppend, meta any,
) (handshake.SessionResult, error) {
	sessionCtx, cancel := context.WithTimeout(cmdCtx, p.timeouts.Session)
	defer cancel()
	res, err := handshake.OpenSession(sessionCtx, p.call, p.handle.request.PhysicalCWD, sysPrompt, meta)
	if err != nil {
		return handshake.SessionResult{}, err
	}
	if applyErr := handshake.ApplyOptions(
		sessionCtx, p.call, res.SessionID, res.ConfigOptions, res.HasConfigOptions,
		p.snapshot.Model, p.snapshot.Thinking, p.snapshot.Mode,
	); applyErr != nil {
		return handshake.SessionResult{}, applyErr
	}
	return res, nil
}

// openAndApplyWithRetry retries transient catalog startup failures and applies initial options under startup timeout.
func (p *protocol) openAndApplyWithRetry(
	cmdCtx context.Context,
	retry startupRetrySettings,
	catalog ModelCatalogStartupProfile,
	sysPrompt *handshake.SystemPromptAppend,
	meta any,
) (handshake.SessionResult, error) {
	startupCtx, cancelStartup := context.WithTimeout(cmdCtx, seconds(retry.TimeoutSeconds))
	defer cancelStartup()
	open := func() (handshake.SessionResult, error) {
		attemptCtx, cancelAttempt := context.WithTimeout(startupCtx, p.timeouts.Session)
		defer cancelAttempt()
		return handshake.OpenSession(attemptCtx, p.call, p.handle.request.PhysicalCWD, sysPrompt, meta)
	}
	res, err := p.openSessionBeforePrompt(startupCtx, retry, catalog, open)
	if err != nil {
		return handshake.SessionResult{}, err
	}
	optionCtx, cancelOption := context.WithTimeout(startupCtx, p.timeouts.Session)
	defer cancelOption()
	if applyErr := handshake.ApplyOptions(
		optionCtx, p.call, res.SessionID, res.ConfigOptions, res.HasConfigOptions,
		p.snapshot.Model, p.snapshot.Thinking, p.snapshot.Mode,
	); applyErr != nil {
		return handshake.SessionResult{}, applyErr
	}
	return res, nil
}

// initialize performs the bounded ACP initialize handshake once per subprocess.
func (p *protocol) initialize(cmdCtx context.Context) error {
	initCtx, cancel := context.WithTimeout(cmdCtx, p.timeouts.Handshake)
	defer cancel()
	caps, err := handshake.Initialize(initCtx, p.call, p.profile.ClientCapabilities())
	if err != nil {
		return err
	}
	p.caps = caps
	return nil
}

// interrupt sends session/cancel and drains frames up to the bounded cancellation deadline.
func (p *protocol) interrupt(cmdCtx context.Context) error {
	if !p.sub.Active() || p.sessionID == "" {
		return nil
	}
	cancelCtx, cancel := context.WithTimeout(cmdCtx, p.timeouts.Cancel)
	defer cancel()
	if err := handshake.CancelNotification(cancelCtx, p.handle.process.Input, p.sessionID); err != nil {
		p.flushPending(cancelCtx)
		p.loss = p.withStderr(err)
		return p.loss
	}
	for p.sub.Active() && p.loss == nil {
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
			p.dispatchFrame(cancelCtx, frame)
		}
	}
	if p.loss != nil {
		p.flushPending(cancelCtx)
	}
	return p.loss
}

// call writes one synchronous JSON-RPC request and waits for its correlated response under ctx.
func (p *protocol) call(ctx context.Context, method string, params any) (jsontext.Value, error) {
	id := p.allocID()
	if err := framing.WriteRequest(ctx, p.handle.process.Input, id, method, params); err != nil {
		wrapped := p.withStderr(err)
		p.loss = wrapped
		return nil, wrapped
	}
	for {
		select {
		case <-ctx.Done():
			return nil, p.withStderr(fmt.Errorf("ACP %s timed out: %w", method, ctx.Err()))
		case frame, open := <-p.handle.frames:
			if !open {
				p.loss = p.handle.process.ExitCause(ctx, p.handle.scanErr)
				return nil, p.loss
			}
			if frame.IsResponse() && framing.IDMatches(frame.ID, id) {
				return frame.Response(method)
			}
			p.dispatchFrame(ctx, frame)
			if p.loss != nil {
				return nil, p.loss
			}
		}
	}
}

// dispatchFrame routes one incoming JSON-RPC envelope (request, notification, or prompt response).
func (p *protocol) dispatchFrame(ctx context.Context, frame framing.Envelope) {
	if frame.IsRequest() {
		var resolver requests.PermissionResolver
		if !p.draining {
			resolver = p.profile.ResolvePermission
		}
		replyCtx, cancel := context.WithTimeout(ctx, p.timeouts.Cancel)
		defer cancel()
		diag, err := requests.Handle(replyCtx, p.handle.process.Input, frame, resolver)
		if diag != "" {
			_ = p.emit(ctx, session.NewOutputEvent(p.handle.request.Epoch, state.Progress{
				Kind:    state.Diagnostic,
				Text:    diag,
				Tool:    "",
				ToolID:  "",
				Subject: "",
				Args:    nil,
				Failed:  false,
			}))
		}
		if err != nil && p.loss == nil && ctx.Err() == nil {
			p.loss = p.withStderr(err)
		}
		return
	}
	if frame.IsNotification() {
		if frame.Method != framing.MethodSessionUpdate || p.suppressReplay {
			return
		}
		ev := p.coalescer.Handle(frame.Params, p.sub.Active())
		for _, out := range ev.Outputs {
			if err := p.emit(ctx, session.NewOutputEvent(p.handle.request.Epoch, out)); err != nil {
				return
			}
		}
		if ev.StepBoundary {
			_ = p.sub.HandleStepBoundary(ctx)
		}
		return
	}
	if frame.IsResponse() {
		_, _ = p.sub.HandleResponse(ctx, frame)
	}
}

// flushPending emits any buffered text or thinking chunks before terminal loss or cancel drain return.
func (p *protocol) flushPending(ctx context.Context) {
	if !p.sub.Active() {
		return
	}
	for _, out := range p.coalescer.Flush() {
		_ = p.emit(ctx, session.NewOutputEvent(p.handle.request.Epoch, out))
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
	if p.loss == nil {
		return
	}
	p.flushPending(ctx)
	event := session.NewObservationLostEvent(p.handle.request.Epoch, p.loss)
	if _, reaped := errors.AsType[common.ProcessExitError](p.loss); reaped {
		event = session.NewExitEvent(p.handle.request.Epoch, p.loss)
	}
	_ = p.emit(ctx, event)
}

// emit sends one DriverEvent to the actor stream or appends it to the interrupt drain slice.
func (p *protocol) emit(ctx context.Context, event session.DriverEvent) error {
	if p.draining {
		p.drained = append(p.drained, event)
		return nil
	}
	return event.Publish(ctx, p.handle.events)
}
