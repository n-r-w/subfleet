package session

import (
	"context"
	"errors"
	"time"

	"github.com/samber/mo"

	state "github.com/n-r-w/subfleet/internal/domain/session"
)

const (
	// codeSteeringUnconfirmed identifies a queued input with unverified delivery.
	codeSteeringUnconfirmed = "steering_delivery_unconfirmed"
	// steeringUnconfirmed explains why the candidate did not receive a result.
	steeringUnconfirmed = "the backend queued the steering input but did not confirm delivery"
)

// acknowledgeSteering commits queue insertion without changing the owner of subsequent progress.
func (a *actor) acknowledgeSteering(ctx context.Context) error {
	if a.startReply == nil || a.stopCanceled || a.view.Status != state.Running {
		return ErrStaleHandle
	}
	update := a.update(state.InputQueued)
	update.EventPromptNumber = update.nextPromptNumber()
	update.Prompt = a.prompt
	if err := a.commit(ctx, update); err != nil {
		return err
	}
	a.queued = true
	a.replyStart(nil)
	a.logTurnQueued(ctx, update.EventPromptNumber)
	return nil
}

// deliverSteering transfers observation ownership only when the backend reports delivery.
func (a *actor) deliverSteering(ctx context.Context) error {
	if !a.queued || a.view.Status != state.Running {
		return ErrStaleHandle
	}
	if err := a.commit(ctx, a.update(state.TurnAccepted).accepted(a.prompt, a.withContext)); err != nil {
		return err
	}
	a.queued, a.accepted = false, true
	a.logTurnAccepted(ctx, turnKindSteer, true)
	return nil
}

// finishQueued settles both turns together so wait cannot mistake the old answer for the candidate's result.
func (a *actor) finishQueued(ctx context.Context, prior TurnUpdate, cause error) error {
	err := a.commit(ctx, prior, prior.queuedFailure(cause))
	a.queued = false
	if a.release == nil {
		a.detach()
	}
	return err
}

// queuedFailure records the separate queued candidate without claiming it was accepted by the turn.
func (prior TurnUpdate) queuedFailure(cause error) TurnUpdate {
	next := prior.followedBy(state.SteeringFailed)
	next.View.Status = state.Suspended
	if prior.View.Status == state.Error {
		next.View.Status = state.Error
	}
	next.View.Outcome = mo.Some(state.Failed)
	next.View.Response = mo.None[string]()
	next.View.Failure = mo.Some(state.FailureError{
		Code:           codeSteeringUnconfirmed,
		Message:        errors.Join(errors.New(steeringUnconfirmed), cause).Error(),
		Uncertain:      true,
		MayHaveEffects: false,
	})
	next.PromptNumber++
	next.EventPromptNumber = next.PromptNumber
	next.At = prior.At
	next.StartedAt = time.Time{}
	if prior.View.Outcome.OrEmpty() == state.Stopped && cause == nil {
		next.Event = state.TurnFinished
		next.View.Outcome = mo.Some(state.Stopped)
		next.View.Failure = mo.None[state.FailureError]()
	}
	return next
}
