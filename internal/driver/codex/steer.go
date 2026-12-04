package codex

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

// steerDelivery identifies the actual user item, not just the native turn accepting it.
type steerDelivery struct {
	clientID string
	prompt   string
}

// matches detects the live user item that Codex records before sampling with the new input.
func (d steerDelivery) matches(frame envelope, thread, turn string) bool {
	if d.clientID == "" || turn == "" || len(frame.ID) != 0 ||
		(frame.Method != itemStarted && frame.Method != itemCompleted) {
		return false
	}
	n, ok := decodeNotification(frame.Params)
	if !ok || n.ThreadID != thread || n.TurnID != turn {
		return false
	}
	const userMessage, textInput = "userMessage", "text"
	var user struct {
		Type     string      `json:"type"`
		ID       string      `json:"id"`
		ClientID string      `json:"clientId"`
		Content  []inputText `json:"content"`
	}
	return json.Unmarshal(n.Item, &user) == nil && user.Type == userMessage && user.ID != "" &&
		user.ClientID == d.clientID && len(user.Content) == 1 &&
		user.Content[0].Type == textInput && user.Content[0].Text == d.prompt
}

// finishSteer keeps the previous prompt current until the user-item boundary agrees with the ACK.
func (s *protocol) finishSteer(handleCtx, ctx context.Context, delivery steerDelivery, early earlyNotifications) error {
	// A native terminal snapshot cannot date any message relative to this steer.
	s.active.partitioned = true
	err := s.awaitDelivery(handleCtx, ctx, delivery, early.frames)
	if err == nil {
		return nil
	}
	if s.loss == nil && (errors.Is(err, context.Canceled) || errors.Is(err, session.ErrStaleHandle)) {
		// Stop canceled the candidate, not the verified native turn. Drain only its terminal evidence.
		s.active.terminalOnly = true
		return err
	}
	return s.reject(ctx, err, false, earlyNotifications{})
}

// awaitDelivery processes both pre-ACK frames and the live stream in the same order.
func (s *protocol) awaitDelivery(handleCtx, ctx context.Context, delivery steerDelivery, early []envelope) error {
	for i := range early {
		if delivery.matches(early[i], s.thread, s.active.id) {
			return s.transferPrompt(handleCtx, early[i+1:])
		}
		if err := s.observe(handleCtx, early[i]); err != nil {
			return err
		}
	}
	for s.active.id != "" {
		frame, err := s.receive(ctx, nil)
		if err != nil {
			return fmt.Errorf("await Codex steer delivery: %w", err)
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			// A terminal frame already read must survive cancellation of the delivery wait.
			s.active.terminalOnly = true
			return errors.Join(ctx.Err(), s.observe(handleCtx, frame))
		}
		if delivery.matches(frame, s.thread, s.active.id) {
			return s.transferPrompt(handleCtx, nil)
		}
		if dispatchErr := s.dispatch(ctx, frame, s.observer(handleCtx)); dispatchErr != nil {
			return dispatchErr
		}
	}
	return errors.New("native Codex turn ended without confirming steer delivery")
}

// transferPrompt gives the next local prompt only observations at or after the proven delivery boundary.
func (s *protocol) transferPrompt(ctx context.Context, following []envelope) error {
	if err := s.accept(ctx); err != nil {
		return err
	}
	s.active.segment++
	s.active.text = answerText{}
	return s.flush(ctx, following)
}

// rejectRPC keeps the prior observations and treats contradictory delivery evidence as uncertain.
func (s *protocol) rejectRPC(
	handleCtx, ctx context.Context, cause error, early earlyNotifications, delivery steerDelivery,
) error {
	native, refused := errors.AsType[rpcError](cause)
	if delivery.clientID == "" {
		return s.reject(ctx, cause, refused, early)
	}
	// The core routing call may already have queued input when the internal reply is lost.
	const internalError = -32603
	refused = refused && *native.Code != internalError
	prefix, crossed := s.priorFrames(early.frames, delivery)
	if refused && !crossed {
		return s.reject(ctx, cause, true, early)
	}
	if refused {
		cause = fmt.Errorf("contradictory Codex steer refusal after reporting the submitted user item: %w", cause)
	}
	// The whole-turn snapshot cannot establish which side of an unconfirmed steer produced its text.
	s.active.partitioned = true
	cause = errors.Join(cause, s.flush(handleCtx, prefix))
	return s.reject(ctx, cause, false, earlyNotifications{})
}

// priorFrames excludes the delivery boundary itself and all records after it.
func (s *protocol) priorFrames(frames []envelope, delivery steerDelivery) (prefix []envelope, crossed bool) {
	for i := range frames {
		if delivery.matches(frames[i], s.thread, s.active.id) {
			return frames[:i], true
		}
	}
	return frames, false
}
