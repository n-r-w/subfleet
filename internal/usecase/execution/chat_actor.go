package execution

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// stopRequest asks the actor to settle a stop and optionally close a retainable handle.
type stopRequest struct {
	// reply receives the outcome if the actor can answer before exiting.
	reply chan error
	// forceClose disables retention even if the driver can reuse the handle.
	forceClose bool
}

// chatActor owns the live handle, event pump, and command serialization for one managed conversation.
type chatActor struct {
	stop            chan stopRequest   // Receives explicit stop requests.
	cancelWork      context.CancelFunc // Cancels the active background submission, action, or setting job.
	stopErr         error              // Joined error accumulated during stop drain or close.
	forceClosing    bool               // Lifecycle stop settles durable release only after a successful close.
	manager         *Service
	id              string              // Durable managed conversation ID.
	epoch           int64               // Generation epoch matching the active bridge binding.
	proof           ManagedProof        // Launch-scoped bridge proof retired when the actor exits.
	events          chan DriverEvent    // Ordered event stream from the managed driver.
	deltas          chatDeltas          // Buffered text or thinking delta chunks awaiting flush.
	thinking        thinkingStream      // Cross-chunk whitespace normalizer for live thinking items.
	barriers        chan (<-chan error) // Output flush rendezvous offered while pumping.
	input, done     chan struct{}       // Dispatch wake signal and actor-exit completion channel.
	record          ManagedRecord       // Latest durable record snapshot observed by the actor.
	handle          AgentHandle         // Live managed driver handle owned exclusively by this actor.
	fault           error               // Pinned storage fault terminating the actor pump.
	jobs            chan chatJob        // Completion channel for the single background worker job.
	busy            bool                // True while a background open, submit, action, or setting job runs.
	discovered      bool                // The stored capabilities came from this handle, not a prior epoch.
	appliedSettings int64               // Settings revision already applied or skipped for this handle generation.
}

// chatJob reports the outcome of one background managed actor operation.
type chatJob struct {
	model    string      // Model used to encode the submitted prompt, before any concurrent selection.
	action   string      // Action ID for steer or native command jobs.
	attempt  int64       // Attempt ID for prompt submission jobs.
	settings int64       // Settings revision for idle selection updates.
	handle   AgentHandle // Opened handle returned by open jobs.
	err      error       // Operation error, if any.
}

// failedSubmission records a submission failure while retaining healthy handles on refusal or preflight errors.
func (job chatJob) failedSubmission(r ManagedRecord) (ManagedChange, error) {
	if r.State.Version.AttemptID != job.attempt || !r.State.InFlight() {
		return ManagedChange{}, nil
	}
	c := failChat(r, job.err)
	if _, overflow := errors.AsType[OverflowError](job.err); overflow && len(c.Restored) > 0 {
		c.Record.State.RecordOverflow(job.model, job.err.Error())
	}
	_, refused := errors.AsType[RefusalError](job.err)
	if r.State.Delivery == execution.Preparing || refused && c.Record.State.Delivery != execution.Acknowledged {
		c = c.retainHandle(job.err)
	}
	return c, nil
}

// apply reads current tool evidence in the same writer decision as the
// transition. Signal readers only after commit, never from a driver goroutine.
func (a *chatActor) apply(ctx context.Context, decide ChatDecision) error {
	var committed bool
	var committedRecord ManagedRecord
	_, _, err := a.manager.managed.services.Store.ChangeChat(
		ctx,
		a.id,
		mo.None[chat.Intent](),
		func(r ManagedRecord) (ManagedChange, error) {
			if r.State.Epoch != a.epoch {
				return ManagedChange{}, ErrStaleHandle
			}
			a.record = r
			c, e := decide(r)
			if e == nil && c.Record.State.ID != "" {
				committed = true
				committedRecord = c.Following.OrElse(c.Record)
				committedRecord.State.Version.Revision++
			}
			return c, e
		},
	)
	if err != nil && !errors.Is(err, ErrStaleHandle) && !errors.Is(err, errRetryDenied) &&
		!errors.Is(err, errSelectionChanged) && !errors.Is(err, chat.ErrStalePrompt) {
		a.storageFault(ctx, err)
	}
	if err == nil && committed {
		a.record = committedRecord
		a.manager.live.ExecutionCommitted(a.id)
	}
	return err
}

// observeChat refreshes the actor's record snapshot without mutating durable state.
func observeChat(ManagedRecord) (ManagedChange, error) { return ManagedChange{}, nil }

// run loads the initial snapshot, opens the managed handle, and services the event pump until exit.
func (a *chatActor) run(ctx context.Context) {
	if err := a.apply(ctx, observeChat); err != nil {
		a.proof.Retire()
		return
	}
	lifetime, cancel := context.WithCancel(ctx)
	wake, release := a.manager.managed.services.Signals.SubscribeHistory(a.id)
	defer release()
	a.busy = true
	go func(r ManagedRecord) {
		h, err := a.open(lifetime, r)
		a.jobs <- chatJob{
			handle:   h,
			action:   "",
			model:    "",
			attempt:  0,
			settings: 0,
			err:      err,
		}
	}(a.record)
	defer func() {
		cancel()
		a.release(ctx)
		if a.forceClosing && a.stopErr == nil && a.fault == nil {
			a.stopErr = a.apply(ctx, func(r ManagedRecord) (ManagedChange, error) {
				return stopChat(r, nil, mo.None[string]()), nil
			})
		}
	}()
	a.pump(ctx, lifetime, wake)
}

// pump processes commands, events, and stops. Offer command barriers only
// while pumping, never while waiting for a prior handle or draining the CLI.
func (a *chatActor) pump(ctx, lifetime context.Context, wake <-chan struct{}) {
	m := &a.manager.managed
	m.mu.Lock()
	a.barriers = make(chan (<-chan error))
	m.mu.Unlock()
	defer close(a.barriers)
	flushed := make(chan error)
	const readinessTimeout = 60 * time.Second
	timer := time.NewTimer(readinessTimeout)
	defer timer.Stop()
	listing := a.proof.Ready
	for a.fault == nil && a.record.State.Status != chat.Failed {
		if err := a.checkReady(ctx, listing); err != nil {
			return
		}
		var keep bool
		listing, keep = a.pumpStep(ctx, lifetime, wake, listing, timer, flushed)
		if !keep {
			return
		}
	}
}

// pumpStep handles one readiness, command, barrier, job, or driver-event select iteration.
func (a *chatActor) pumpStep(
	ctx, lifetime context.Context,
	wake <-chan struct{},
	listing <-chan struct{},
	timer *time.Timer,
	flushed chan error,
) (<-chan struct{}, bool) {
	select {
	case request := <-a.stop:
		return listing, a.handleStop(ctx, request)
	case <-a.manager.shutdown:
		a.shutdown(ctx)
		return listing, false
	case a.barriers <- flushed:
		flushed <- a.flush(ctx)
	case <-a.deltas.deadline:
		_ = a.flush(ctx)
	case <-a.deadline(timer):
		return listing, !a.expire(ctx)
	case <-listing:
		return nil, true
	case <-a.nextInput():
		a.dispatch(lifetime)
	case job := <-a.jobs:
		a.finishJob(ctx, job)
	case <-wake:
		a.observeEvidence(ctx)
	case event := <-a.events:
		a.respond(ctx, event)
	}
	return listing, true
}

// handleStop flushes buffered output before interrupting the active turn or closing the handle.
func (a *chatActor) handleStop(ctx context.Context, request stopRequest) bool {
	a.forceClosing = request.forceClose
	if err := a.flush(ctx); err != nil {
		a.stopErr = err
		request.reply <- err
		return false
	}
	return a.interrupt(ctx, request)
}

// checkReady transitions a starting chat to Ready or Working once open and tool listing complete.
func (a *chatActor) checkReady(ctx context.Context, listing <-chan struct{}) error {
	if a.busy || listing != nil || a.record.State.Status != chat.Starting {
		return nil
	}
	if err := a.apply(ctx, a.readyChat); err != nil {
		return err
	}
	a.appliedSettings = a.record.State.Controls.SettingsRevision
	if a.record.State.Status == chat.Working {
		a.wake()
	}
	return nil
}

// observeEvidence checks whether a committed tool effect promoted a dispatching turn.
func (a *chatActor) observeEvidence(ctx context.Context) {
	if a.record.State.Status == chat.Working && a.record.State.Delivery == execution.Dispatching {
		_ = a.apply(ctx, evidenceChat)
	}
}

// respond processes one driver event and replies to its durability barrier when requested.
func (a *chatActor) respond(ctx context.Context, event DriverEvent) {
	err := a.observe(ctx, event)
	if event.Ack != nil {
		event.Ack <- err
	}
}

// nextInput enables command dispatch only while no background job is in flight.
func (a *chatActor) nextInput() <-chan struct{} {
	if a.busy {
		return nil
	}
	return a.input
}

// dispatch starts the highest-priority pending action, submission, or idle settings update.
func (a *chatActor) dispatch(ctx context.Context) {
	if a.flush(ctx) != nil {
		return
	}
	if err := a.apply(ctx, observeChat); err != nil {
		return
	}
	if a.record.State.Stopping {
		return
	}
	ctx, a.cancelWork = context.WithCancel(ctx)
	if action, ok := a.record.State.Active.Get(); ok {
		a.busy = true
		go func(r ManagedRecord, h AgentHandle) {
			a.jobs <- chatJob{
				handle:   nil,
				model:    "",
				attempt:  0,
				settings: 0,
				action:   action.ID,
				err:      a.runAction(ctx, r, h, action),
			}
		}(a.record, a.handle)
		return
	}
	if a.record.State.Status != chat.Working || a.record.State.Delivery != execution.Preparing {
		a.dispatchIdleSettings(ctx)
		return
	}
	a.busy = true
	go func(r ManagedRecord, h AgentHandle) {
		choice := r.Selection.Choice.OrElse(r.State.Controls.Capabilities.Effective.OrEmpty())
		a.jobs <- chatJob{
			model:    choice.Model,
			handle:   nil,
			action:   "",
			attempt:  r.State.Version.AttemptID,
			settings: 0,
			err:      a.submit(ctx, r, h, choice),
		}
	}(a.record, a.handle)
}

// dispatchIdleSettings applies an unapplied settings override while the handle is ready and idle.
func (a *chatActor) dispatchIdleSettings(ctx context.Context) {
	if !a.record.State.ReadyIdle() || a.handle == nil {
		return
	}
	controls := a.record.State.Controls
	choice, ok := controls.Desired.Get()
	rev := controls.SettingsRevision
	if !ok || rev == a.appliedSettings || controls.Capabilities.Confirms(choice) ||
		!controls.Capabilities.CanApplySaved(choice) {
		return
	}
	setter, supported := a.handle.(ManagedSelector)
	if !supported {
		return
	}
	a.appliedSettings = rev
	a.busy = true
	go func(h ManagedSelector, sel chat.Selection, revision int64) {
		a.jobs <- chatJob{
			handle:   nil,
			model:    "",
			attempt:  0,
			settings: revision,
			action:   "",
			err:      h.SelectSettings(ctx, sel),
		}
	}(setter, choice, rev)
}

// finishJob installs completed job results and settles any action, open, or submission failure.
func (a *chatActor) finishJob(ctx context.Context, job chatJob) {
	a.busy = false
	if a.cancelWork != nil {
		a.cancelWork()
		a.cancelWork = nil
	}
	if job.handle != nil {
		a.handle = job.handle
	}
	if job.settings != 0 {
		if job.err != nil {
			slog.WarnContext(ctx, "apply idle managed settings", "task", a.id, "error", job.err)
		}
		a.wake()
		return
	}
	if job.err == nil && job.action == "" {
		return
	}
	if a.flush(ctx) != nil {
		return
	}
	if job.action != "" {
		a.settleAction(ctx, job.action, job.err)
		return
	}
	if err := a.apply(ctx, observeChat); err != nil || a.record.State.Stopping {
		return
	}
	if job.attempt == 0 {
		a.fail(ctx, job.err)
		return
	}
	_ = a.apply(ctx, job.failedSubmission)
}

// release retires the bridge proof, waits for active work, and closes the live handle.
func (a *chatActor) release(ctx context.Context) {
	a.proof.Retire()
	if a.cancelWork != nil {
		a.cancelWork()
	}
	if a.busy {
		if last := <-a.jobs; last.handle != nil {
			a.handle = last.handle
		}
	}
	if a.handle == nil {
		return
	}
	if err := a.handle.Close(); err != nil {
		a.stopErr = errors.Join(a.stopErr, err)
		slog.ErrorContext(ctx, "close managed handle", "task", a.id, "error", err)
		if a.fault == nil && !a.forceClosing {
			a.fail(ctx, err)
		}
	}
}

// shutdown flushes pending deltas and persists the shutdown transition for this conversation.
func (a *chatActor) shutdown(ctx context.Context) {
	if a.flush(ctx) == nil {
		_ = a.apply(ctx, shutdownChat)
	}
}

// shutdownChat releases idle chats, settles admitted stops, and reconciles other in-flight turns.
func shutdownChat(r ManagedRecord) (ManagedChange, error) {
	if r.State.Stopping && r.State.HasWork() {
		return stopChat(r, nil, mo.None[string]()), nil
	}
	if r.State.Status == chat.Ready {
		return releaseChat(r), nil
	}
	if r.State.Status == chat.Starting || r.State.Delivery == execution.Preparing {
		c := change(r)
		c.Revoke = true
		return c, nil
	}
	return failChat(r, errClosing), nil
}

// deadline arms timer for startup readiness or idle TTL expiration and returns its channel.
func (a *chatActor) deadline(timer *time.Timer) <-chan time.Time {
	if a.record.State.Status == chat.Starting {
		return timer.C
	}
	timer.Stop()
	if !a.record.State.ReadyIdle() || a.record.Settings.IdleTTLSeconds <= 0 {
		return nil
	}
	timer.Reset(time.Duration(a.record.Settings.IdleTTLSeconds) * time.Second)
	return timer.C
}

// expire fails a stalled startup or releases an idle conversation whose TTL elapsed.
func (a *chatActor) expire(ctx context.Context) bool {
	if a.record.State.Status == chat.Starting {
		a.fail(ctx, errors.New("managed session or bound tool listing did not become ready"))
		return true
	}
	return a.apply(ctx, func(r ManagedRecord) (ManagedChange, error) {
		if !r.State.ReadyIdle() {
			return ManagedChange{}, ErrStaleHandle
		}
		return releaseChat(r), nil
	}) == nil
}

// readyChat finalizes the open receipt and moves the conversation to Ready or Working.
func (a *chatActor) readyChat(r ManagedRecord) (ManagedChange, error) {
	if r.State.Stopping {
		return ManagedChange{}, nil
	}
	c := change(r)
	if a.discovered {
		c.Record.State.Controls.Capabilities = a.available(r.State.Controls.Capabilities)
	} else {
		c.Record.State.Controls.Capabilities = chat.Capabilities{}
	}
	c.Record.State.Status = chat.Ready
	if r.NativeID == "" {
		c.Record.ProvisionalID = mo.None[string]()
	}
	if r.State.Delivery == execution.Preparing {
		c.Record.State.Status = chat.Working
	} else if group, ok := c.Record.State.Claim(false); ok {
		c.Record = begin(c.Record, group, true)
	}
	c.FinishOpen = chat.Done
	return c, nil
}

// fail persists a terminal failure state for the conversation.
func (a *chatActor) fail(ctx context.Context, cause error) {
	_ = a.apply(ctx, func(r ManagedRecord) (ManagedChange, error) { return failChat(r, cause), nil })
}

// managedInstructions prefixes active workflow guidance for managed orchestrator launches.
const managedInstructions = "Use the bound Subfleet tools for permitted work. " +
	"Use init to discover grants and the managed token; " +
	"use workflow_find and workflow_inspect to restore active guidance.\n"

// guidance loads active workflow guidance and prepends the managed tool instructions.
func (a *chatActor) guidance(ctx context.Context) (string, error) {
	guidance, err := a.manager.managed.services.Workflows.ManagedGuidance(ctx, a.id)
	if err != nil {
		return "", err
	}
	return managedInstructions + guidance, nil
}

// open resolves the workspace and guidance and opens a fresh, provisional, or resumed managed handle.
func (a *chatActor) open(ctx context.Context, r ManagedRecord) (AgentHandle, error) {
	d := a.manager.managed.drivers[r.Settings.Backend.Driver]
	if d == nil {
		return nil, fmt.Errorf("managed launch is not supported for backend %q", r.Settings.Choice.Backend)
	}
	physical, err := a.manager.dirs.ResolveWorkingDirectory(r.CWD)
	if err != nil {
		return nil, err
	}
	if physical != r.CWD {
		return nil, errors.New("saved workspace target changed")
	}
	guidance, err := a.guidance(ctx)
	if err != nil {
		return nil, err
	}
	if a.epoch <= 0 {
		return nil, ErrStaleHandle
	}
	epoch := uint64(a.epoch)
	if r.NativeID != "" {
		return a.openAttempt(ctx, d, r, epoch, physical, guidance, r.NativeID, a.proof.Proof)
	}
	if provisionalID, ok := r.ProvisionalID.Get(); ok && provisionalID != "" {
		return a.openWithProvisional(ctx, d, r, epoch, physical, guidance, provisionalID)
	}
	return a.openAttempt(ctx, d, r, epoch, physical, guidance, "", a.proof.Proof)
}

// openWithProvisional probes a provisional native session ID and falls back to a fresh open on failure.
func (a *chatActor) openWithProvisional(
	ctx context.Context,
	d ManagedDriver,
	r ManagedRecord,
	epoch uint64,
	physical, guidance, provisionalID string,
) (AgentHandle, error) {
	h, probeErr := a.openAttempt(ctx, d, r, epoch, physical, guidance, provisionalID, a.proof.Proof)
	if probeErr == nil {
		if bindErr := NewBackendBoundEvent(epoch, provisionalID).Publish(ctx, a.events); bindErr != nil {
			_ = h.Close()
			return nil, bindErr
		}
		return h, nil
	}
	if h != nil {
		_ = h.Close()
	}
	slog.InfoContext(
		ctx,
		"provisional managed session unavailable; starting fresh",
		"task", a.id,
		"provisional_id", provisionalID,
		"error", probeErr,
	)
	proof := a.proof.Proof
	if a.proof.RetryProof != nil {
		if next, refreshed := a.proof.RetryProof(); refreshed {
			proof = next
		}
	}
	return a.openAttempt(ctx, d, r, epoch, physical, guidance, "", proof)
}

// openAttempt prepares, binds, opens, and confirms resume for one managed launch attempt.
func (a *chatActor) openAttempt(
	ctx context.Context,
	d ManagedDriver,
	r ManagedRecord,
	epoch uint64,
	physical, guidance, backendID, proof string,
) (AgentHandle, error) {
	if r.Prepared.HandlerID != "" {
		if err := d.ValidateSaved(r.Prepared); err != nil {
			return nil, err
		}
	}
	var (
		prepared PreparedLaunch
		err      error
	)
	switch {
	case backendID != "" && r.Prepared.HandlerID != "":
		prepared, err = d.PrepareResume(ctx, r.Prepared, r.CWD)
	case r.Prepared.HandlerID == "":
		prepared, err = d.PrepareManaged(ctx, r.Settings, r.CWD)
	default:
		prepared = r.Prepared
	}
	if err != nil {
		return nil, err
	}
	req := LaunchRequest{
		ID:          a.id,
		PhysicalCWD: physical,
		Agent:       "",
		Depth:       0,
		Epoch:       epoch,
		AttemptID:   r.State.Version.AttemptID,
		BackendID:   backendID,
		Observation: "",
	}
	if bindErr := NewLaunchBoundEvent(req.Epoch, prepared).Publish(ctx, a.events); bindErr != nil {
		return nil, bindErr
	}
	h, err := d.OpenManaged(ctx, prepared, ManagedOpen{
		Request:     req,
		Proof:       proof,
		RetryProof:  a.proof.RetryProof,
		ListedTools: a.proof.ListedTools,
		Guidance:    openGuidance(r.Settings, guidance),
		DaemonURL:   a.manager.managed.services.DaemonURL,
	}, a.events)
	if err == nil && h == nil {
		return nil, errors.New("driver returned no managed session")
	}
	if err == nil && backendID != "" {
		err = h.ConfirmResume(ctx, req)
	}
	return h, err
}

// openGuidance prepends configured orchestrator instructions ahead of workflow guidance.
func openGuidance(settings ManagedSettings, guidance string) string {
	if instructions := settings.Choice.Instructions; instructions != "" {
		return instructions + "\n\n" + guidance
	}
	return guidance
}

// loadImages reads persisted attachment bytes referenced by a managed prompt or steer.
func (a *chatActor) loadImages(ctx context.Context, parts []chat.Image) ([]chat.ImageInput, error) {
	var images []chat.ImageInput
	for _, part := range parts {
		input, err := a.manager.managed.services.Store.ReadImage(ctx, a.id, part.ID)
		if err != nil {
			return nil, fmt.Errorf("read image %s: %w", part.ID, err)
		}
		images = append(images, chat.ImageInput{
			Image: part,
			Data:  input,
		})
	}
	return images, nil
}

// submit validates image budgets, reloads guidance, applies settings overrides, and sends input.
func (a *chatActor) submit(ctx context.Context, r ManagedRecord, h AgentHandle, choice chat.Selection) error {
	caps := r.State.Controls.Capabilities
	if err := caps.ImageBudget(choice, false).CheckGroup(r.Messages); err != nil {
		return err
	}
	if err := r.State.CheckPrompts(r.Messages); err != nil {
		return err
	}
	prompts := make([]Prompt, len(r.Messages))
	for i, m := range r.Messages {
		images, err := a.loadImages(ctx, m.Images)
		if err != nil {
			return err
		}
		prompts[i] = Prompt{
			Text:   m.Text,
			Images: images,
		}
	}
	guidance, err := a.guidance(ctx)
	if err != nil {
		return err
	}
	if r.Selection.Choice.IsSome() {
		if !caps.CanApplySaved(choice) {
			return fmt.Errorf("session no longer supports %s / %s", choice.Model, choice.Thinking)
		}
		setter, supported := h.(ManagedSelector)
		if !supported {
			return errors.New("session does not support changing settings")
		}
		if setErr := setter.SelectSettings(ctx, choice); setErr != nil {
			return setErr
		}
	}
	return h.Submit(ctx, Input{
		AttemptID: r.State.Version.AttemptID,
		Text:      prompts[0].Text,
		Images:    prompts[0].Images,
		Trailing:  prompts[1:],
		Context:   guidance,
	}, false)
}
