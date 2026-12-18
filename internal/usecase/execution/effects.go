package execution

import (
	"context"

	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// authorizeActive keeps the current instruction independent of a later admission.
// A retry records dispatch against the accepted prompt, not the candidate's phase or number.
func (a *actor) authorizeActive(ctx context.Context, ev DriverEvent) error {
	if ev.AttemptID == 0 || ev.AttemptID != a.turnAttempt || a.view.Status != execution.Running || a.release != nil {
		return ErrStaleHandle
	}
	if ev.Kind == RetryInput {
		if err := a.checkCancellation(ctx); err != nil {
			return err
		}
		if err := a.commit(ctx, a.update(execution.InputSent)); err != nil {
			return err
		}
	}
	return a.checkCancellation(ctx)
}

// authorizeCandidate allows setup until the single durable input barrier closes preparation.
func (a *actor) authorizeCandidate(ctx context.Context, ev DriverEvent) error {
	if !a.submitting(ev) || a.view.Attempt != execution.Preparing {
		return ErrStaleHandle
	}
	if err := a.checkCancellation(ctx); err != nil || ev.Kind == PrepareEffect {
		return err
	}
	var err error
	//exhaustive:ignore applyCurrent routes only preparation events here.
	switch ev.Kind {
	case BackendSessionBound:
		err = a.bindBackend(ctx, ev.BackendID.OrEmpty())
	case LaunchBound:
		update := a.update(execution.LaunchBound)
		update.Binding = ev.Binding
		err = a.commit(ctx, update)
	case RuntimeBound:
		update := a.update(execution.RuntimeBound)
		update.DriverState = ev.DriverState
		err = a.commit(ctx, update)
	case InputSent, GuidedInputSent:
		err = a.recordInputAttempt(ctx, ev)
	case InterruptIntent:
		err = a.recordInterruptIntent(ctx)
	default:
		return ErrStaleHandle
	}
	if err != nil {
		return err
	}
	return a.checkCancellation(ctx)
}

// checkCancellation orders the grant against Stop or shutdown arriving during a commit.
// No registry lock spans storage or driver I/O.
func (a *actor) checkCancellation(ctx context.Context) error {
	if store := a.manager.managed.services.Stops; store != nil {
		if err := store.Fenced(ctx, a.view.ID); err != nil {
			return err
		}
	}
	a.manager.mu.Lock()
	defer a.manager.mu.Unlock()
	if a.manager.closing {
		return ErrStaleHandle
	}
	for i := range a.pending {
		if a.pending[i].kind == stopCommand {
			return ErrStaleHandle
		}
	}
	return nil
}

// submitting identifies an outstanding worker request, even on a reused handle.
func (a *actor) submitting(ev DriverEvent) bool {
	return ev.AttemptID != 0 && ev.AttemptID == a.view.Version.AttemptID && a.startReply != nil && a.release == nil
}

// queuedDisposition identifies the queued candidate even after the submitting worker has returned.
func (a *actor) queuedDisposition(ev DriverEvent) bool {
	return a.view.Attempt == execution.Queued && ev.AttemptID == a.view.Version.AttemptID &&
		(ev.Kind == SteeringDelivered || ev.Kind == TurnConflict)
}

// applyDisposition permits rejection before dispatch, but never acceptance without committed intent.
// A queued input has already replied to its caller and can still be delivered during the Stop drain.
func (a *actor) applyDisposition(ctx context.Context, ev DriverEvent) error {
	if a.queuedDisposition(ev) {
		if ev.Kind == SteeringDelivered {
			return a.deliverSteering(ctx)
		}
		return a.failOverlappingTurns(ctx, ev)
	}
	if !a.submitting(ev) {
		return ErrStaleHandle
	}
	if ev.Kind == SubmissionRejected {
		a.failJob(ctx, ev.Cause)
		return a.storageFault()
	}
	if a.view.Attempt != execution.Dispatching {
		return ErrStaleHandle
	}
	//exhaustive:ignore applyCurrent routes only dispositions here.
	switch ev.Kind {
	case TurnAccepted:
		return a.acceptTurn(ctx, ev)
	case SteeringQueued:
		return a.acknowledgeSteering(ctx)
	case TurnConflict, OverlappingStart:
		return a.failOverlappingTurns(ctx, ev)
	}
	return ErrStaleHandle
}
