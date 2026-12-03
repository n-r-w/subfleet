package session

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/samber/mo"

	state "github.com/n-r-w/subfleet-go/internal/domain/session"
)

// applyEvent processes one driver event and acknowledges its commit barrier.
func (a *actor) applyEvent(ctx context.Context, ev DriverEvent) {
	err := ErrStaleHandle
	if a.epoch == ev.HandleEpoch {
		err = a.applyCurrent(ctx, ev)
	}
	if ev.Ack != nil {
		ev.Ack <- err
	}
}

// applyCurrent maps protocol events to domain transitions in stream order.
func (a *actor) applyCurrent(ctx context.Context, ev DriverEvent) error {
	switch ev.Kind {
	case BackendSessionBound:
		update := a.update(state.BackendBound)
		update.BackendID = ev.BackendID.OrEmpty()
		return a.commit(ctx, update)
	case InputSent:
		if err := a.commit(ctx, a.update(state.InputSent)); err != nil {
			return err
		}
		a.attempted = true
	case TurnAccepted:
		a.startedAt = time.Now()
		update := a.update(state.TurnAccepted)
		update.View.Status = state.Running
		update.Prompt = a.prompt
		if err := a.commit(ctx, update); err != nil {
			return err
		}
		a.accepted = true
		a.replyStart(nil)
		slog.InfoContext(ctx, sessionAccepted, "session_id", a.view.ID)
	case Output:
		if a.view.Status == state.Running {
			update := a.update(state.Output)
			update.Progress = ev.Progress.OrEmpty()
			return a.commit(ctx, update)
		}
	case TurnSettled:
		if a.view.Status == state.Running {
			return a.settle(ctx, ev.Result.OrEmpty())
		}
	case ProcessExit:
		return a.processExit(ctx, ev.Cause)
	}
	return nil
}

// settle commits the response or observes the backend's terminal failure.
func (a *actor) settle(ctx context.Context, result Settlement) error {
	update := a.update(state.TurnFinished)
	update.View.Status = state.Idle
	if result.Failure == nil {
		update.View.Outcome = mo.Some(state.Completed)
		update.View.Response = mo.Some(result.Response)
	} else {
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
	if err := a.commit(ctx, update); err != nil {
		return err
	}
	slog.InfoContext(ctx, sessionSettled, "session_id", a.view.ID, "outcome", a.view.Outcome.OrEmpty())
	return nil
}

// processExit fails unfinished work but never overwrites a committed terminal response.
func (a *actor) processExit(ctx context.Context, cause error) error {
	if cause == nil {
		cause = errors.New("backend closed before reporting its exit status")
	}
	if a.view.Outcome.IsNone() {
		a.fail(ctx, codeExit, cause, a.attempted && !a.accepted)
		a.detach()
		return nil
	}
	update := a.update(state.ProcessExited)
	update.ExitDetail = cause.Error()
	err := a.commit(ctx, update)
	a.detach()
	return err
}
