package codex

import (
	"context"
	"errors"
	"fmt"

	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

// interrupt waits for the targeted terminal even when the interrupt request is refused.
func (s *protocol) interrupt(ctx context.Context) error {
	if s.uncertain != nil {
		return s.uncertain
	}
	if s.active.id == "" {
		return nil
	}
	params := map[string]string{nativeThreadKey: s.thread, "turnId": s.active.id}
	observe := s.observer(ctx)
	_, requestErr := s.call(ctx, turnInterrupt, params, observe)
	refusal, refused := errors.AsType[rpcError](requestErr)
	if requestErr != nil && !refused {
		return requestErr
	}
	if err := s.drainInterrupt(ctx, observe); err != nil {
		return errors.Join(requestErr, err)
	}
	if refused && refusal.isInactiveInterrupt() && s.noteNaturalSettlement(requestErr) {
		return nil
	}
	return requestErr
}

// drainInterrupt observes terminal events within the existing explicit-stop deadline.
func (s *protocol) drainInterrupt(ctx context.Context, observe func(envelope) error) error {
	for s.active.id != "" {
		frame, err := s.receive(ctx, nil)
		if err != nil {
			return fmt.Errorf("drain Codex %s: %w", turnInterrupt, err)
		}
		if dispatchErr := s.dispatch(ctx, frame, observe); dispatchErr != nil {
			return dispatchErr
		}
	}
	return nil
}

// isInactiveInterrupt recognizes the release-defined refusal when there is no active target.
func (e rpcError) isInactiveInterrupt() bool {
	const invalidRequest = -32600
	const noActiveTurn = "no active turn to interrupt"
	return *e.Code == invalidRequest && e.Message == noActiveTurn
}

// noteNaturalSettlement keeps the covered refusal in history without turning a natural result into a stop error.
func (s *protocol) noteNaturalSettlement(refusal error) bool {
	for i := range s.drained {
		event := &s.drained[i]
		if event.Kind == session.TurnSettled && !event.Result.OrEmpty().Stopped {
			event.Cause = refusal
			return true
		}
	}
	return false
}
