package execution

import (
	"context"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// acknowledgeSteering commits queue insertion without changing the owner of subsequent progress.
func (a *actor) acknowledgeSteering(ctx context.Context) error {
	number, ok := a.view.QueueSteering(a.saved.PromptNumber)
	if a.startReply == nil || a.release != nil || !ok {
		return ErrStaleHandle
	}
	update := a.update(execution.InputQueued)
	update.View.Attempt = execution.Queued
	update.EventPromptNumber = number
	update.Prompt = a.prompt
	if err := a.commit(ctx, update); err != nil {
		return err
	}
	a.replyStart(nil)
	a.logTurnQueued(ctx, update.EventPromptNumber)
	return nil
}

// deliverSteering transfers observation ownership only when the backend reports delivery.
func (a *actor) deliverSteering(ctx context.Context) error {
	if !a.view.CanDeliverSteering() {
		return ErrStaleHandle
	}
	if err := a.commit(ctx, a.update(execution.TurnAccepted).accepted(a.prompt, a.withContext)); err != nil {
		return err
	}
	a.logTurnAccepted(ctx, turnKindSteer, true)
	return nil
}

// finishQueued settles both turns together so wait cannot mistake the old answer for the candidate's result.
func (a *actor) finishQueued(ctx context.Context, prior TurnUpdate, cause error) error {
	err := a.commit(ctx, prior, prior.queuedFailure(cause))
	if a.release == nil {
		a.detach()
	}
	return err
}

// queuedFailure records the separate queued candidate without claiming it was accepted by the turn.
func (prior TurnUpdate) queuedFailure(cause error) TurnUpdate {
	next := prior.followedBy(execution.SteeringFailed)
	next.View, next.Event = next.View.UnconfirmedSteering(cause)
	next.PromptNumber = next.View.NextPrompt(prior.PromptNumber)
	next.EventPromptNumber = next.PromptNumber
	next.At = prior.At
	next.StartedAt = time.Time{}
	return next
}
