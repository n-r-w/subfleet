package submission

import (
	"context"
	"errors"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// submitSteerDuringRetry replaces a pending retry backoff with a newly submitted steering prompt.
func (s *State) submitSteerDuringRetry(
	ctx context.Context, sessionID, prompt string, barrier executionuc.DriverEventKind, command bool,
) error {
	if !s.SupportsSteering {
		refusal := executionuc.RefusalError{
			Cause: errors.New("active ACP session does not support concurrent steering"),
		}
		_ = s.emitRejected(ctx, refusal)
		return refusal
	}
	if err := s.Emit(ctx, executionuc.NewBarrierEvent(barrier, s.Epoch)); err != nil {
		return err
	}
	if s.BeforeTurn != nil {
		s.BeforeTurn()
	}
	blocks := []promptBlock{{
		Type: contentTypeText,
		Text: prompt,
	}}
	id := s.NextID()
	if err := framing.WriteRequest(ctx, s.Write, id, framing.MethodSessionPrompt, promptParams{
		SessionID: sessionID,
		Prompt:    blocks,
	}); err != nil {
		refusal := executionuc.RefusalError{Cause: err}
		_ = s.emitRejected(ctx, refusal)
		return refusal
	}
	s.retryPending = false
	s.retryAttempt = 0
	s.hasProgress = false
	s.activeIsCommand = command
	s.activePromptBlocks = blocks
	s.activeID = id
	s.pendingSteerID = 0
	s.supersededID = 0
	s.pendingSteerIsCommand = false
	s.pendingSteerBlocks = nil
	s.Coalescer.Reset()
	if err := s.Emit(ctx, executionuc.NewBarrierEvent(executionuc.SteeringQueued, s.Epoch)); err != nil {
		return err
	}
	return s.Emit(ctx, executionuc.NewBarrierEvent(executionuc.SteeringDelivered, s.Epoch))
}

// DispatchRetry sends the next retry attempt for the active turn after its backoff delay expires.
func (s *State) DispatchRetry(ctx context.Context, sessionID, promptOverride string) error {
	if !s.retryPending {
		return nil
	}
	if s.BeforeTurn != nil {
		s.BeforeTurn()
	}
	s.Coalescer.PrepareRetry()
	blocks := s.activePromptBlocks
	if promptOverride != "" {
		blocks = []promptBlock{{
			Type: contentTypeText,
			Text: promptOverride,
		}}
	}
	id := s.NextID()
	if err := framing.WriteRequest(ctx, s.Write, id, framing.MethodSessionPrompt, promptParams{
		SessionID: sessionID,
		Prompt:    blocks,
	}); err != nil {
		s.retryPending = false
		return err
	}
	s.activeID = id
	s.retryPending = false
	return nil
}

// CancelPendingRetry settles a turn interrupted while waiting on a retry backoff timer.
func (s *State) CancelPendingRetry(ctx context.Context) error {
	if !s.retryPending {
		return nil
	}
	s.clearTurnState()
	return s.Emit(ctx, executionuc.NewSettlementEvent(s.Epoch, execution.Settlement{
		Response:     "",
		Failure:      nil,
		Stopped:      true,
		NonResumable: false,
	}))
}

// tryPlanRetry evaluates the optional retry planner for an eligible failed turn attempt.
func (s *State) tryPlanRetry(ctx context.Context, outcome TurnOutcome) (TurnRetryDecision, bool, error) {
	if s.PlanRetry == nil || s.pendingSteerID != 0 ||
		outcome.Failure == nil || outcome.Stopped || outcome.NonResumable {
		return TurnRetryDecision{}, false, nil
	}
	decision := s.PlanRetry(TurnRetryRequest{
		Outcome:     outcome,
		Attempt:     s.retryAttempt + 1,
		HasProgress: s.hasProgress,
		IsCommand:   s.activeIsCommand,
	})
	if !decision.Retry {
		return TurnRetryDecision{}, false, nil
	}
	if decision.Diagnostic != "" {
		if err := s.emitDiagnostic(ctx, decision.Diagnostic); err != nil {
			return TurnRetryDecision{}, false, err
		}
	}
	s.retryAttempt++
	s.activeID = 0
	s.retryPending = true
	return decision, true, nil
}

// clearTurnState resets all per-turn tracking fields once a turn settles or is canceled.
func (s *State) clearTurnState() {
	s.activeID = 0
	s.pendingSteerID = 0
	s.supersededID = 0
	s.retryPending = false
	s.retryAttempt = 0
	s.hasProgress = false
	s.activeIsCommand = false
	s.activePromptBlocks = nil
	s.pendingSteerIsCommand = false
	s.pendingSteerBlocks = nil
}

// emitDiagnostic publishes one user-facing diagnostic progress event.
func (s *State) emitDiagnostic(ctx context.Context, msg string) error {
	diag := execution.Progress{
		Kind:    execution.Diagnostic,
		Text:    msg,
		Tool:    "",
		ToolID:  "",
		Subject: "",
		Args:    nil,
		Failed:  false,
	}
	return s.Emit(ctx, executionuc.NewOutputEvent(s.Epoch, diag))
}
