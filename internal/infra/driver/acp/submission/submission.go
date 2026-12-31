// Package submission manages non-blocking ACP turn submission, steering, cancellation, and settlement.
package submission

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// Standard ACP prompt stopReason values.
const (
	StopReasonEndTurn   = "end_turn"
	StopReasonCancelled = "cancelled" //nolint:misspell // ACP protocol wire value uses British spelling.
	StopReasonRefusal   = "refusal"
)

// TurnInput carries the raw turn completion signals passed to a profile classifier.
type TurnInput struct {
	// StopReason is the stopReason field returned by session/prompt.
	StopReason string
	// RPCError is the correlated JSON-RPC or completeness error, if any.
	RPCError error
	// AccumulatedText is the newline-joined completed assistant text collected during the turn.
	AccumulatedText string
	// OpenText holds unfinished raw assistant text still buffered in an open prose block, if any.
	OpenText string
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

// promptResult decodes the ACP session/prompt JSON-RPC response object.
type promptResult struct {
	// StopReason reports why the peer ended the prompt turn.
	StopReason string `json:"stopReason"`
}

// DecodeStopReason extracts stopReason from an ACP session/prompt response object.
func DecodeStopReason(raw jsontext.Value) string {
	if len(raw) == 0 || raw.Kind() != jsontext.KindBeginObject {
		return ""
	}
	var res promptResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return ""
	}
	return res.StopReason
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
	// CloseOpenBlock optionally closes any open streamed managed prose block before steer handover.
	CloseOpenBlock func(context.Context) error
	// OnPromptResult optionally observes correlated session/prompt results before turn settlement.
	// finalizePending is true only when the response owns the active prompt's live pending reading.
	OnPromptResult func(ctx context.Context, raw jsontext.Value, finalizePending bool)
	// NextID allocates monotonically increasing JSON-RPC request IDs.
	NextID func() int64
	// Write sends framed JSON-RPC requests to the subprocess stdin pipe.
	Write io.Writer
	// Emit publishes DriverEvents synchronously to the actor or interrupt drain slice.
	Emit func(context.Context, executionuc.DriverEvent) error

	// originalReqID identifies the live managed original prompt, or zero once the target has ended.
	originalReqID int64
	// originalResponse retains the managed original response while its correction is still draining.
	originalResponse mo.Option[framing.Envelope]
	// originalFailure retains a definitive failure or session loss classified on originalResponse across drain.
	originalFailure mo.Option[TurnOutcome]
	// steerReqID identifies the unresolved managed correction RPC.
	steerReqID int64
	// steerOperation identifies the authorized correction associated with steerReqID.
	steerOperation string
	// activeID is the JSON-RPC ID of the active delegated prompt.
	activeID int64
	// activeAttemptID correlates emitted output and barriers with the active input attempt.
	activeAttemptID int64
	// pendingSteerID is the JSON-RPC ID of a queued concurrent steering prompt.
	pendingSteerID int64
	// pendingSteerAttemptID is the attempt ID owning the queued steering prompt.
	pendingSteerAttemptID int64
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
	activePromptBlocks []PromptBlock
	// pendingSteerIsCommand records whether the queued steering prompt is a native command.
	pendingSteerIsCommand bool
	// pendingSteerBlocks retains the queued steering prompt blocks until promotion.
	pendingSteerBlocks []PromptBlock
	// pendingSteerCompleted reports that a delegated steer returned end_turn before Turn 1 responded.
	pendingSteerCompleted bool
	// steerAnswerOffset marks the coalescer answer index predating the queued steer or Turn 1 drain end.
	steerAnswerOffset int
	// steerNonResumable preserves a classified session-loss failure from an early delegated steer RPC error.
	steerNonResumable error
	// canceling marks an active Stop drain so responses wait for both RPCs without promoting steers.
	canceling bool
	// priorEnded records that Turn 1 responded during cancel drain while a delegated steer is still in flight.
	priorEnded bool
	// priorOutcome retains Turn 1's classified outcome until the draining steer RPC responds.
	priorOutcome TurnOutcome
}

// AttemptID correlates output and terminal evidence with the active input.
func (s *State) AttemptID() int64 { return s.activeAttemptID }

// Active reports whether a turn is currently open (either in flight or awaiting a scheduled retry).
func (s *State) Active() bool {
	return s.InFlight() || s.retryPending
}

// InFlight reports whether a session/prompt JSON-RPC request is currently awaiting a response.
func (s *State) InFlight() bool {
	if s.Managed {
		return s.originalReqID != 0 || s.steerReqID != 0
	}
	return s.activeID != 0 || s.pendingSteerID != 0 || s.supersededID != 0
}

// RetryPending reports whether the active turn is waiting on a scheduled retry timer.
func (s *State) RetryPending() bool {
	return s.retryPending
}

// BeginCancel marks an active cancellation drain so responses are collected without promoting steers.
func (s *State) BeginCancel() {
	s.canceling = true
}

// AuthorizePermission checks the accepted instruction before granting a live peer request.
func (s *State) AuthorizePermission(ctx context.Context) error {
	if s.activeID == 0 || s.activeAttemptID == 0 {
		return executionuc.ErrStaleHandle
	}
	return s.Emit(ctx, executionuc.NewBarrierEvent(executionuc.TurnEffect, s.Epoch).ForAttempt(s.activeAttemptID))
}

// NoteOutputs records concrete turn progress for current-turn outputs, ignoring prior-turn tool results.
func (s *State) NoteOutputs(outputs []execution.Progress, priorTurns []int64) {
	for i := range outputs {
		if i < len(priorTurns) && priorTurns[i] > 0 {
			continue
		}
		kind := outputs[i].Kind
		if kind == execution.Text || kind == execution.ToolCall || kind == execution.ToolResult ||
			s.Managed && kind == execution.Thinking {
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
	if err := framing.WriteRequest(ctx, s.Write, id, framing.MethodSessionPrompt, PromptParams{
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
	if s.hasPendingSteer() {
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
	blocks := []PromptBlock{textBlock(prompt)}
	id := s.NextID()
	if err := framing.WriteRequest(ctx, s.Write, id, framing.MethodSessionPrompt, PromptParams{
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
	if s.activeID != 0 {
		// Flush already-buffered Turn 1 text before snapshotting steerAnswerOffset so pre-steer text
		// stays attributed to Turn 1 even if Turn 2 settles before Turn 1.
		if err := s.flushOutputs(observeCtx); err != nil {
			return err
		}
		s.steerAnswerOffset = s.Coalescer.AnswerCount()
	} else {
		s.steerAnswerOffset = 0
	}
	queued := executionuc.NewBarrierEvent(executionuc.SteeringQueued, s.Epoch).ForAttempt(input.AttemptID)
	if s.activeID != 0 {
		return s.Emit(ctx, queued)
	}
	// Backoff has no prior RPC left to signal a step boundary. Stop can cancel submission
	// after either commit, so observe both decisions on the handle lifetime before draining.
	if err := s.Emit(observeCtx, queued); err != nil {
		return err
	}
	return s.promotePendingSteer(observeCtx)
}

// observePromptResult notifies OnPromptResult with the decoded JSON-RPC result or nil on RPC error.
func (s *State) observePromptResult(ctx context.Context, frame framing.Envelope, finalizePending bool) {
	if s.OnPromptResult == nil {
		return
	}
	if raw, rpcErr := frame.Response(framing.MethodSessionPrompt); rpcErr == nil {
		s.OnPromptResult(ctx, raw, finalizePending)
		return
	}
	s.OnPromptResult(ctx, nil, finalizePending)
}

// HandleResponse matches an incoming JSON-RPC response against tracked prompt requests.
func (s *State) HandleResponse(ctx context.Context, frame framing.Envelope) (bool, TurnRetryDecision, error) {
	if s.Managed {
		handled, err := s.handleManagedResponse(ctx, frame)
		return handled, TurnRetryDecision{}, err
	}
	if s.supersededID != 0 && framing.IDMatches(frame.ID, s.supersededID) {
		// Late superseded responses only commit explicit usage without consuming a newer active turn's pending reading.
		s.observePromptResult(ctx, frame, false)
		s.supersededID = 0
		return true, TurnRetryDecision{}, nil
	}
	if s.pendingSteerID != 0 && framing.IDMatches(frame.ID, s.pendingSteerID) {
		// Only a cancel-drained steer after the original ended owns the live pending reading.
		s.observePromptResult(ctx, frame, s.priorEnded)
		return true, TurnRetryDecision{}, s.handlePendingSteerResponse(ctx, frame)
	}
	if s.activeID == 0 || !framing.IDMatches(frame.ID, s.activeID) {
		return false, TurnRetryDecision{}, nil
	}
	s.observePromptResult(ctx, frame, true)
	if s.hasPendingSteer() {
		if handled, err := s.handleDelegatedActiveWithSteer(ctx, frame); handled || err != nil {
			return true, TurnRetryDecision{}, err
		}
	}
	retry, err := s.settleActive(ctx, frame)
	return true, retry, err
}

// settleActive flushes remaining output, classifies the turn, and either schedules a retry or publishes TurnSettled.
func (s *State) settleActive(ctx context.Context, frame framing.Envelope) (TurnRetryDecision, error) {
	if err := s.flushOutputs(ctx); err != nil {
		return TurnRetryDecision{}, err
	}
	raw, rpcErr := frame.Response(framing.MethodSessionPrompt)
	stopReason := ""
	if rpcErr == nil {
		stopReason = DecodeStopReason(raw)
		if s.Managed {
			rpcErr = incompleteTurn(stopReason)
		}
	}
	outcome := s.classifyTurn(TurnInput{
		StopReason:      stopReason,
		RPCError:        rpcErr,
		AccumulatedText: s.Coalescer.AccumulatedText(),
		OpenText:        "",
	})
	if s.Managed {
		if saved, ok := s.originalFailure.Get(); ok {
			outcome = mergeManagedOriginalFailure(saved, outcome)
		}
	}
	if !s.Managed && s.steerNonResumable != nil {
		// Preserve session-wide poison established by an earlier delegated steer RPC error,
		// overriding Stopped so domain settlement marks the session non-resumable.
		applySessionLoss(&outcome, s.steerNonResumable)
	}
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

// buildPromptBlocks appends standing instructions on the first non-command prompt when not native.
func (s *State) buildPromptBlocks(prompt string, command bool) []PromptBlock {
	instructions := ""
	if !command && !s.FirstPromptSent && !s.NativePrompt {
		instructions = s.Instructions
	}
	return composePromptBlocks([]executionuc.Prompt{{
		Text:   prompt,
		Images: nil,
	}}, instructions)
}

// emitRejected publishes a SubmissionRejected durability barrier with its cause.
func (s *State) emitRejected(ctx context.Context, attemptID int64, cause error) error {
	ev := executionuc.NewBarrierEvent(executionuc.SubmissionRejected, s.Epoch).ForAttempt(attemptID)
	ev.Cause = cause
	return s.Emit(ctx, ev)
}
