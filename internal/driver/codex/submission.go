package codex

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

// earlyNotifications retains a bounded window until the reply identifies its owner.
type earlyNotifications struct {
	frames []envelope
	bytes  int
}

// collect holds only turn observations that might be attributed after acknowledgment.
func (p *earlyNotifications) collect(frame envelope) error {
	switch frame.Method {
	case itemStarted, itemCompleted, turnCompleted, turnDiagnostic:
	default:
		return nil
	}
	const maxEarlyCount = 4096
	p.bytes += len(frame.Params)
	if p.bytes > maxRPCFrame || len(p.frames) == maxEarlyCount {
		return errors.New("too much Codex turn output before input acknowledgment")
	}
	p.frames = append(p.frames, frame)
	return nil
}

// submit commits acceptance before attributing early and subsequent notifications to the new input.
func (s *protocol) submit(handleCtx, ctx context.Context, prompt string) error {
	if s.thread == "" {
		if err := s.acquire(ctx, s.handle.request.BackendID); err != nil {
			return err
		}
	}
	prior := s.active.id
	var delivery steerDelivery
	if prior != "" {
		id, err := uuid.NewRandom()
		if err != nil {
			return fmt.Errorf("allocate Codex steer client identity: %w", err)
		}
		delivery = steerDelivery{
			clientID: id.String(),
			prompt:   prompt,
		}
	}
	method, params := s.turnRequest(prompt, prior, delivery.clientID)
	if err := s.publishBarrier(ctx, session.InputSent); err != nil {
		return err
	}
	var early earlyNotifications
	raw, err := s.call(ctx, method, params, early.collect)
	if err != nil {
		return s.rejectRPC(handleCtx, ctx, err, early, delivery)
	}
	id, err := s.acceptedID(method, prior, raw)
	if err != nil {
		return s.rejectRPC(handleCtx, ctx, err, early, delivery)
	}
	if prior != "" {
		return s.finishSteer(handleCtx, ctx, delivery, early)
	}
	if commitErr := s.accept(handleCtx); commitErr != nil {
		s.uncertain = commitErr
		return commitErr
	}
	s.active = observedTurn{
		id:           id,
		text:         answerText{},
		segment:      0,
		partitioned:  false,
		terminalOnly: false,
		items:        nil,
	}
	s.seen[id] = struct{}{}
	return s.flush(handleCtx, early.frames)
}

// publishBarrier waits for the actor to persist a protocol boundary.
func (s *protocol) publishBarrier(ctx context.Context, kind session.DriverEventKind) error {
	return session.NewBarrierEvent(kind, s.handle.request.Epoch).Publish(ctx, s.handle.events)
}

// accept commits the prompt before any of its output can be emitted.
func (s *protocol) accept(ctx context.Context) error {
	return s.publishBarrier(ctx, session.TurnAccepted)
}

// inputText carries a plain text prompt with no annotated elements.
type inputText struct {
	Type     string           `json:"type"`
	Text     string           `json:"text"`
	Elements []jsontext.Value `json:"text_elements"`
}

// turnRequest steers only a known active turn and otherwise starts a new native turn.
func (s *protocol) turnRequest(prompt, prior, clientID string) (method string, params map[string]any) {
	const text = "text"
	params = map[string]any{
		nativeThreadKey: s.thread,
		"input":         []inputText{{Type: text, Text: prompt, Elements: []jsontext.Value{}}},
	}
	if prior != "" {
		params["expectedTurnId"], params["clientUserMessageId"] = prior, clientID
		return turnSteer, params
	}
	params["cwd"], params["approvalPolicy"] = s.handle.request.PhysicalCWD, denyApproval
	params["sandboxPolicy"] = s.plan.sandboxPolicy()
	if s.plan.Model != "" {
		params["model"] = s.plan.Model
	}
	if s.plan.Effort != "" {
		params["effort"] = s.plan.Effort
	}
	return turnStart, params
}

// sandboxPolicy translates an already validated role mode to the native turn schema.
func (s launchSnapshot) sandboxPolicy() map[string]any {
	const (
		networkAccess        = "networkAccess"
		readOnlyPolicy       = "readOnly"
		fullAccessPolicy     = "dangerFullAccess"
		workspaceWritePolicy = "workspaceWrite"
	)
	switch s.Mode {
	case readOnly:
		return map[string]any{nativeTypeKey: readOnlyPolicy, networkAccess: false}
	case fullAccess:
		return map[string]any{nativeTypeKey: fullAccessPolicy}
	default:
		return map[string]any{
			nativeTypeKey: workspaceWritePolicy, "writableRoots": []string{}, networkAccess: false,
			"excludeTmpdirEnvVar": false, "excludeSlashTmp": false,
		}
	}
}

// acceptedID rejects a mismatched steer and never aliases a new turn to an earlier one.
func (s *protocol) acceptedID(method, prior string, raw jsontext.Value) (string, error) {
	var reply struct {
		Turn   nativeIdentity `json:"turn"`
		TurnID string         `json:"turnId"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return "", fmt.Errorf("decode Codex %s acknowledgment %s: %w", method, raw, err)
	}
	if method == turnSteer {
		if reply.TurnID == prior {
			return prior, nil
		}
		return "", fmt.Errorf("invalid Codex %s turn %q, expected active turn %q", method, reply.TurnID, prior)
	}
	id := reply.Turn.ID
	_, used := s.seen[id]
	if strings.TrimSpace(id) == "" || used {
		return "", fmt.Errorf("invalid Codex %s result with empty or already observed turn identity: %s", method, raw)
	}
	return id, nil
}

// reject orders a definite refusal before prior progress and fences observation after uncertain delivery.
func (s *protocol) reject(ctx context.Context, cause error, refused bool, early earlyNotifications) error {
	if refused {
		cause = session.RefusalError{Cause: cause}
	} else {
		s.active, s.uncertain = observedTurn{}, cause
	}
	if s.loss != nil || ctx.Err() != nil {
		return cause
	}
	event := session.NewBarrierEvent(session.SubmissionRejected, s.handle.request.Epoch)
	event.Cause = cause
	if err := event.Publish(ctx, s.handle.events); err != nil {
		return errors.Join(cause, err)
	}
	if refused {
		return errors.Join(cause, s.flush(ctx, early.frames))
	}
	return cause
}

// flush applies buffered observations in wire order against the decided turn identity.
func (s *protocol) flush(ctx context.Context, frames []envelope) error {
	for i := range frames {
		if err := s.observe(ctx, frames[i]); err != nil {
			return err
		}
	}
	return nil
}
