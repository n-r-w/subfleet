package submission

import (
	"context"

	"github.com/google/uuid"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// Guidance belongs only to the targeted turn and never replaces its ordinary input.
type Guidance struct {
	// delivery identifies the expected echoed user item proving steer delivery.
	delivery userDelivery
	// operation is the caller's steering action identifier.
	operation string
	// turn is the active native turn targeted by this steer.
	turn string
}

// Steer requires both an active local attempt and the matching native turn.
func (s *State) Steer(
	handleCtx, ctx context.Context,
	action chat.Action,
	images []chat.ImageInput,
	attempt int64,
) error {
	turn := s.Callbacks.ActiveTurnID()
	if turn == "" || attempt != action.AttemptID {
		return uc.RefusalError{Cause: uc.ErrStaleHandle}
	}
	client, err := uuid.NewRandom()
	if err != nil {
		return err
	}
	delivery := userDelivery{
		ClientID:  client.String(),
		Content:   inputParts(action.Text, images),
		AttemptID: attempt,
	}
	method, params := s.turnRequest(delivery, turn)
	if len(images) > 0 {
		if err = checkFrame(params); err != nil {
			return uc.RefusalError{Cause: err}
		}
	}
	barrier := uc.NewBarrierEvent(uc.TurnEffect, s.Request.Epoch).ForAttempt(attempt)
	barrier.ItemID = action.ID
	if err = barrier.Publish(ctx, s.Events); err != nil {
		return uc.RefusalError{Cause: err}
	}
	// The target is already known. Process its events in wire order even if
	// the peer exits after emitting the user item but before replying.
	s.Guidance = Guidance{
		operation: action.ID,
		turn:      turn,
		delivery:  delivery,
	}
	raw, err := s.Transport.Call(ctx, method, params, func(frame framing.Envelope) error {
		return s.Callbacks.Observe(handleCtx, frame)
	})
	if err == nil {
		_, err = acceptedID(s.Seen, method, turn, raw)
	}
	if err != nil {
		s.Guidance = Guidance{}
		if correlatedRefusal(err) {
			err = uc.RefusalError{Cause: err}
		}
	}
	return err
}

// ObserveGuidance treats a steer acknowledgement as queued until the user item appears.
func (s *State) ObserveGuidance(ctx context.Context, frame framing.Envelope) error {
	g := s.Guidance
	if g.turn == "" {
		return nil
	}
	if g.turn != s.Callbacks.ActiveTurnID() {
		s.Guidance = Guidance{}
		return nil
	}
	if !g.delivery.matches(frame, *s.Thread, g.turn) {
		return nil
	}
	s.Guidance = Guidance{}
	event := uc.NewBarrierEvent(uc.SteeringDelivered, s.Request.Epoch).ForAttempt(g.delivery.AttemptID)
	event.ItemID = g.operation
	return event.Publish(ctx, s.Events)
}
