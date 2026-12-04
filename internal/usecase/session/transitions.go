package session

import (
	"context"
	"errors"
	"log/slog"

	"github.com/samber/mo"

	state "github.com/n-r-w/subfleet-go/internal/domain/session"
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
	return kind == Output || kind == TurnSettled || kind == ProcessExit || kind == ObservationLost ||
		(a.queued && (kind == SteeringDelivered || kind == TurnConflict))
}

// applyCurrent maps protocol events to domain transitions in stream order.
func (a *actor) applyCurrent(ctx context.Context, ev DriverEvent) error {
	switch ev.Kind {
	case BackendSessionBound:
		update := a.update(state.BackendBound)
		update.BackendID = ev.BackendID.OrEmpty()
		if err := a.commit(ctx, update); err != nil {
			return err
		}
		a.saved.Request.BackendID = update.BackendID
	case LaunchBound:
		update := a.update(state.LaunchBound)
		update.Binding = ev.Binding
		return a.commit(ctx, update)
	case InputSent:
		return a.recordInputAttempt(ctx)
	case TurnAccepted:
		return a.acceptTurn(ctx)
	case SteeringQueued:
		return a.acknowledgeSteering(ctx)
	case SteeringDelivered:
		return a.deliverSteering(ctx)
	case TurnConflict:
		return a.failOverlappingTurns(ctx, ev.Cause)
	case SubmissionRejected:
		return a.rejectSubmission(ctx, ev.Cause)
	case Output:
		return a.recordOutput(ctx, ev.Progress.OrEmpty(), ev.PriorTurns)
	case TurnSettled:
		if a.view.Status == state.Running {
			return a.settle(ctx, ev.Result.OrEmpty(), ev.Cause)
		}
	case ProcessExit:
		return a.backendLoss(ctx, codeExit, state.ProcessExited, ev.Cause)
	case ObservationLost:
		return a.backendLoss(ctx, codeTurn, state.ObservationLost, ev.Cause)
	}
	return nil
}

// recordInputAttempt writes the durability barrier before the worker can write a prompt.
func (a *actor) recordInputAttempt(ctx context.Context) error {
	if a.stopCanceled {
		return ErrStaleHandle
	}
	update := a.update(state.InputSent)
	update.EventPromptNumber = update.nextPromptNumber()
	if err := a.commit(ctx, update); err != nil {
		return err
	}
	a.attempted = true
	return nil
}

// recordOutput journals progress only while the current turn owns observation.
func (a *actor) recordOutput(ctx context.Context, progress state.Progress, priorTurns int64) error {
	if a.view.Status != state.Running {
		return nil
	}
	update := a.update(state.Output)
	update.Progress = progress
	update.EventPromptNumber -= priorTurns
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
func (a *actor) acceptTurn(ctx context.Context) error {
	if a.startReply == nil || a.stopCanceled {
		return ErrStaleHandle
	}
	if err := a.commit(ctx, a.update(state.TurnAccepted).accepted(a.prompt)); err != nil {
		return err
	}
	a.accepted = true
	a.replyStart(nil)
	slog.InfoContext(ctx, sessionAccepted, "session_id", a.view.ID)
	return nil
}

// accepted starts the next turn from its predecessor without publishing either one.
func (u TurnUpdate) accepted(prompt string) TurnUpdate {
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
	u.StartedAt = u.At
	return u
}

// failOverlappingTurns records both acknowledged prompts without trusting their untagged output.
func (a *actor) failOverlappingTurns(ctx context.Context, cause error) error {
	if a.view.Status != state.Running || (!a.queued && (a.startReply == nil || a.stopCanceled)) {
		return ErrStaleHandle
	}
	prior := a.failedTurn(state.Suspended, a.turnFailure(codeTurn, cause))
	if a.queued {
		return a.finishQueued(ctx, prior, cause)
	}
	failure := a.candidateFailure(codeSubmission, cause)
	accepted := prior.followedBy(state.TurnAccepted).accepted(a.prompt)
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
func (a *actor) settle(ctx context.Context, result Settlement, note error) error {
	update := a.update(state.TurnFinished)
	if note != nil {
		update.Detail = note.Error()
	}
	update.View.Status = state.Idle
	switch {
	case result.Stopped:
		update.View.Outcome = mo.Some(state.Stopped)
	case result.Failure == nil:
		update.View.Outcome = mo.Some(state.Completed)
		update.View.Response = mo.Some(result.Response)
	default:
		update.View.Outcome = mo.Some(state.Failed)
		update.View.Failure = mo.Some(
			state.FailureError{
				Code:           codeTurn,
				Message:        result.Failure.Error(),
				Uncertain:      false,
				MayHaveEffects: false,
			},
		)
	}
	if a.queued {
		return a.finishQueued(ctx, update, result.Failure)
	}
	if err := a.commit(ctx, update); err != nil {
		return err
	}
	a.idleSince = update.At
	slog.InfoContext(ctx, sessionSettled, "session_id", a.view.ID, "outcome", a.view.Outcome.OrEmpty())
	return nil
}

// backendLoss fails unfinished work but never overwrites a committed terminal response.
func (a *actor) backendLoss(ctx context.Context, code string, kind state.EventKind, cause error) error {
	if cause == nil {
		cause = errors.New("backend closed without reporting a cause")
	}
	if a.release != nil && a.release.reason == releaseStop {
		a.release.loss = joinDistinct(a.release.loss, cause)
	}
	defer a.detach()
	if a.startReply != nil && !a.accepted && a.view.Status != state.Starting {
		if err := a.recordSubmissionFailure(ctx, a.candidateFailure(code, cause)); err != nil {
			return err
		}
	}
	if a.view.Outcome.IsNone() {
		afterLoss := state.Error
		if kind == state.ObservationLost && a.release != nil && a.release.reason == releaseStop {
			afterLoss = state.Suspended
		}
		return a.finishFailure(ctx, afterLoss, a.turnFailure(code, cause))
	}
	update := a.update(kind)
	update.Detail = cause.Error()
	return a.commit(ctx, update)
}
