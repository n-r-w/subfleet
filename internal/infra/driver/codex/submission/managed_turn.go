package submission

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/launch"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// groupParts preserves per-message image order within one user item.
func groupParts(input executionuc.Input) []inputPart {
	parts := make([]inputPart, 0, 1+len(input.Trailing)+len(input.Images))
	for _, m := range input.Prompts() {
		parts = append(parts, inputParts(m.Text, m.Images)...)
	}
	return parts
}

// SubmitManaged never infers steering from a busy thread. The RPC reply gives
// the turn ID; the user item proves which client message actually entered it.
func (s *State) SubmitManaged(handleCtx, ctx context.Context, input executionuc.Input) error {
	if *s.Thread == "" || s.Callbacks.ActiveTurnID() != "" {
		return errors.New("managed Codex thread is not idle")
	}
	if err := s.Transport.RecheckToolApprovals(ctx); err != nil {
		return err
	}
	client, err := uuid.NewRandom()
	if err != nil {
		return fmt.Errorf("allocate Codex message identity: %w", err)
	}
	delivery := userDelivery{
		AttemptID: input.AttemptID,
		ClientID:  client.String(),
		Content:   groupParts(input),
	}
	method, params := s.turnRequest(delivery, "")
	const application = "application"
	params["clientUserMessageId"] = delivery.ClientID
	params["additionalContext"] = map[string]any{
		launch.ServerName: map[string]string{"kind": application, "value": input.Context},
	}
	if checkErr := s.Transport.CheckRequest(method, params); checkErr != nil {
		return checkErr
	}
	// A fresh thread may have no rollout yet. Save its identity before a tool
	// can run, but let execution evidence authorize continuation.
	sent := executionuc.NewBarrierEvent(executionuc.GuidedInputSent, s.Request.Epoch).ForAttempt(input.AttemptID)
	sent.BackendID = mo.Some(*s.Thread)
	if barrierErr := sent.Publish(ctx, s.Events); barrierErr != nil {
		return barrierErr
	}
	return s.startManaged(handleCtx, ctx, method, params, delivery)
}

// startManaged issues turn/start and waits until the submitted user item appears in that turn.
func (s *State) startManaged(
	handleCtx, ctx context.Context,
	method string,
	params map[string]any,
	delivery userDelivery,
) error {
	var pending earlyNotifications
	var turn string
	observe := func(frame framing.Envelope) error {
		if frame.Method == framing.ItemStarted || frame.Method == framing.ItemCompleted {
			n, ok := framing.DecodeNotification(frame.Params)
			if ok && delivery.matches(frame, *s.Thread, n.TurnID) {
				turn = n.TurnID
				// Do not buffer duplicate, potentially large image echoes as assistant output.
				return nil
			}
		}
		return pending.collectManaged(frame)
	}
	raw, err := s.Transport.Call(ctx, method, params, observe)
	if err != nil {
		if turn != "" {
			return errors.Join(err, s.acceptManaged(handleCtx, delivery, turn, pending))
		}
		if correlatedRefusal(err) {
			return executionuc.RefusalError{Cause: err}
		}
		return err
	}
	id, err := acceptedID(s.Seen, method, "", raw)
	if err != nil {
		return err
	}
	for turn == "" {
		if pending.ended(*s.Thread, id) {
			return fmt.Errorf("managed Codex turn %q ended without the submitted client message", id)
		}
		frame, e := s.Transport.Receive(ctx, nil)
		if e != nil {
			return fmt.Errorf("await Codex user message: %w", e)
		}
		if dispatchErr := s.Transport.Dispatch(ctx, frame, observe); dispatchErr != nil {
			return dispatchErr
		}
	}
	if turn != id {
		return fmt.Errorf("managed Codex delivered input to turn %q instead of %q", turn, id)
	}
	return s.acceptManaged(handleCtx, delivery, id, pending)
}

// ended reports whether pending already observed turn/completed for thread and turn id.
func (p *earlyNotifications) ended(thread, id string) bool {
	for i := range p.frames {
		frame := &p.frames[i]
		if frame.Method == framing.TurnCompleted {
			if n, ok := framing.DecodeNotification(frame.Params); ok && n.ThreadID == thread && n.Turn.ID == id {
				return true
			}
		}
	}
	return false
}

// acceptManaged commits TurnAccepted, records the active managed turn, and flushes pending frames.
func (s *State) acceptManaged(ctx context.Context, d userDelivery, id string, pending earlyNotifications) error {
	if _, seen := s.Seen[id]; seen {
		return fmt.Errorf("managed Codex reused turn %q", id)
	}
	if err := s.publishBarrier(ctx, d.AttemptID, executionuc.TurnAccepted); err != nil {
		return err
	}
	s.Callbacks.StartManagedTurn(id, d.AttemptID)
	s.Seen[id] = struct{}{}
	return s.flush(ctx, pending.frames)
}
