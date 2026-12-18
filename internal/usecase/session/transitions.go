package session

import (
	"context"
	"errors"

	"github.com/samber/mo"

	state "github.com/n-r-w/subfleet/internal/domain/session"
)

// applyEvent processes one driver event and acknowledges its commit barrier.
func (a *actor) applyEvent(ctx context.Context, ev DriverEvent) {
	err := ErrStaleHandle
	if a.epoch == ev.HandleEpoch || a.acceptStopObservation(ev) {
		err = a.applyCurrent(ctx, ev)
	}
	if ev.Ack != nil {
		ev.Ack <- err
	}
}

// acceptStopObservation keeps final observations from the retiring handle until its drain takes over.
func (a *actor) acceptStopObservation(ev DriverEvent) bool {
	return a.release != nil && a.release.reason == releaseStop && a.storageFault() == nil &&
		a.saved.Request.Epoch == ev.HandleEpoch && a.isStopObservation(ev.Kind)
}

// isStopObservation accepts final observations, including delivery of an acknowledged queue entry.
func (a *actor) isStopObservation(kind DriverEventKind) bool {
	return kind == Output || kind == CheckpointSaved || kind == TurnSettled || kind == ProcessExit ||
		kind == ObservationLost || kind == InterruptIntent ||
		(a.queued && (kind == SteeringDelivered || kind == TurnConflict))
}

// applyCurrent maps protocol events to domain transitions in stream order.
func (a *actor) applyCurrent(ctx context.Context, ev DriverEvent) error {
	switch ev.Kind {
	case BackendSessionBound:
		return a.bindBackend(ctx, ev.BackendID.OrEmpty())
	case LaunchBound:
		update := a.update(state.LaunchBound)
		update.Binding = ev.Binding
		return a.commit(ctx, update)
	case RuntimeBound:
		update := a.update(state.RuntimeBound)
		update.DriverState = ev.DriverState
		return a.commit(ctx, update)
	case CheckpointSaved:
		return a.recordCheckpoint(ctx, ev)
	case InputSent, GuidedInputSent:
		return a.recordInputAttempt(ctx, ev)
	case InterruptIntent:
		return a.recordInterruptIntent(ctx)
	case TurnAccepted:
		return a.acceptTurn(ctx, ev)
	case SteeringQueued:
		return a.acknowledgeSteering(ctx)
	case SteeringDelivered:
		return a.deliverSteering(ctx)
	case TurnConflict, OverlappingStart:
		return a.failOverlappingTurns(ctx, ev)
	case SubmissionRejected:
		return a.rejectSubmission(ctx, ev.Cause)
	case Output:
		return a.recordOutput(ctx, ev)
	case TurnSettled:
		return a.settle(ctx, ev)
	case ProcessExit, ObservationLost:
		return a.recordLoss(ctx, ev)
	}
	return nil
}

// recordInterruptIntent authorizes interruption only while the current accepted turn is unfinished.
func (a *actor) recordInterruptIntent(ctx context.Context) error {
	if a.view.Status != state.Running {
		return ErrStaleHandle
	}
	return a.commit(ctx, a.update(state.InterruptIntent))
}

// recordLoss preserves whether a failed observation established process exit.
func (a *actor) recordLoss(ctx context.Context, ev DriverEvent) error {
	if ev.Kind == ProcessExit {
		return a.backendLoss(ctx, codeExit, state.ProcessExited, ev)
	}
	return a.backendLoss(ctx, codeTurn, state.ObservationLost, ev)
}

// bindBackend stores the native identity before a driver can rely on it.
func (a *actor) bindBackend(ctx context.Context, id string) error {
	update := a.update(state.BackendBound)
	update.BackendID = id
	if err := a.commit(ctx, update); err != nil {
		return err
	}
	a.saved.Request.BackendID = id
	a.logBackendBound(ctx, id)
	return nil
}

// recordCheckpoint advances the observation of a still-active turn.
func (a *actor) recordCheckpoint(ctx context.Context, ev DriverEvent) error {
	if a.view.Status != state.Running {
		return nil
	}
	update := a.update(state.CheckpointSaved)
	update.DriverState = ev.DriverState
	return a.commitObservation(ctx, ev.ProgressBatch, update)
}

// commitObservation keeps attributable output and its cursor or terminal disposition in one transaction.
func (a *actor) commitObservation(
	ctx context.Context, progress []state.Progress, final TurnUpdate, following ...TurnUpdate,
) error {
	if len(progress) == 0 {
		return a.commit(ctx, final, following...)
	}
	updates := make([]TurnUpdate, 0, len(progress)+1+len(following))
	output := a.update(state.Output)
	output.At = final.At
	for _, entry := range progress {
		output.Progress = entry
		updates = append(updates, output)
	}
	if final.Event == state.CheckpointSaved {
		updates[len(updates)-1].DriverState = final.DriverState
	} else {
		updates = append(updates, final)
	}
	updates = append(updates, following...)
	for i := range updates {
		updates[i].View.Revision = a.view.Revision + int64(i) + 1
	}
	return a.commit(ctx, updates[0], updates[1:]...)
}

// recordInputAttempt writes the durability barrier before the worker can write a prompt.
func (a *actor) recordInputAttempt(ctx context.Context, ev DriverEvent) error {
	if a.stopCanceled {
		return ErrStaleHandle
	}
	update := a.update(state.InputSent)
	update.DriverState = ev.DriverState
	update.EventPromptNumber = update.nextPromptNumber()
	if err := a.commit(ctx, update); err != nil {
		return err
	}
	a.attempted = true
	a.withContext = ev.Kind == GuidedInputSent
	return nil
}

// recordOutput journals progress only while the current turn owns observation.
func (a *actor) recordOutput(ctx context.Context, ev DriverEvent) error {
	if a.view.Status != state.Running {
		return nil
	}
	update := a.update(state.Output)
	update.Progress = ev.Progress.OrEmpty()
	update.DriverState = ev.DriverState
	update.EventPromptNumber -= ev.PriorTurns
	return a.commit(ctx, update)
}

// rejectSubmission records a correlated unsuccessful response before subsequent protocol events.
func (a *actor) rejectSubmission(ctx context.Context, cause error) error {
	if a.stopCanceled {
		return ErrStaleHandle
	}
	a.failJob(ctx, cause)
	return nil
}

// acceptTurn replaces the current view only after the backend acknowledgment commits.
func (a *actor) acceptTurn(ctx context.Context, ev DriverEvent) error {
	if a.startReply == nil || a.stopCanceled {
		return ErrStaleHandle
	}
	update := a.update(state.TurnAccepted).accepted(a.prompt, a.withContext)
	steered := update.Event == state.TurnSteered
	update.DriverState = ev.DriverState
	update.BackendID = ev.BackendID.OrEmpty()
	if err := a.commit(ctx, update); err != nil {
		return err
	}
	if update.BackendID != "" {
		a.saved.Request.BackendID = update.BackendID
	}
	a.accepted = true
	a.replyStart(nil)
	a.logTurnAccepted(ctx, a.turnKind, steered)
	return nil
}

// accepted starts the next turn from its predecessor without publishing either one.
func (u TurnUpdate) accepted(prompt string, withContext bool) TurnUpdate {
	u.PromptNumber = u.nextPromptNumber()
	u.EventPromptNumber = u.PromptNumber
	if u.View.Status == state.Running {
		u.Event = state.TurnSteered
	}
	u.View.Status = state.Running
	u.View.Outcome = mo.None[state.Outcome]()
	u.View.Response = mo.None[string]()
	u.View.Failure = mo.None[state.FailureError]()
	u.Prompt = prompt
	if withContext {
		u.Assignment = AssignmentDelivered
	} else {
		u.Assignment = AssignmentDeferPending
	}
	u.StartedAt = u.At
	return u
}

// failOverlappingTurns records both acknowledged prompts without trusting their untagged output.
func (a *actor) failOverlappingTurns(ctx context.Context, ev DriverEvent) error {
	if a.view.Status != state.Running || (!a.queued && (a.startReply == nil || a.stopCanceled)) {
		return ErrStaleHandle
	}
	prior := a.failedTurn(state.Suspended, a.turnFailure(codeTurn, ev.Cause))
	if a.queued {
		return a.finishQueued(ctx, prior, ev.Cause)
	}
	failure := a.candidateFailure(codeSubmission, ev.Cause)
	// The journal needs a turn for the failed candidate even when delivery is unconfirmed.
	deliveredContext := ev.Kind == OverlappingStart && a.withContext
	accepted := prior.followedBy(state.TurnAccepted).accepted(a.prompt, deliveredContext)
	failed := accepted.followedBy(state.TurnFinished).failed(state.Suspended, failure)
	if err := a.commit(ctx, prior, accepted, failed); err != nil {
		return err
	}
	a.reportFailure(ctx, failure)
	a.detach()
	return nil
}

// nextPromptNumber leaves the reserved first number in place until its acknowledgment.
func (u TurnUpdate) nextPromptNumber() int64 {
	if u.View.Status == state.Starting {
		return u.PromptNumber
	}
	return u.PromptNumber + 1
}

// settle commits the response or observes the backend's terminal failure.
func (a *actor) settle(ctx context.Context, ev DriverEvent) error {
	if a.view.Status != state.Running {
		return nil
	}
	result := ev.Result.OrEmpty()
	update := a.update(state.TurnFinished)
	update.DriverState = ev.DriverState
	update.Detail = ev.Cause
	update.View.Status = state.Idle
	switch {
	case result.Stopped:
		update.View.Outcome = mo.Some(state.Stopped)
	case result.Failure == nil:
		update.View.Outcome = mo.Some(state.Completed)
		update.View.Response = mo.Some(result.Response)
	default:
		code := codeTurn
		if result.NonResumable {
			code = codeCorrupted
			update.View.Status = state.Error
		}
		update.View.Outcome = mo.Some(state.Failed)
		update.View.Failure = mo.Some(
			state.FailureError{
				Code:           code,
				Cause:          result.Failure,
				Uncertain:      false,
				MayHaveEffects: false,
			},
		)
	}
	startedAt := a.startedAt
	if a.queued {
		err := a.finishQueued(ctx, update, result.Failure)
		if err != nil {
			return err
		}
		a.logSettledOutcome(ctx, update.View, result.Failure != nil, startedAt, update.At)
		if queuedFailure, ok := a.view.Failure.Get(); ok {
			a.logTurnFailure(ctx, queuedFailure)
		}
		return nil
	}
	if err := a.commitObservation(ctx, ev.ProgressBatch, update); err != nil {
		return err
	}
	if update.View.Status == state.Error {
		a.detach()
	} else {
		a.idleSince = update.At
	}
	a.logSettledOutcome(ctx, a.view, result.Failure != nil, startedAt, update.At)
	return nil
}

// backendLoss fails unfinished work but never overwrites a committed terminal response.
func (a *actor) backendLoss(ctx context.Context, code string, kind state.EventKind, ev DriverEvent) error {
	cause := ev.Cause
	if cause == nil {
		cause = errors.New("backend closed without reporting a cause")
	}
	stopping := a.release != nil && a.release.reason == releaseStop
	if stopping {
		a.release.loss = joinDistinct(a.release.loss, cause)
	}
	defer a.detach()
	if a.startReply != nil && !a.accepted && a.view.Status != state.Starting {
		if err := a.recordSubmissionFailure(ctx, a.candidateFailure(code, cause), ""); err != nil {
			return err
		}
	}
	if a.view.Outcome.IsNone() {
		afterLoss := state.Error
		if a.view.Status == state.Running && kind == state.ObservationLost && stopping {
			afterLoss = state.Suspended
		}
		failure := a.turnFailure(code, cause)
		update := a.failedTurn(afterLoss, failure)
		update.PaneScreen = ev.PaneScreen
		if len(ev.ProgressBatch) == 0 {
			return a.commitFailure(ctx, update, failure)
		}
		if err := a.commitObservation(ctx, ev.ProgressBatch, update); err != nil {
			return err
		}
		a.reportFailure(ctx, failure)
		return nil
	}
	update := a.update(kind)
	update.Detail = cause
	update.PaneScreen = ev.PaneScreen
	if err := a.commit(ctx, update); err != nil {
		return err
	}
	a.logBackendLoss(ctx, kind, cause)
	return nil
}
