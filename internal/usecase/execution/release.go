package execution

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// releaseReason identifies why the owned handle is being closed.
type releaseReason string

const (
	releaseStop     releaseReason = "stop"             // releaseStop drains a backend interrupt before closing.
	releaseIdle     releaseReason = "idle_ttl"         // releaseIdle frees an unused handle.
	releaseShutdown releaseReason = "daemon_shutdown"  // releaseShutdown drains owned processes on exit.
	releaseFailure  releaseReason = "backend_detached" // releaseFailure fences a faulted handle.
	releaseTimeout                = 2 * time.Second    // releaseTimeout bounds the detached protocol interrupt.
)

// releaseRequest retains the command reply while cleanup runs independently.
type releaseRequest struct {
	lateHandle      AgentHandle        // Acquired after the fence; only the release worker may use it.
	reason          releaseReason      // Cause triggering handle teardown.
	reply           chan commandResult // Caller reply channel for explicit stop requests.
	loss            error              // Previously recorded handle loss cause.
	writeFault      error              // Storage error encountered during stop release.
	consumeOnCommit bool               // Whether the release may deliver its terminal outcome atomically.
	consumed        bool               // Whether a turn commit already delivered the release outcome.
	handoff         []DriverEvent      // Live terminal and later observations pending the cleanup decision.
}

// canConsumeDelivery permits parent-stop delivery in the absence of recorded handle loss or a storage fault.
func (r *releaseRequest) canConsumeDelivery(stoppedBy string, storageFault error) bool {
	return r != nil && r.reason == releaseStop && stoppedBy == branch.Parent && r.loss == nil && storageFault == nil
}

// releaseHandle schedules interruption and cleanup of the exact owned handle.
func (a *actor) releaseHandle(ctx context.Context, jobs chan<- func() workerResult) {
	handle, cancel, epoch := a.handle, a.cancelHandle, a.saved.Request.Epoch
	a.manager.live.SetAttachHint(a.view.ID, execution.AttachHint{})
	adapter, prepared, runtime := a.adapter, a.saved.Prepared, a.runtime
	if handle == nil {
		handle = a.release.lateHandle
	}
	attemptID := a.view.Version.AttemptID
	interrupt := a.release.reason == releaseStop && a.view.Status == execution.Running
	a.busy = true
	jobs <- func() workerResult {
		result := workerResult{
			attemptID: attemptID,
			epoch:     epoch,
			handle:    nil,
			released:  true,
			drained:   nil,
			err:       nil,
			closeErr:  nil,
		}
		if interrupt && handle != nil {
			drainCtx, stop := context.WithTimeout(ctx, releaseTimeout)
			result.drained, result.err = handle.Interrupt(drainCtx)
			stop()
		}
		if cancel != nil {
			cancel()
		}
		if handle != nil {
			result.closeErr = handle.Close()
		} else if runtime != "" {
			result.closeErr = releaseSavedResource(ctx, adapter, prepared, runtime)
		}
		return result
	}
}

// releaseSavedResource closes only a resource whose persisted identity still matches.
func releaseSavedResource(ctx context.Context, adapter Driver, prepared PreparedLaunch, runtime string) error {
	driver, ok := adapter.(RetainedDriver)
	if !ok {
		return errors.New("saved driver cannot release its retained resource")
	}
	limit, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseTimeout)
	defer cancel()
	return driver.ReleaseResource(limit, RetainedResource{
		Launch:  prepared,
		Runtime: runtime,
	})
}

// finishRelease applies the drain before suspending and never replaces an existing outcome.
func (a *actor) finishRelease(ctx context.Context, result workerResult) {
	if !a.completeWork(result) {
		return
	}
	request := a.release
	current := a.saved.Request.Epoch
	a.detach()
	a.handle = nil
	observations := slices.Concat(request.handoff, result.drained)
	storageFault := a.storageFault()
	// Loss anywhere in the retiring generation's observations is known before replay can settle a turn.
	request.consumeOnCommit = request.canConsumeDelivery(a.stoppedBy, storageFault) &&
		result.err == nil && result.closeErr == nil && !slices.ContainsFunc(observations, func(ev DriverEvent) bool {
		return ev.HandleEpoch == current && isHandleLoss(ev)
	})
	var drainErr error
	if storageFault == nil {
		drainErr = a.applyDrain(ctx, current, observations)
	}
	err := joinDistinct(request.loss, result.err)
	err = joinDistinct(err, result.closeErr)
	err = joinDistinct(err, drainErr)
	if fault := a.storageFault(); fault != nil {
		if request.reply != nil {
			cause := request.writeFault
			if cause == nil {
				cause = fault
			}
			err = joinDistinct(err, cause)
		}
	} else {
		err = a.commitReleasedOutcome(ctx, request, err, result)
	}
	a.release = nil
	a.reportRelease(ctx, request, err)
}

// commitReleasedOutcome persists release and consumes an already-settled outcome on a successful parent stop.
func (a *actor) commitReleasedOutcome(
	ctx context.Context, request *releaseRequest, cause error, result workerResult,
) error {
	detail := unreported(cause, request.loss)
	err := joinDistinct(cause, a.commitRelease(ctx, request.reason, detail, result))
	if err != nil || !request.consumeOnCommit || request.consumed {
		return err
	}
	current := a.view.Current()
	if shouldConsumeStopOutcome(a.stoppedBy, current.Outcome.OrEmpty()) {
		return a.manager.consumeStopOutcome(ctx, current)
	}
	return nil
}

// reportRelease replies only after final observations and disposition have committed.
func (a *actor) reportRelease(ctx context.Context, request *releaseRequest, err error) {
	a.logReleased(ctx, request.reason, err)
	if request.reason == releaseStop && a.startReply != nil {
		a.replyStart(a.view.Failure.OrElse(execution.Preparing.Failure(execution.CodeLaunch, context.Canceled)))
	}
	if request.reason == releaseShutdown {
		a.replyStart(errors.Join(errClosing, err))
	}
	if request.reason != releaseStop && err != nil {
		a.manager.mu.Lock()
		a.manager.cleanupErr = errors.Join(a.manager.cleanupErr, err)
		a.manager.mu.Unlock()
	}
	if request.reply != nil {
		request.reply <- commandResult{
			outcome: a.view.Current().Outcome.OrEmpty(),
			err:     err,
		}
	}
}

// applyDrain commits only final observations from the generation being released.
func (a *actor) applyDrain(ctx context.Context, epoch uint64, events []DriverEvent) error {
	for i := range events {
		ev := &events[i]
		if ev.HandleEpoch != epoch || !a.isStopObservation(*ev) ||
			(isHandleLoss(*ev) && sameLoss(a.release.loss, ev.Cause)) {
			continue
		}
		if err := a.applyCurrent(ctx, *ev); err != nil {
			return err
		}
	}
	return nil
}

// isHandleLoss reports whether the event carries a lost runtime or observation stream.
func isHandleLoss(ev DriverEvent) bool {
	return ev.Kind == ProcessExit || ev.Kind == ObservationLost
}

// sameLoss checks whether the actor and worker observed the same underlying fault.
func sameLoss(recorded, reported error) bool {
	return recorded != nil && reported != nil && (errors.Is(recorded, reported) || errors.Is(reported, recorded))
}

// joinDistinct retains both causes when neither already accounts for the other.
func joinDistinct(primary, secondary error) error {
	switch {
	case primary == nil:
		return secondary
	case secondary == nil || errors.Is(primary, secondary):
		return primary
	}
	if group, ok := secondary.(interface{ Unwrap() []error }); ok {
		// An EPIPE or cleanup error can be joined with the same reader error already processed.
		for _, cause := range group.Unwrap() {
			primary = joinDistinct(primary, cause)
		}
		return primary
	}
	if errors.Is(secondary, primary) {
		return secondary
	}
	return errors.Join(primary, secondary)
}

// unreported omits causes already persisted as the handle loss from the release detail.
func unreported(cause, recorded error) error {
	if recorded == nil || cause == nil {
		return cause
	}
	if errors.Is(recorded, cause) {
		return nil
	}
	if group, ok := cause.(interface{ Unwrap() []error }); ok {
		var remaining error
		for _, part := range group.Unwrap() {
			remaining = joinDistinct(remaining, unreported(part, recorded))
		}
		return remaining
	}
	if errors.Is(cause, recorded) {
		return nil
	}
	return cause
}

// commitRelease persists the final state of a closed conversation.
func (a *actor) commitRelease(ctx context.Context, reason releaseReason, cause error, result workerResult) error {
	status := a.view.AfterRelease(a.saved.Request.BackendID, result.closeErr)
	if reason == releaseShutdown {
		if err := a.finishShutdown(ctx, status, cause); err != nil {
			return err
		}
	}
	if a.view.Outcome.IsNone() && reason == releaseStop {
		return a.commitStop(ctx, status, cause, result)
	}
	if a.runtime != "" {
		update := a.retainedReleaseUpdate(status, result.closeErr)
		update.Detail = releaseDetail(reason, joinDistinct(result.closeErr, cause))
		return a.commit(ctx, update)
	}
	if a.view.Status == execution.Error || a.view.Status == status {
		return nil
	}
	update := a.update(execution.SessionSuspended)
	update.View.Status = status
	update.Detail = releaseDetail(reason, cause)
	return a.commit(ctx, update)
}

// retainedReleaseUpdate resolves runtime retention and continuation eligibility after verified cleanup.
func (a *actor) retainedReleaseUpdate(status execution.Status, closeErr error) TurnUpdate {
	update := a.update(execution.RuntimeReleased)
	if closeErr != nil {
		update.Event = execution.RuntimeReleaseFailed
		if (a.view.Status == execution.Idle || a.view.Status == execution.Suspended) &&
			a.view.Outcome.IsSome() && a.hasResumableBinding() {
			update.Event = execution.RuntimeCleanupBlocked
		}
		// Keep a pending start eligible for reconciliation on restart.
		if a.view.Status != execution.Starting {
			update.View.Status = execution.Error
		}
		update.Detail = closeErr
		return update
	}
	a.clearReleasedRuntime(&update, closeErr)
	switch {
	case a.canResumeAfterCleanup():
		update.View.Status = execution.Suspended
	case a.view.Status != execution.Error:
		update.View.Status = status
	}
	if update.View.Status != a.view.Status {
		update.Event = execution.SessionSuspended
	}
	return update
}

// canResumeAfterCleanup allows only a session whose cleanup failure was its sole blocker.
func (a *actor) canResumeAfterCleanup() bool {
	return a.saved.CleanupBlocked && a.hasResumableBinding()
}

// hasResumableBinding checks the saved conversation before granting cleanup-only eligibility.
func (a *actor) hasResumableBinding() bool {
	return a.saved.Accepted && a.saved.Request.BackendID != "" && a.validateSaved(a.saved.Prepared) == nil
}

// releaseDetail preserves why a release was requested and the original cleanup or drain error.
func releaseDetail(reason releaseReason, cause error) error {
	if cause == nil {
		return errors.New(string(reason))
	}
	return fmt.Errorf("%s: %w", reason, cause)
}

// commitStop records the outcome of an unfinished turn after explicit interruption and cleanup.
func (a *actor) commitStop(ctx context.Context, status execution.Status, cause error, result workerResult) error {
	update := a.update(execution.TurnFinished)
	a.clearReleasedRuntime(&update, result.closeErr)
	if result.err != nil {
		failure := a.turnFailure(execution.CodeTurn, cause)
		return a.commitFailure(ctx, update.failed(status, failure), failure)
	}
	update.View = update.View.Stop(status)
	update.Detail = cause
	if a.view.Attempt == execution.Queued {
		return a.finishQueued(ctx, update, cause)
	}
	return a.commit(ctx, update)
}

// clearReleasedRuntime removes a retained resource only after its handle closes successfully.
func (a *actor) clearReleasedRuntime(update *TurnUpdate, closeErr error) {
	if a.runtime != "" && closeErr == nil {
		update.DriverState.Runtime = mo.Some("")
	}
}

// finishShutdown records a canceled candidate independently of an already accepted or settled turn.
func (a *actor) finishShutdown(ctx context.Context, status execution.Status, cause error) error {
	shutdownCause := errors.Join(errClosing, cause)
	candidate := a.candidateFailure(execution.CodeShutdown, shutdownCause)
	if a.view.Status != execution.Starting && a.startReply != nil && a.view.Attempt.Pending() {
		if err := a.recordSubmissionFailure(ctx, candidate, ""); err != nil {
			return err
		}
	}
	return a.finishFailure(ctx, status, a.turnFailure(execution.CodeShutdown, shutdownCause))
}
