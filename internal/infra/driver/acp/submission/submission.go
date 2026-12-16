// Package submission manages non-blocking ACP turn submission, steering, cancellation, and settlement.
package submission

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"

	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
	"github.com/n-r-w/subfleet/internal/usecase/session"
)

// Standard ACP prompt stopReason values and system instructions delimiters.
const (
	StopReasonEndTurn   = "end_turn"
	StopReasonCancelled = "cancelled" //nolint:misspell // ACP protocol wire value uses British spelling.
	StopReasonRefusal   = "refusal"
	contentTypeText     = "text"
	instructionsFormat  = "<system_instructions>\n%s\n</system_instructions>"
)

// TurnInput carries the raw turn completion signals passed to a profile classifier.
type TurnInput struct {
	StopReason      string
	RPCError        error
	AccumulatedText string
}

// TurnOutcome is the classified terminal result of an ACP turn.
type TurnOutcome struct {
	Response     string
	Failure      error
	Stopped      bool
	NonResumable bool
	Diagnostics  []string
}

// TurnClassifier maps ACP completion signals into a Subfleet TurnOutcome.
type TurnClassifier func(TurnInput) TurnOutcome

// StandardClassify implements baseline standard ACP turn classification.
func StandardClassify(in TurnInput) TurnOutcome {
	if in.RPCError != nil {
		return TurnOutcome{
			Response:     "",
			Failure:      in.RPCError,
			Stopped:      false,
			NonResumable: false,
			Diagnostics:  nil,
		}
	}
	switch in.StopReason {
	case StopReasonCancelled:
		return TurnOutcome{
			Response:     "",
			Failure:      nil,
			Stopped:      true,
			NonResumable: false,
			Diagnostics:  nil,
		}
	case StopReasonRefusal:
		msg := in.AccumulatedText
		if msg == "" {
			msg = "ACP peer refused turn"
		}
		return TurnOutcome{
			Response:     "",
			Failure:      errors.New(msg),
			Stopped:      false,
			NonResumable: false,
			Diagnostics:  nil,
		}
	default:
		return TurnOutcome{
			Response:     in.AccumulatedText,
			Failure:      nil,
			Stopped:      false,
			NonResumable: false,
			Diagnostics:  nil,
		}
	}
}

// promptParams is the wire payload for ACP session/prompt.
type promptParams struct {
	SessionID string        `json:"sessionId"`
	Prompt    []promptBlock `json:"prompt"`
}

// promptBlock represents one text block in an ACP session/prompt request.
type promptBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// promptResult decodes the ACP session/prompt JSON-RPC response object.
type promptResult struct {
	StopReason string `json:"stopReason"`
}

// State owns active turn, concurrent steering, and first-prompt instruction tracking.
type State struct {
	Epoch            uint64
	SupportsSteering bool
	Instructions     string
	NativePrompt     bool
	FirstPromptSent  bool
	Coalescer        *updates.Coalescer
	Classify         TurnClassifier
	BeforeTurn       func()
	NextID           func() int64
	Write            io.Writer
	Emit             func(context.Context, session.DriverEvent) error

	activeID       int64
	pendingSteerID int64
	supersededID   int64
}

// Active reports whether a turn is currently in flight on this session.
func (s *State) Active() bool {
	return s.activeID != 0
}

// Submit dispatches a prompt non-blockingly when idle or as a concurrent steer when active.
func (s *State) Submit(ctx context.Context, sessionID string, input session.Input, command bool) error {
	prompt, barrier := input.Message(command)
	if s.activeID != 0 {
		return s.submitSteer(ctx, sessionID, prompt, barrier)
	}
	if err := s.Emit(ctx, session.NewBarrierEvent(barrier, s.Epoch)); err != nil {
		return err
	}
	if s.BeforeTurn != nil {
		s.BeforeTurn()
	}
	blocks := s.buildPromptBlocks(prompt, command)
	id := s.NextID()
	if err := framing.WriteRequest(ctx, s.Write, id, framing.MethodSessionPrompt, promptParams{
		SessionID: sessionID,
		Prompt:    blocks,
	}); err != nil {
		_ = s.emitRejected(ctx, err)
		return err
	}
	s.activeID = id
	if !command {
		s.FirstPromptSent = true
	}
	s.Coalescer.Reset()
	return s.Emit(ctx, session.NewBarrierEvent(session.TurnAccepted, s.Epoch))
}

// submitSteer handles a Submit arriving while a turn is already in flight.
func (s *State) submitSteer(ctx context.Context, sessionID, prompt string, barrier session.DriverEventKind) error {
	if !s.SupportsSteering {
		refusal := session.RefusalError{
			Cause: errors.New("active ACP session does not support concurrent steering"),
		}
		_ = s.emitRejected(ctx, refusal)
		return refusal
	}
	if s.pendingSteerID != 0 {
		refusal := session.RefusalError{
			Cause: errors.New("concurrent steering prompt is already queued"),
		}
		_ = s.emitRejected(ctx, refusal)
		return refusal
	}
	if err := s.Emit(ctx, session.NewBarrierEvent(barrier, s.Epoch)); err != nil {
		return err
	}
	id := s.NextID()
	if err := framing.WriteRequest(ctx, s.Write, id, framing.MethodSessionPrompt, promptParams{
		SessionID: sessionID,
		Prompt: []promptBlock{{
			Type: contentTypeText,
			Text: prompt,
		}},
	}); err != nil {
		refusal := session.RefusalError{Cause: err}
		_ = s.emitRejected(ctx, refusal)
		return refusal
	}
	s.pendingSteerID = id
	return s.Emit(ctx, session.NewBarrierEvent(session.SteeringQueued, s.Epoch))
}

// HandleStepBoundary transitions a queued steer to active ownership after flushing prior output.
func (s *State) HandleStepBoundary(ctx context.Context) error {
	if s.pendingSteerID == 0 {
		return nil
	}
	if err := s.Emit(ctx, session.NewBarrierEvent(session.SteeringDelivered, s.Epoch)); err != nil {
		return err
	}
	s.supersededID = s.activeID
	s.activeID = s.pendingSteerID
	s.pendingSteerID = 0
	s.Coalescer.Reset()
	return nil
}

// HandleResponse matches an incoming JSON-RPC response against tracked prompt requests.
func (s *State) HandleResponse(ctx context.Context, frame framing.Envelope) (bool, error) {
	if s.supersededID != 0 && framing.IDMatches(frame.ID, s.supersededID) {
		s.supersededID = 0
		return true, nil
	}
	if s.pendingSteerID != 0 && framing.IDMatches(frame.ID, s.pendingSteerID) {
		s.pendingSteerID = 0
		if _, rpcErr := frame.Response(framing.MethodSessionPrompt); rpcErr != nil {
			diag := state.Progress{
				Kind:    state.Diagnostic,
				Text:    rpcErr.Error(),
				Tool:    "",
				ToolID:  "",
				Subject: "",
				Args:    nil,
				Failed:  false,
			}
			return true, s.Emit(ctx, session.NewOutputEvent(s.Epoch, diag))
		}
		return true, nil
	}
	if s.activeID == 0 || !framing.IDMatches(frame.ID, s.activeID) {
		return false, nil
	}
	return true, s.settleActive(ctx, frame)
}

// settleActive flushes remaining output, classifies the turn, and publishes TurnSettled.
func (s *State) settleActive(ctx context.Context, frame framing.Envelope) error {
	for _, progress := range s.Coalescer.Flush() {
		if err := s.Emit(ctx, session.NewOutputEvent(s.Epoch, progress)); err != nil {
			return err
		}
	}
	raw, rpcErr := frame.Response(framing.MethodSessionPrompt)
	stopReason := ""
	if rpcErr == nil {
		stopReason = decodeStopReason(raw)
	}
	classify := s.Classify
	if classify == nil {
		classify = StandardClassify
	}
	outcome := classify(TurnInput{
		StopReason:      stopReason,
		RPCError:        rpcErr,
		AccumulatedText: s.Coalescer.AccumulatedText(),
	})
	for _, msg := range outcome.Diagnostics {
		if msg == "" {
			continue
		}
		diag := state.Progress{
			Kind:    state.Diagnostic,
			Text:    msg,
			Tool:    "",
			ToolID:  "",
			Subject: "",
			Args:    nil,
			Failed:  false,
		}
		if err := s.Emit(ctx, session.NewOutputEvent(s.Epoch, diag)); err != nil {
			return err
		}
	}
	s.activeID = 0
	s.pendingSteerID = 0
	s.supersededID = 0
	return s.Emit(ctx, session.NewSettlementEvent(s.Epoch, session.Settlement{
		Response:     outcome.Response,
		Failure:      outcome.Failure,
		Stopped:      outcome.Stopped,
		NonResumable: outcome.NonResumable,
	}))
}

// buildPromptBlocks prepends standing instructions on the first prompt of a new session when not native.
func (s *State) buildPromptBlocks(prompt string, command bool) []promptBlock {
	if !command && !s.FirstPromptSent && !s.NativePrompt && s.Instructions != "" {
		return []promptBlock{
			{
				Type: contentTypeText,
				Text: fmt.Sprintf(instructionsFormat, s.Instructions),
			},
			{
				Type: contentTypeText,
				Text: prompt,
			},
		}
	}
	return []promptBlock{{
		Type: contentTypeText,
		Text: prompt,
	}}
}

// emitRejected publishes a SubmissionRejected durability barrier with its cause.
func (s *State) emitRejected(ctx context.Context, cause error) error {
	ev := session.NewBarrierEvent(session.SubmissionRejected, s.Epoch)
	ev.Cause = cause
	return s.Emit(ctx, ev)
}

// decodeStopReason extracts stopReason from a session/prompt response object.
func decodeStopReason(raw jsontext.Value) string {
	if len(raw) == 0 || raw.Kind() != jsontext.KindBeginObject {
		return ""
	}
	var res promptResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return ""
	}
	return res.StopReason
}
