package session

import (
	"context"
	"errors"
	"time"

	"github.com/samber/mo"

	state "github.com/n-r-w/subfleet-go/internal/domain/session"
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
	reason     releaseReason
	reply      chan commandResult
	loss       error
	writeFault error
}

// releaseHandle schedules interruption and cleanup of the exact owned handle.
func (a *actor) releaseHandle(ctx context.Context, jobs chan<- func() workerResult) {
	handle, cancel, epoch := a.handle, a.cancelHandle, a.saved.Request.Epoch
	interrupt := a.release.reason == releaseStop && a.view.Outcome.IsNone()
	a.busy = true
	jobs <- func() workerResult {
		result := workerResult{epoch: epoch, handle: nil, released: true, drained: nil, err: nil, closeErr: nil}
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
		}
		return result
	}
}

// finishRelease applies the drain before suspending and never replaces an existing outcome.
func (a *actor) finishRelease(ctx context.Context, result workerResult) {
	request := a.release
	current := a.saved.Request.Epoch
	a.detach()
	a.handle = nil
	var drainErr error
	if result.epoch == current && a.storageFault() == nil {
		drainErr = a.applyDrain(ctx, current, result.drained)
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
		detail := unreported(err, request.loss)
		err = joinDistinct(err, a.commitRelease(ctx, request.reason, detail, result))
	}
	a.release = nil
	if request.reason == releaseShutdown {
		a.replyStart(errors.Join(errClosing, err))
	}
	if request.reason != releaseStop && err != nil {
		a.manager.mu.Lock()
		a.manager.cleanupErr = errors.Join(a.manager.cleanupErr, err)
		a.manager.mu.Unlock()
	}
	if request.reply != nil {
		request.reply <- commandResult{outcome: a.view.Outcome.OrEmpty(), err: err}
	}
}

// applyDrain commits only final observations from the generation being released.
func (a *actor) applyDrain(ctx context.Context, epoch uint64, events []DriverEvent) error {
	for i := range events {
		ev := &events[i]
		if ev.HandleEpoch != epoch || !a.isStopObservation(ev.Kind) ||
			((ev.Kind == ProcessExit || ev.Kind == ObservationLost) && sameLoss(a.release.loss, ev.Cause)) {
			continue
		}
		if err := a.applyCurrent(ctx, *ev); err != nil {
			return err
		}
	}
	return nil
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
	status := state.Suspended
	if a.saved.Request.BackendID == "" || result.closeErr != nil {
		status = state.Error
	}
	if reason == releaseShutdown {
		if err := a.finishShutdown(ctx, status, cause); err != nil {
			return err
		}
	}
	if a.view.Outcome.IsNone() && reason == releaseStop {
		return a.commitStop(ctx, status, cause, result)
	}
	persistStatus := a.view.Status != state.Error && a.view.Status != status
	update := a.update(state.RuntimeReleased)
	a.clearReleasedRuntime(&update, result)
	if persistStatus {
		update.Event, update.View.Status = state.SessionSuspended, status
	} else if update.DriverState.Runtime.IsNone() {
		return nil
	}
	update.Detail = string(reason)
	if cause != nil {
		update.Detail += ": " + cause.Error()
	}
	return a.commit(ctx, update)
}

// commitStop records the outcome of an unfinished turn after explicit interruption and cleanup.
func (a *actor) commitStop(ctx context.Context, status state.Status, cause error, result workerResult) error {
	update := a.update(state.TurnFinished)
	a.clearReleasedRuntime(&update, result)
	if result.err != nil {
		failure := a.turnFailure(codeTurn, cause)
		return a.commitFailure(ctx, update.failed(status, failure), failure)
	}
	update.View.Status, update.View.Outcome = status, mo.Some(state.Stopped)
	if cause != nil {
		update.Detail = cause.Error()
	}
	if a.queued {
		return a.finishQueued(ctx, update, cause)
	}
	return a.commit(ctx, update)
}

// clearReleasedRuntime removes a retained resource only after its handle closes successfully.
func (a *actor) clearReleasedRuntime(update *TurnUpdate, result workerResult) {
	if a.retained && result.closeErr == nil {
		update.DriverState.Runtime = mo.Some("")
	}
}

// finishShutdown records a canceled candidate independently of an already accepted or settled turn.
func (a *actor) finishShutdown(ctx context.Context, status state.Status, cause error) error {
	shutdownCause := errors.Join(errClosing, cause)
	candidate := a.candidateFailure(codeShutdown, shutdownCause)
	if a.view.Status != state.Starting && candidate.Uncertain {
		if err := a.recordSubmissionFailure(ctx, candidate, ""); err != nil {
			return err
		}
	}
	return a.finishFailure(ctx, status, a.turnFailure(codeShutdown, shutdownCause))
}
