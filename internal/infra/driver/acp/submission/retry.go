package submission

import (
	"context"
	"errors"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// DispatchRetry sends the next retry attempt for the active turn after its backoff delay expires.
func (s *State) DispatchRetry(ctx context.Context, sessionID, promptOverride string) error {
	if !s.retryPending {
		return nil
	}
	retry := executionuc.NewBarrierEvent(executionuc.RetryInput, s.Epoch).ForAttempt(s.activeAttemptID)
	if err := s.Emit(ctx, retry); err != nil {
		return err
	}
	if s.BeforeTurn != nil {
		s.BeforeTurn()
	}
	s.Coalescer.PrepareRetry()
	blocks := s.activePromptBlocks
	if promptOverride != "" {
		blocks = []PromptBlock{textBlock(promptOverride)}
	}
	id := s.NextID()
	if err := framing.WriteRequest(ctx, s.Write, id, framing.MethodSessionPrompt, PromptParams{
		SessionID: sessionID,
		Prompt:    blocks,
	}); err != nil {
		if !errors.Is(err, context.Canceled) {
			s.retryPending = false
		}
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
	if s.PlanRetry == nil || s.activeAttemptID == 0 || s.hasPendingSteer() ||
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
	if s.Managed {
		// Consult durable tool evidence even on an otherwise silent failure.
		// ACP cannot prove non-execution. Never arm a timer or repeat this input.
		refresh := executionuc.NewBarrierEvent(executionuc.RefreshEvidence, s.Epoch).ForAttempt(s.activeAttemptID)
		// Stop and storage faults still need settlement unless the producer was canceled.
		if err := s.Emit(ctx, refresh); err != nil && ctx.Err() != nil {
			return TurnRetryDecision{}, false, err
		}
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
	s.originalReqID = 0
	s.originalResponse = mo.None[framing.Envelope]()
	s.originalFailure = mo.None[TurnOutcome]()
	s.steerReqID = 0
	s.steerOperation = ""
	s.activeID = 0
	s.activeAttemptID = 0
	s.clearPendingSteer()
	s.steerNonResumable = nil
	s.supersededID = 0
	s.canceling = false
	s.priorEnded = false
	s.priorOutcome = TurnOutcome{}
	s.retryPending = false
	s.retryAttempt = 0
	s.hasProgress = false
	s.activeIsCommand = false
	s.activePromptBlocks = nil
}

// emitDiagnostic publishes one user-facing diagnostic progress event.
func (s *State) emitDiagnostic(ctx context.Context, msg string) error {
	diag := execution.Progress{
		NestedTools: nil,
		Background:  false,
		ToolServer:  "",
		ToolOutput:  "",
		Kind:        execution.Diagnostic,
		Text:        msg,
		Tool:        "",
		ToolID:      "",
		Subject:     "",
		Args:        nil,
		Failed:      false,
	}
	return s.Emit(ctx, executionuc.NewOutputEvent(s.Epoch, diag))
}
