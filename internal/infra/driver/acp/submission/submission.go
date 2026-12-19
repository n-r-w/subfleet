// Package submission manages non-blocking ACP turn submission, steering, cancellation, and settlement.
package submission

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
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
	// StopReason is the stopReason field returned by session/prompt.
	StopReason string
	// RPCError is the correlated JSON-RPC or completeness error, if any.
	RPCError error
	// AccumulatedText is the newline-joined assistant text collected during the turn.
	AccumulatedText string
}

// TurnOutcome is the classified terminal result of an ACP turn.
type TurnOutcome struct {
	// Response is the final assistant text for a successful turn.
	Response string
	// Failure holds the terminal error when the turn failed.
	Failure error
	// Stopped reports whether the turn ended due to cancellation.
	Stopped bool
	// NonResumable marks failures that prevent resuming the backend session.
	NonResumable bool
	// Diagnostics carries user-facing diagnostic messages emitted before settlement.
	Diagnostics []string
}

// TurnClassifier maps ACP completion signals into a Subfleet TurnOutcome.
type TurnClassifier func(TurnInput) TurnOutcome

// TurnRetryRequest describes a failed turn attempt eligible for profile-owned retry planning.
type TurnRetryRequest struct {
	// Outcome is the classified failure from the completed attempt.
	Outcome TurnOutcome
	// Attempt is the 1-based retry attempt number being considered.
	Attempt int
	// HasProgress reports whether concrete output or tool activity occurred in this attempt.
	HasProgress bool
	// IsCommand reports whether the failed prompt was a native slash command.
	IsCommand bool
}

// TurnRetryDecision instructs the ACP driver whether to retry the active turn after a delay.
type TurnRetryDecision struct {
	// Retry reports whether another attempt should be scheduled.
	Retry bool
	// Delay is the backoff duration before dispatching the retry prompt.
	Delay time.Duration
	// Prompt overrides the original prompt blocks when non-empty.
	Prompt string
	// Diagnostic is an optional user-facing message emitted when scheduling the retry.
	Diagnostic string
}

// TurnRetryPlanner decides whether a failed turn attempt should be retried in place.
type TurnRetryPlanner func(TurnRetryRequest) TurnRetryDecision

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
	// SessionID targets the active ACP session.
	SessionID string `json:"sessionId"`
	// Prompt holds the ordered text and image content blocks.
	Prompt []promptBlock `json:"prompt"`
}

// promptBlock represents an ACP text or base64 image content block.
type promptBlock struct {
	// Type is the ACP content block discriminator ("text" or "image").
	Type string `json:"type"`
	// Text carries text content when Type is "text".
	Text string `json:"text,omitempty"`
	// Data carries raw image bytes encoded by JSON as base64 when Type is "image".
	Data []byte `json:"data,omitempty"`
	// MIME carries the image media type when Type is "image".
	MIME string `json:"mimeType,omitempty"`
}

// textBlock constructs an ACP text content block.
func textBlock(text string) promptBlock {
	return promptBlock{
		Type: contentTypeText,
		Text: text,
		Data: nil,
		MIME: "",
	}
}

// promptResult decodes the ACP session/prompt JSON-RPC response object.
type promptResult struct {
	// StopReason reports why the peer ended the prompt turn.
	StopReason string `json:"stopReason"`
}

// State owns active turn, concurrent steering, in-turn retries, and first-prompt instruction tracking.
type State struct {
	// Managed selects managed-session submission, evidence, and steering rules.
	Managed bool
	// Epoch identifies the handle ownership epoch attached to emitted DriverEvents.
	Epoch uint64
	// SupportsSteering reports whether the peer accepts concurrent steering prompts.
	SupportsSteering bool
	// Instructions holds standing role or orchestrator instructions for fallback injection.
	Instructions string
	// NativePrompt reports whether instructions were already delivered natively by the peer.
	NativePrompt bool
	// FirstPromptSent tracks whether a non-command prompt has been submitted in this session.
	FirstPromptSent bool
	// Coalescer buffers streaming chunks and tool state for the active turn.
	Coalescer *updates.Coalescer
	// Classify maps raw prompt completion signals into a TurnOutcome.
	Classify TurnClassifier
	// PlanRetry optionally schedules in-turn retries after eligible failures.
	PlanRetry TurnRetryPlanner
	// BeforeTurn runs profile-owned per-turn setup immediately before prompt dispatch.
	BeforeTurn func()
	// NextID allocates monotonically increasing JSON-RPC request IDs.
	NextID func() int64
	// Write sends framed JSON-RPC requests to the subprocess stdin pipe.
	Write io.Writer
	// Emit publishes DriverEvents synchronously to the actor or interrupt drain slice.
	Emit func(context.Context, executionuc.DriverEvent) error

	// activeID is the JSON-RPC ID of the currently active session/prompt request.
	activeID int64
	// activeAttemptID correlates emitted output and barriers with the active input attempt.
	activeAttemptID int64
	// pendingSteerID is the JSON-RPC ID of a queued concurrent steering prompt.
	pendingSteerID int64
	// pendingSteerAttemptID is the attempt ID owning the queued steering prompt.
	pendingSteerAttemptID int64
	// pendingSteerItemID is the managed action ItemID for the queued steering prompt.
	pendingSteerItemID string
	// supersededID is the prior prompt RPC ID still draining after a steering boundary.
	supersededID int64
	// retryPending reports whether the turn is paused waiting for a retry timer.
	retryPending bool
	// retryAttempt counts how many retries have already been scheduled for this turn.
	retryAttempt int
	// hasProgress reports whether concrete progress was observed during the current attempt.
	hasProgress bool
	// activeIsCommand records whether the active prompt is a native command.
	activeIsCommand bool
	// activePromptBlocks retains the prompt blocks for potential retry replay.
	activePromptBlocks []promptBlock
	// pendingSteerIsCommand records whether the queued steering prompt is a native command.
	pendingSteerIsCommand bool
	// pendingSteerBlocks retains the queued steering prompt blocks until promotion.
	pendingSteerBlocks []promptBlock
}

// AttemptID correlates output and terminal evidence with the active input.
func (s *State) AttemptID() int64 { return s.activeAttemptID }

// Active reports whether a turn is currently open (either in flight or awaiting a scheduled retry).
func (s *State) Active() bool {
	return s.InFlight() || s.retryPending
}

// InFlight reports whether a session/prompt JSON-RPC request is currently awaiting a response.
func (s *State) InFlight() bool {
	return s.activeID != 0 || s.pendingSteerID != 0
}

// RetryPending reports whether the active turn is waiting on a scheduled retry timer.
func (s *State) RetryPending() bool {
	return s.retryPending
}

// AuthorizePermission checks the accepted instruction before granting a live peer request.
func (s *State) AuthorizePermission(ctx context.Context) error {
	if s.activeID == 0 || s.activeAttemptID == 0 {
		return executionuc.ErrStaleHandle
	}
	return s.Emit(ctx, executionuc.NewBarrierEvent(executionuc.TurnEffect, s.Epoch).ForAttempt(s.activeAttemptID))
}

// NoteOutputs records concrete turn progress when emitted outputs include text or tool activity.
func (s *State) NoteOutputs(outputs []execution.Progress) {
	for _, out := range outputs {
		if out.Kind == execution.Text || out.Kind == execution.ToolCall || out.Kind == execution.ToolResult ||
			s.Managed && out.Kind == execution.Thinking {
			s.hasProgress = true
			return
		}
	}
}

// Submit dispatches a prompt non-blockingly when idle or as a concurrent steer when active.
func (s *State) Submit(
	observeCtx, ctx context.Context, sessionID string, input executionuc.Input, command bool,
) error {
	if s.Managed {
		return s.submitManaged(ctx, sessionID, input)
	}
	if s.Active() {
		return s.submitSteer(observeCtx, ctx, sessionID, input, command)
	}
	prompt, barrier := input.Message(command)
	if err := s.Emit(ctx, executionuc.NewBarrierEvent(barrier, s.Epoch).ForAttempt(input.AttemptID)); err != nil {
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
		_ = s.emitRejected(ctx, input.AttemptID, err)
		return err
	}
	s.activeID = id
	s.retryPending = false
	s.retryAttempt = 0
	s.hasProgress = false
	s.activeIsCommand = command
	s.activePromptBlocks = blocks
	if !command {
		s.FirstPromptSent = true
	}
	s.Coalescer.Reset()
	accepted := executionuc.NewBarrierEvent(executionuc.TurnAccepted, s.Epoch).ForAttempt(input.AttemptID)
	if err := s.Emit(ctx, accepted); err != nil {
		return err
	}
	s.activeAttemptID = input.AttemptID
	return nil
}

// submitSteer handles a Submit arriving during an in-flight turn or retry backoff.
func (s *State) submitSteer(
	observeCtx, ctx context.Context, sessionID string, input executionuc.Input, command bool,
) error {
	prompt, barrier := input.Message(command)
	if !s.SupportsSteering {
		refusal := executionuc.RefusalError{
			Cause: errors.New("active ACP session does not support concurrent steering"),
		}
		_ = s.emitRejected(ctx, input.AttemptID, refusal)
		return refusal
	}
	if s.pendingSteerID != 0 {
		refusal := executionuc.RefusalError{
			Cause: errors.New("concurrent steering prompt is already queued"),
		}
		_ = s.emitRejected(ctx, input.AttemptID, refusal)
		return refusal
	}
	if err := s.Emit(ctx, executionuc.NewBarrierEvent(barrier, s.Epoch).ForAttempt(input.AttemptID)); err != nil {
		return err
	}
	if s.retryPending && s.BeforeTurn != nil {
		s.BeforeTurn()
	}
	blocks := []promptBlock{textBlock(prompt)}
	id := s.NextID()
	if err := framing.WriteRequest(ctx, s.Write, id, framing.MethodSessionPrompt, promptParams{
		SessionID: sessionID,
		Prompt:    blocks,
	}); err != nil {
		refusal := executionuc.RefusalError{Cause: err}
		_ = s.emitRejected(ctx, input.AttemptID, refusal)
		return refusal
	}
	// The new RPC needs draining even if Stop overtakes its queue or delivery ACK.
	s.retryPending = false
	s.pendingSteerID = id
	s.pendingSteerAttemptID = input.AttemptID
	s.pendingSteerIsCommand = command
	s.pendingSteerBlocks = blocks
	queued := executionuc.NewBarrierEvent(executionuc.SteeringQueued, s.Epoch).ForAttempt(input.AttemptID)
	if s.activeID != 0 {
		return s.Emit(ctx, queued)
	}
	// Backoff has no prior RPC left to signal a step boundary. Stop can cancel submission
	// after either commit, so observe both decisions on the handle lifetime before draining.
	if err := s.Emit(observeCtx, queued); err != nil {
		return err
	}
	return s.HandleStepBoundary(observeCtx)
}

// HandleStepBoundary transitions a queued steer to active ownership after flushing prior output.
func (s *State) HandleStepBoundary(ctx context.Context) error {
	if s.pendingSteerID == 0 {
		return nil
	}
	delivered := executionuc.NewBarrierEvent(executionuc.SteeringDelivered, s.Epoch).ForAttempt(s.pendingSteerAttemptID)
	delivered.ItemID = s.pendingSteerItemID
	if err := s.Emit(ctx, delivered); err != nil {
		return err
	}
	if s.activeID != 0 && s.BeforeTurn != nil {
		s.BeforeTurn()
	}
	s.supersededID = s.activeID
	s.activeID = s.pendingSteerID
	s.activeAttemptID = s.pendingSteerAttemptID
	s.pendingSteerID = 0
	s.pendingSteerAttemptID = 0
	s.pendingSteerItemID = ""
	s.retryAttempt = 0
	s.hasProgress = false
	s.activeIsCommand = s.pendingSteerIsCommand
	s.activePromptBlocks = s.pendingSteerBlocks
	s.pendingSteerIsCommand = false
	s.pendingSteerBlocks = nil
	s.Coalescer.Reset()
	return nil
}

// HandleResponse matches an incoming JSON-RPC response against tracked prompt requests.
func (s *State) HandleResponse(ctx context.Context, frame framing.Envelope) (bool, TurnRetryDecision, error) {
	if s.supersededID != 0 && framing.IDMatches(frame.ID, s.supersededID) {
		s.supersededID = 0
		return true, TurnRetryDecision{}, nil
	}
	if s.pendingSteerID != 0 && framing.IDMatches(frame.ID, s.pendingSteerID) {
		s.pendingSteerID = 0
		s.pendingSteerAttemptID = 0
		s.pendingSteerItemID = ""
		s.pendingSteerIsCommand = false
		s.pendingSteerBlocks = nil
		if _, rpcErr := frame.Response(framing.MethodSessionPrompt); rpcErr != nil {
			return true, TurnRetryDecision{}, s.emitDiagnostic(ctx, rpcErr.Error())
		}
		return true, TurnRetryDecision{}, nil
	}
	if s.activeID == 0 || !framing.IDMatches(frame.ID, s.activeID) {
		return false, TurnRetryDecision{}, nil
	}
	if s.Managed && s.pendingSteerID != 0 {
		if promoted, err := s.promotePendingSteerOnEndTurn(ctx, frame); promoted || err != nil {
			return true, TurnRetryDecision{}, err
		}
	}
	retry, err := s.settleActive(ctx, frame)
	return true, retry, err
}

// promotePendingSteerOnEndTurn flushes prior output and promotes a queued managed steer when turn 1 ends cleanly.
func (s *State) promotePendingSteerOnEndTurn(ctx context.Context, frame framing.Envelope) (bool, error) {
	if raw, rpcErr := frame.Response(framing.MethodSessionPrompt); rpcErr == nil &&
		decodeStopReason(raw) == StopReasonEndTurn {
		flushed := s.Coalescer.Flush()
		s.NoteOutputs(flushed)
		for _, progress := range flushed {
			if err := s.Emit(ctx, executionuc.NewOutputEvent(s.Epoch, progress)); err != nil {
				return true, err
			}
		}
		if err := s.HandleStepBoundary(ctx); err != nil {
			return true, err
		}
		s.supersededID = 0
		return true, nil
	}
	return false, nil
}

// settleActive flushes remaining output, classifies the turn, and either schedules a retry or publishes TurnSettled.
func (s *State) settleActive(ctx context.Context, frame framing.Envelope) (TurnRetryDecision, error) {
	flushed := s.Coalescer.Flush()
	s.NoteOutputs(flushed)
	for _, progress := range flushed {
		if err := s.Emit(ctx, executionuc.NewOutputEvent(s.Epoch, progress)); err != nil {
			return TurnRetryDecision{}, err
		}
	}
	raw, rpcErr := frame.Response(framing.MethodSessionPrompt)
	stopReason := ""
	if rpcErr == nil {
		stopReason = decodeStopReason(raw)
		if s.Managed {
			rpcErr = incompleteTurn(stopReason)
		}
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
	if decision, scheduled, err := s.tryPlanRetry(ctx, outcome); scheduled || err != nil {
		return decision, err
	}
	return TurnRetryDecision{}, s.publishOutcome(ctx, outcome, stopReason, rpcErr)
}

// publishOutcome emits outcome diagnostics, clears turn state, and publishes rejection or settlement.
func (s *State) publishOutcome(ctx context.Context, outcome TurnOutcome, stopReason string, rpcErr error) error {
	for _, msg := range outcome.Diagnostics {
		if msg == "" {
			continue
		}
		if err := s.emitDiagnostic(ctx, msg); err != nil {
			return err
		}
	}
	defer s.clearTurnState()
	if s.Managed && !s.hasProgress && !outcome.NonResumable && refused(stopReason, rpcErr) {
		return s.emitRejected(ctx, s.activeAttemptID, outcome.Failure)
	}
	return s.Emit(ctx, executionuc.NewSettlementEvent(s.Epoch, execution.Settlement{
		Response:     outcome.Response,
		Failure:      outcome.Failure,
		Stopped:      outcome.Stopped,
		NonResumable: outcome.NonResumable,
	}))
}

// buildPromptBlocks prepends standing instructions on the first prompt of a new session when not native.
func (s *State) buildPromptBlocks(prompt string, command bool) []promptBlock {
	if !command && !s.FirstPromptSent && !s.NativePrompt && s.Instructions != "" {
		return []promptBlock{textBlock(fmt.Sprintf(instructionsFormat, s.Instructions)), textBlock(prompt)}
	}
	return []promptBlock{textBlock(prompt)}
}

// emitRejected publishes a SubmissionRejected durability barrier with its cause.
func (s *State) emitRejected(ctx context.Context, attemptID int64, cause error) error {
	ev := executionuc.NewBarrierEvent(executionuc.SubmissionRejected, s.Epoch).ForAttempt(attemptID)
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
