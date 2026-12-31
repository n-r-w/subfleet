package execution

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
)

// Structured log messages for managed chat startup lifecycle outcomes.
const (
	managedChatReadyLog            = "managed chat ready"
	managedChatOpenFailedLog       = "managed chat open failed"
	managedChatReadinessTimeoutLog = "managed chat readiness timed out"
)

// stopRequest asks the actor to interrupt work and retire its handle.
type stopRequest struct {
	// forceClose requires a successful close before final lifecycle settlement.
	forceClose bool
	// idleReply requires an idle checkout release rather than an operator stop.
	idleReply chan error
}

// refreshRequest asks a Ready actor to rediscover live session capabilities.
type refreshRequest struct {
	// reply receives the refreshed durable chat state or conflict/upstream error.
	reply chan refreshResult
}

// refreshResult returns the outcome of an actor-serialized live capability refresh.
type refreshResult struct {
	// state is the latest observed chat state after refresh settles.
	state chat.State
	// err is the conflict, unsupported, upstream, or storage error, if any.
	err error
}

// chatActor owns the live handle, event pump, and command serialization for one managed conversation.
type chatActor struct {
	stop                   chan stopRequest    // Receives explicit stop requests.
	refresh                chan refreshRequest // Receives live model refresh requests while Ready.
	refreshWaiter          chan refreshResult  // Pending reply channel for an active live refresh job.
	cancelWork             context.CancelFunc  // Cancels the active background submission, action, or setting job.
	stopErr                error               // Joined error accumulated during stop drain or close.
	forceClosing           bool                // Lifecycle stop settles durable release only after a successful close.
	manager                *Service
	id                     string              // Durable managed conversation ID.
	epoch                  int64               // Generation epoch matching the active bridge binding.
	proof                  ManagedProof        // Launch-scoped bridge proof retired when the actor exits.
	events                 chan DriverEvent    // Ordered event stream from the managed driver.
	deltas                 chatDeltas          // Buffered text or thinking delta chunks awaiting flush.
	thinking               thinkingStream      // Cross-chunk plain text normalizer for live thinking items.
	barriers               chan (<-chan error) // Output flush rendezvous offered while pumping.
	input, done            chan struct{}       // Dispatch wake signal and actor-exit completion channel.
	record                 ManagedRecord       // Latest durable record snapshot observed by the actor.
	handle                 AgentHandle         // Live managed driver handle owned exclusively by this actor.
	fault                  error               // Pinned storage fault terminating the actor pump.
	jobs                   chan chatJob        // Completion channel for the single background worker job.
	busy                   bool                // True while a background open, submit, action, or setting job runs.
	steering               steeringJob         // Frozen preconditions of the single running Steer job.
	openBlocks             map[string]struct{} // Assistant blocks still open on the current reply's ordered stream.
	backgroundAttempt      int64               // Attempt with a published snapshot, if any.
	startupStatusPublished bool                // Whether this handle generation published ephemeral startup status.
	openStartedAt          time.Time           // Wall-clock start of the initial managed handle open.
	appliedSettings        int64               // Settings revision already applied or skipped for this handle generation.

	// skillDeadline bounds the current submission's wait for command discovery.
	skillDeadline <-chan time.Time
	// pendingCaps holds the latest capability announcement awaiting handle readiness.
	pendingCaps mo.Option[chat.Capabilities]
}

// chatJob reports the outcome of one background managed actor operation.
type chatJob struct {
	model    string      // Model used to encode the submitted prompt, before any concurrent selection.
	compact  string      // Operation ID for a native compaction job.
	action   string      // Action ID for steer or native command jobs.
	attempt  int64       // Attempt ID for prompt submission jobs.
	settings int64       // Settings revision for idle selection updates.
	refresh  bool        // True when the job ran live capability refresh on the idle handle.
	handle   AgentHandle // Opened handle returned by open jobs.
	err      error       // Operation error, if any.
}

// checkoutUnavailable indicates checkout loss that retires the handle rather than refusing one action.
func (job chatJob) checkoutUnavailable() bool {
	_, refused := errors.AsType[RefusalError](job.err)
	return errors.Is(job.err, workspace.ErrWorktreeRemoved) && !refused
}

// failedSubmission records a submission failure while holding definitely-unsent pre-write rejections cleanly.
func (job chatJob) failedSubmission(r ManagedRecord) (ManagedChange, error) {
	if r.State.Version.AttemptID != job.attempt || !r.State.InFlight() {
		return ManagedChange{}, nil
	}
	if kind, reason, overflow, holdable := classifyPreWriteHold(job.err); holdable &&
		r.State.Delivery == execution.Preparing && canRestoreToQueue(r) {
		sel := mo.TupleToOption(
			r.Selection.Choice.OrEmpty(),
			kind == chat.HoldSelection && r.Selection.Choice.IsSome(),
		)
		c := holdUnsentAttempt(change(r), kind, reason, sel)
		if overflow {
			c.Record.State.RecordOverflow(job.model, job.err.Error())
		}
		return c, nil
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
	return a.applyTarget(ctx, mo.None[string](), decide)
}

// applyTarget optionally loads a specific correction as part of the same serialized decision.
func (a *chatActor) applyTarget(ctx context.Context, target mo.Option[string], decide ChatDecision) error {
	var committed ManagedChange
	var priorSteering int64
	receipt, _, err := a.manager.managed.services.Store.ChangeChat(
		ctx,
		a.id,
		mo.None[chat.Intent](),
		target,
		func(r ManagedRecord) (ManagedChange, error) {
			if r.State.Epoch != a.epoch {
				return ManagedChange{}, ErrStaleHandle
			}
			a.record = r
			priorSteering = r.State.Controls.SteeringRevision
			c, e := decide(r)
			if e == nil {
				committed = c
			}
			return c, e
		},
	)
	_, imageLimit := errors.AsType[chat.ImageLimitError](err)
	if err != nil && !errors.Is(err, ErrStaleHandle) && !errors.Is(err, errRetryDenied) &&
		!errors.Is(err, errSelectionChanged) && !errors.Is(err, chat.ErrStalePrompt) && !imageLimit {
		a.storageFault(ctx, err)
	}
	if err == nil && committed.Record.State.ID != "" {
		a.publishCommit(committed, receipt, priorSteering)
	}
	a.reconcileBackground()
	a.reconcileStartupStatus()
	return err
}

// publishCommit keeps prose notifications separate from execution and writer-side placements.
func (a *chatActor) publishCommit(c ManagedChange, receipt chat.Receipt, priorSteering int64) {
	if c.FinishInput != "" {
		clear(a.openBlocks)
		// Emit the settled turn's frozen launch identity before adopting any queued follow-up record.
		a.manager.notifyQuotaTurnSettled(c.Record.Prepared)
	}
	previousAttempt := a.record.State.Version.AttemptID
	a.record = c.Following.OrElse(c.Record)
	a.manager.invalidateSuggestion(a.id, c.FinishInput != "" || a.record.State.Version.AttemptID > previousAttempt)
	a.record.State.Version.Revision++
	steeringChanged := receipt.CommittedSteeringRevision > priorSteering
	if steeringChanged {
		a.record.State.Controls.SteeringRevision = receipt.CommittedSteeringRevision
	}
	a.manager.notifyInitialTitle(a.id, receipt)
	if !c.OutputOnly || c.Title != "" || c.Following.IsSome() || steeringChanged {
		a.manager.live.ExecutionCommitted(a.id)
	} else if c.Event != "" {
		text := c.Event == execution.EventKind(execution.Text) && strings.TrimSpace(c.Item.Text) != ""
		a.manager.live.OutputCommitted(a.id, text)
	}
}

// reconcileBackground retires telemetry when a committed transition ends or replaces the input scope.
func (a *chatActor) reconcileBackground() {
	if a.backgroundAttempt != 0 && (a.fault != nil || !a.backgroundActive(a.backgroundAttempt)) {
		a.clearBackgroundProgress()
	}
}

// reconcileStartupStatus withdraws ephemeral startup progress once the chat leaves Starting or faults.
func (a *chatActor) reconcileStartupStatus() {
	if a.startupStatusPublished && (a.fault != nil || !a.startupActive()) {
		a.clearStartupStatus()
	}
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
	a.openStartedAt = time.Now()
	go func(r ManagedRecord) {
		h, err := a.open(lifetime, r)
		a.jobs <- chatJob{
			handle:   h,
			compact:  "",
			action:   "",
			model:    "",
			attempt:  0,
			settings: 0,
			refresh:  false,
			err:      err,
		}
	}(a.record)
	defer func() {
		cancel()
		a.release(ctx)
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
	defer a.failPendingRefresh()
	flushed := make(chan error)
	// Exceed profile startup retry budgets (60s default) so provider errors surface before readiness expiry.
	const readinessTimeout = 75 * time.Second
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
		return listing, a.processStopRequest(ctx, request)
	case req := <-a.refresh:
		a.handleRefresh(lifetime, req)
		return listing, true
	case <-a.manager.shutdown:
		a.shutdown(ctx)
		return listing, false
	case a.barriers <- flushed:
		flushed <- a.flush(ctx)
	case <-a.deltas.deadline:
		_ = a.flushReady(ctx)
	case <-a.skillDeadline:
		a.skillDeadline = nil
		_ = a.apply(ctx, skillTimeout)
	case <-a.deadline(timer):
		return listing, !a.expire(ctx)
	case <-listing:
		return nil, true
	case <-a.nextInput():
		a.handleInputWake(ctx, lifetime)
	case job := <-a.jobs:
		return listing, a.finishJob(ctx, job)
	case <-wake:
		a.observeEvidence(ctx)
	case event := <-a.events:
		a.respond(ctx, event)
	}
	return listing, true
}

// processStopRequest validates optional idle-checkout stops and reports whether the pump should continue.
func (a *chatActor) processStopRequest(ctx context.Context, request stopRequest) bool {
	if request.idleReply != nil {
		err := a.checkCheckoutIdle(ctx)
		request.idleReply <- err
		if err != nil {
			return true
		}
	}
	a.handleStop(ctx, request)
	return false
}

// handleInputWake refreshes active steering when busy or dispatches the next pending operation when idle.
func (a *chatActor) handleInputWake(ctx, lifetime context.Context) {
	if a.busy {
		a.refreshSteering(ctx)
		return
	}
	a.dispatch(lifetime)
}

// handleStop flushes buffered output before interrupting the active turn or closing the handle.
func (a *chatActor) handleStop(ctx context.Context, request stopRequest) {
	a.clearBackgroundProgress()
	a.clearStartupStatus()
	a.forceClosing = request.forceClose
	if err := a.flush(ctx); err != nil {
		a.stopErr = err
		return
	}
	a.interrupt(ctx)
}

// checkReady transitions a starting chat to Ready or Working once open and tool listing complete.
func (a *chatActor) checkReady(ctx context.Context, listing <-chan struct{}) error {
	if a.busy || listing != nil || a.record.State.Status != chat.Starting {
		return nil
	}
	if err := a.apply(ctx, a.readyChat); err != nil {
		return err
	}
	// Stop admission can win before checkReady runs, leaving the record Starting with Stopping set.
	if a.record.State.Status == chat.Starting {
		return nil
	}
	a.logOpenReady(ctx)
	a.pendingCaps = mo.None[chat.Capabilities]()
	controls := a.record.State.Controls
	if desired, ok := controls.Desired.Get(); !ok || controls.Capabilities.Confirms(desired) {
		a.appliedSettings = controls.SettingsRevision
	}
	if a.record.State.InFlight() || a.record.State.ReadyForCompaction() ||
		(a.record.State.ReadyIdle() && a.hasApplicableIdleSettings()) {
		a.wake()
	}
	return nil
}

// logOpenReady records once when a managed chat finishes startup and enters Ready or Working.
func (a *chatActor) logOpenReady(ctx context.Context) {
	if a.openStartedAt.IsZero() {
		return
	}
	slog.InfoContext(
		ctx,
		managedChatReadyLog,
		"task", a.id,
		"epoch", a.epoch,
		"duration", time.Since(a.openStartedAt),
	)
	a.openStartedAt = time.Time{}
}

// logOpenFailed records once when a managed chat fails before becoming ready.
func (a *chatActor) logOpenFailed(ctx context.Context, cause error) {
	if a.openStartedAt.IsZero() {
		return
	}
	slog.WarnContext(
		ctx,
		managedChatOpenFailedLog,
		"task", a.id,
		"epoch", a.epoch,
		"duration", time.Since(a.openStartedAt),
		"error", cause,
	)
	a.openStartedAt = time.Time{}
}

// observeEvidence checks whether a committed tool effect promoted a dispatching turn.
func (a *chatActor) observeEvidence(ctx context.Context) {
	if a.record.State.Status == chat.Working && a.record.State.Delivery == execution.Dispatching {
		if err := a.apply(ctx, evidenceChat); err == nil && a.record.State.Delivery == execution.Acknowledged &&
			a.record.HeadCorrection.IsSome() {
			a.wake()
		}
	}
}

// respond processes one driver event and replies to its durability barrier when requested.
func (a *chatActor) respond(ctx context.Context, event DriverEvent) {
	err := a.observe(ctx, event)
	if a.skillDeadline != nil && !a.waitForSkills() {
		a.skillDeadline = nil
		a.wake()
	}
	if event.Ack != nil {
		event.Ack <- err
	}
}

// nextInput enables command dispatch only while no background job is in flight.
func (a *chatActor) nextInput() <-chan struct{} {
	if a.skillDeadline != nil || a.busy && (a.steering.operationID == "" || a.cancelWork == nil) {
		return nil
	}
	return a.input
}

// waitForSkills defers only a frozen invocation while discovery is incomplete.
func (a *chatActor) waitForSkills() bool {
	r := &a.record
	// A bound invocation always occupies a claim of its own.
	return r.State.Delivery == execution.Preparing && r.State.Controls.Capabilities.CommandsPending &&
		len(r.Messages) == 1 && r.Messages[0].Binding.IsSome()
}

// skillTimeout refuses undelivered input without discarding the live handle.
func skillTimeout(r ManagedRecord) (ManagedChange, error) {
	if r.State.Stopping || r.State.Delivery != execution.Preparing {
		return ManagedChange{}, nil
	}
	err := errors.New("timed out waiting for the session's skill list")
	return failChat(r, err).retainHandle(err), nil
}

// dispatch starts the highest-priority pending action, submission, or idle settings update.
func (a *chatActor) dispatch(ctx context.Context) {
	if a.flush(ctx) != nil {
		return
	}
	if err := a.apply(ctx, observeChat); err != nil {
		return
	}
	state := a.record.State
	if state.Stopping || state.Status == chat.Starting {
		return
	}
	if a.waitForSkills() {
		const discoveryTimeout = 60 * time.Second
		a.skillDeadline = time.After(discoveryTimeout)
		return
	}
	preparing := state.Status == chat.Working && state.Delivery == execution.Preparing
	if head, ok := a.record.HeadCorrection.Get(); !preparing && ok && head.CanPreflight(state) {
		ctx, a.cancelWork = context.WithCancel(ctx)
		a.startSteering(ctx, head)
		return
	}
	ctx, a.cancelWork = context.WithCancel(ctx)
	defer func() {
		if !a.busy {
			a.cancelWork()
			a.cancelWork = nil
		}
	}()
	if action, ok := state.Active.Get(); ok && action.Kind == chat.Native {
		a.busy = true
		go func(r ManagedRecord, h AgentHandle) {
			a.jobs <- chatJob{
				handle:   nil,
				model:    "",
				attempt:  0,
				settings: 0,
				refresh:  false,
				compact:  "",
				action:   action.ID,
				err:      a.runAction(ctx, r, h, action),
			}
		}(a.record, a.handle)
		return
	}
	if a.record.State.ReadyForCompaction() {
		a.busy = true
		go func(r ManagedRecord, h AgentHandle) {
			a.jobs <- chatJob{
				model:    "",
				compact:  r.State.Compaction.OrEmpty(),
				action:   "",
				attempt:  0,
				settings: 0,
				refresh:  false,
				handle:   nil,
				err:      a.runCompaction(ctx, r, h),
			}
		}(a.record, a.handle)
		return
	}
	if !preparing {
		a.dispatchIdleSettings(ctx)
		return
	}
	a.busy = true
	go func(r ManagedRecord, h AgentHandle) {
		choice := r.Selection.Choice.OrElse(r.State.Controls.Capabilities.Effective.OrEmpty())
		a.jobs <- chatJob{
			model:    choice.Model,
			handle:   nil,
			compact:  "",
			action:   "",
			attempt:  r.State.Version.AttemptID,
			settings: 0,
			refresh:  false,
			err:      a.submit(ctx, r, h, choice),
		}
	}(a.record, a.handle)
}

// hasApplicableIdleSettings reports whether an unconfirmed desired selection can be applied on the idle handle.
func (a *chatActor) hasApplicableIdleSettings() bool {
	controls := a.record.State.Controls
	choice, ok := controls.Desired.Get()
	return ok && controls.SettingsRevision != a.appliedSettings &&
		!controls.Capabilities.Confirms(choice) &&
		controls.Capabilities.CanApplySaved(choice)
}

// dispatchIdleSettings applies an unapplied settings override while the handle is ready and idle.
func (a *chatActor) dispatchIdleSettings(ctx context.Context) {
	if !a.record.State.ReadyIdle() || a.handle == nil || !a.hasApplicableIdleSettings() {
		return
	}
	controls := a.record.State.Controls
	choice := controls.Desired.OrEmpty()
	rev := controls.SettingsRevision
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
			refresh:  false,
			compact:  "",
			action:   "",
			err:      h.SelectSettings(ctx, sel),
		}
	}(setter, choice, rev)
}

// handleRefresh validates Ready-idle preconditions and starts a bounded live capability refresh job.
func (a *chatActor) handleRefresh(lifetime context.Context, req refreshRequest) {
	if !a.record.State.ReadyIdle() || a.busy || a.handle == nil {
		req.reply <- refreshResult{
			state: a.record.State,
			err:   unavailable(a.record.State),
		}
		return
	}
	refresher, ok := a.handle.(ManagedRefresher)
	if !ok || !refresher.SupportsLiveRefresh() {
		req.reply <- refreshResult{
			state: a.record.State,
			err: workbench.InvalidError{
				Cause: errors.New("live model refresh is not supported for this session"),
				Field: taskField,
			},
		}
		return
	}
	ctx, cancel := context.WithTimeout(lifetime, catalogProbeTimeout)
	a.cancelWork = cancel
	a.busy = true
	a.refreshWaiter = req.reply
	go func(h ManagedRefresher) {
		a.jobs <- chatJob{
			model:    "",
			compact:  "",
			action:   "",
			attempt:  0,
			settings: 0,
			refresh:  true,
			handle:   nil,
			err:      h.RefreshCapabilities(ctx),
		}
	}(refresher)
}

// finishRefreshJob persists refreshed catalog inventory on success and unblocks the waiting caller.
func (a *chatActor) finishRefreshJob(ctx context.Context, jobErr error) {
	reply := a.refreshWaiter
	a.refreshWaiter = nil
	if jobErr != nil {
		if reply != nil {
			reply <- refreshResult{
				state: a.record.State,
				err:   workbench.UpstreamError{Cause: jobErr},
			}
		}
		return
	}
	// RefreshCapabilities may publish CapabilitiesChanged concurrently before returning; reload snapshot.
	if err := a.apply(ctx, observeChat); err != nil {
		if reply != nil {
			reply <- refreshResult{
				state: a.record.State,
				err:   err,
			}
		}
		return
	}
	if update, ok := a.catalogUpdate(a.record, a.record.State.Controls.Capabilities).Get(); ok {
		if err := a.manager.managed.services.Store.SaveOrchestratorCatalog(ctx, update); err != nil {
			if reply != nil {
				reply <- refreshResult{
					state: a.record.State,
					err:   err,
				}
			}
			return
		}
	}
	if reply != nil {
		reply <- refreshResult{
			state: a.record.State,
			err:   nil,
		}
	}
	a.wake()
}

// failPendingRefresh unblocks an active refresh caller when the actor stops, expires, or shuts down.
func (a *chatActor) failPendingRefresh() {
	if a.refreshWaiter == nil {
		return
	}
	reply := a.refreshWaiter
	a.refreshWaiter = nil
	reply <- refreshResult{
		state: a.record.State,
		err:   unavailable(a.record.State),
	}
}

// finishJob settles a completed job and reports whether the actor should continue running.
func (a *chatActor) finishJob(ctx context.Context, job chatJob) bool {
	a.busy = false
	if a.cancelWork != nil {
		a.cancelWork()
		a.cancelWork = nil
	}
	if a.steering.operationID != "" {
		steering := a.steering
		a.steering = steeringJob{}
		if a.flush(ctx) == nil {
			a.settleSteeringJob(ctx, steering, job.err)
			a.wake()
		}
		return true
	}
	if job.checkoutUnavailable() {
		a.retireUnavailableJob(ctx, job)
		return false
	}
	if job.handle != nil {
		a.clearBackgroundProgress()
		a.clearStartupStatus()
		a.handle = job.handle
	}
	if job.refresh {
		a.finishRefreshJob(ctx, job.err)
		return true
	}
	if job.settings != 0 {
		if job.err != nil {
			slog.WarnContext(ctx, "apply idle managed settings", "task", a.id, "error", job.err)
		}
		a.appliedSettings = job.settings
		a.wake()
		return true
	}
	if job.err == nil && job.action == "" && job.compact == "" {
		return true
	}
	if a.flush(ctx) != nil {
		return true
	}
	if job.compact != "" {
		a.settleCompaction(ctx, job.compact, job.err)
		return true
	}
	if job.action != "" {
		a.settleAction(ctx, job.action, job.err)
		return true
	}
	a.failInputJob(ctx, job)
	return true
}

// failInputJob reconciles a failed open or submission unless Stop owns the generation.
func (a *chatActor) failInputJob(ctx context.Context, job chatJob) {
	if err := a.apply(ctx, observeChat); err != nil || a.record.State.Stopping {
		return
	}
	if job.attempt == 0 {
		a.clearStartupStatus()
		a.logOpenFailed(ctx, job.err)
		a.fail(ctx, job.err)
		return
	}
	_ = a.apply(ctx, job.failedSubmission)
}

// retireUnavailableJob settles any work reserved during the job before retiring its handle.
func (a *chatActor) retireUnavailableJob(ctx context.Context, job chatJob) {
	wasStarting := a.record.State.Status == chat.Starting
	_ = a.apply(ctx, func(r ManagedRecord) (ManagedChange, error) {
		return releaseUnavailableChat(r, job.err)
	})
	if wasStarting && !a.record.State.Stopping {
		a.logOpenFailed(ctx, job.err)
	}
}

// releaseUnavailableChat reconciles accepted work using the original checkout failure.
func releaseUnavailableChat(r ManagedRecord, cause error) (ManagedChange, error) {
	var c ManagedChange
	if r.State.Stopping {
		c = stopChat(r, cause, mo.None[string]())
	} else {
		c = failChat(r, cause)
	}
	c.Record.State.Status = chat.Released
	c.Record.State.Diagnostic = cause.Error()
	if len(c.Restored) > 0 {
		// Safe return explains the outcome without a terminal assistant row for an undispatched reply.
		c.Event = ""
	}
	if c.CompactionResult != "" {
		c.CompactionError = cause.Error()
	}
	return c, nil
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
		c := releaseChat(r)
		abandonCompaction(&c, r.State, true)
		return c, nil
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
		a.clearStartupStatus()
		if !a.openStartedAt.IsZero() {
			slog.WarnContext(
				ctx,
				managedChatReadinessTimeoutLog,
				"task", a.id,
				"epoch", a.epoch,
				"duration", time.Since(a.openStartedAt),
			)
			a.openStartedAt = time.Time{}
		}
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

// readyChat publishes filtered capabilities and checks queue recovery before dispatch can begin.
func (a *chatActor) readyChat(r ManagedRecord) (ManagedChange, error) {
	if r.State.Stopping {
		return ManagedChange{}, nil
	}
	c := change(r)
	c.Record.State.LaunchFailed = false
	if pending, ok := a.pendingCaps.Get(); ok {
		liveCaps := a.available(pending)
		liveCaps.Provisional = false
		c.Record.State.ApplyCapabilities(liveCaps)
		if len(liveCaps.Models) > 0 {
			c.SaveCatalog = a.catalogUpdate(r, liveCaps)
		}
	} else {
		c.Record.State.Controls.Capabilities = chat.Capabilities{}
	}
	c.Record.State.Status = chat.Ready
	if r.State.Compaction.IsSome() && !c.Record.State.Controls.Capabilities.Compact {
		finishCompaction(&c, chat.Failed, unavailableCompaction, true)
	}
	c.Record.State.PauseOnOverflow()
	if r.NativeID == "" {
		c.Record.ProvisionalID = mo.None[string]()
	}
	c.FinishOpen = chat.Done
	if r.State.Delivery == execution.Preparing {
		if held, ok := holdReadyAttempt(c, r); ok {
			return held, nil
		}
		c.Record.State.Status = chat.Working
	} else if group, ok := c.Record.State.Claim(false); ok {
		c.Record = begin(c.Record, group, true)
	}
	return c, nil
}

// holdReadyAttempt holds a Preparing startup attempt when live capabilities reject its selection or images.
func holdReadyAttempt(c ManagedChange, r ManagedRecord) (ManagedChange, bool) {
	if !canRestoreToQueue(r) {
		return ManagedChange{}, false
	}
	caps := c.Record.State.Controls.Capabilities
	if choice, ok := r.Selection.Choice.Get(); ok && !caps.CanApplySaved(choice) {
		reason := "session no longer supports " + formatSelection(choice)
		return holdUnsentAttempt(c, chat.HoldSelection, reason, mo.Some(choice)), true
	}
	if imgErr := caps.ImageBudget(r.Selection.Choice.OrElse(caps.Effective.OrEmpty()), false).
		CheckGroup(r.Messages); imgErr != nil {
		return holdUnsentAttempt(c, chat.HoldImageLimit, imgErr.Error(), mo.None[chat.Selection]()), true
	}
	return ManagedChange{}, false
}

// fail persists a terminal failure state for the conversation.
func (a *chatActor) fail(ctx context.Context, cause error) {
	_ = a.apply(ctx, func(r ManagedRecord) (ManagedChange, error) { return failChat(r, cause), nil })
}
