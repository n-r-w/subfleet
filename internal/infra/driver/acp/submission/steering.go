package submission

import (
	"context"

	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// steerRefusalDiagnostic reports an explicit refusal response to a concurrent steering prompt.
const steerRefusalDiagnostic = "ACP peer refused concurrent steering prompt"

// hasPendingSteer reports whether a concurrent steering prompt is queued or completed ahead of Turn 1.
func (s *State) hasPendingSteer() bool {
	return s.pendingSteerID != 0 || s.pendingSteerCompleted
}

// clearPendingSteer resets queued steering tracking fields without altering active turn ownership.
func (s *State) clearPendingSteer() {
	s.pendingSteerID = 0
	s.pendingSteerAttemptID = 0
	s.pendingSteerItemID = ""
	s.pendingSteerIsCommand = false
	s.pendingSteerBlocks = nil
	s.pendingSteerCompleted = false
	s.steerAnswerOffset = 0
}

// flushOutputs flushes buffered coalescer chunks, notes progress, and emits them in order.
func (s *State) flushOutputs(ctx context.Context) error {
	flushed := s.Coalescer.Flush()
	s.NoteOutputs(flushed, nil)
	for i := range flushed {
		if err := s.Emit(ctx, executionuc.NewOutputEvent(s.Epoch, flushed[i])); err != nil {
			return err
		}
	}
	return nil
}

// applySessionLoss forces a non-resumable failure on outcome so Stop cannot leave a poisoned session reusable.
func applySessionLoss(outcome *TurnOutcome, cause error) {
	outcome.NonResumable = true
	outcome.Stopped = false
	if outcome.Failure == nil {
		outcome.Failure = cause
		outcome.Response = ""
	}
}

// classifyTurn runs the configured classifier or falls back to StandardClassify.
func (s *State) classifyTurn(in TurnInput) TurnOutcome {
	classify := s.Classify
	if classify == nil {
		return StandardClassify(in)
	}
	return classify(in)
}

// emitFailureDiagnostics emits every non-empty diagnostic from outcome or falls back to its failure text.
func (s *State) emitFailureDiagnostics(ctx context.Context, outcome TurnOutcome) error {
	emitted := false
	for _, msg := range outcome.Diagnostics {
		if msg == "" {
			continue
		}
		emitted = true
		if err := s.emitDiagnostic(ctx, msg); err != nil {
			return err
		}
	}
	if !emitted && outcome.Failure != nil {
		return s.emitDiagnostic(ctx, outcome.Failure.Error())
	}
	return nil
}

// promotePendingSteer transitions a queued steer to active ownership and resets per-turn buffers.
func (s *State) promotePendingSteer(ctx context.Context) error {
	if s.pendingSteerID == 0 {
		return nil
	}
	delivered := executionuc.NewBarrierEvent(executionuc.SteeringDelivered, s.Epoch).ForAttempt(s.pendingSteerAttemptID)
	delivered.ItemID = s.pendingSteerItemID
	if err := s.Emit(ctx, delivered); err != nil {
		return err
	}
	hadActive := s.activeID != 0
	// Keep delegated log offsets anchored at prompt dispatch so evidence written after steer dispatch is not skipped.
	if s.Managed && hadActive && s.BeforeTurn != nil {
		s.BeforeTurn()
	}
	s.supersededID = s.activeID
	s.activeID = s.pendingSteerID
	s.activeAttemptID = s.pendingSteerAttemptID
	s.activeIsCommand = s.pendingSteerIsCommand
	s.activePromptBlocks = s.pendingSteerBlocks
	s.clearPendingSteer()
	s.retryAttempt = 0
	s.hasProgress = false
	if !s.Managed && hadActive {
		s.Coalescer.ResetForSteer()
	} else {
		s.Coalescer.Reset()
	}
	return nil
}

// handlePendingSteerResponse processes a JSON-RPC response matching the queued steering prompt.
func (s *State) handlePendingSteerResponse(ctx context.Context, frame framing.Envelope) error {
	raw, rpcErr := frame.Response(framing.MethodSessionPrompt)
	if s.Managed {
		s.clearPendingSteer()
		if rpcErr != nil {
			return s.emitDiagnostic(ctx, rpcErr.Error())
		}
		return nil
	}
	stopReason := ""
	if rpcErr == nil {
		stopReason = decodeStopReason(raw)
	}
	if s.priorEnded {
		return s.finishCancelDrainedSteer(ctx, stopReason, rpcErr)
	}
	// Turn 1 is still in flight; record steer completion or rejection without settling early.
	if rpcErr != nil {
		s.clearPendingSteer()
		steerOutcome := s.classifyTurn(TurnInput{
			StopReason:      "",
			RPCError:        rpcErr,
			AccumulatedText: "",
		})
		if steerOutcome.NonResumable {
			s.steerNonResumable = steerOutcome.Failure
			return s.emitFailureDiagnostics(ctx, steerOutcome)
		}
		return s.emitDiagnostic(ctx, rpcErr.Error())
	}
	if stopReason == StopReasonRefusal {
		s.clearPendingSteer()
		return s.emitDiagnostic(ctx, steerRefusalDiagnostic)
	}
	if stopReason == StopReasonEndTurn {
		s.pendingSteerID = 0
		s.pendingSteerCompleted = true
		return nil
	}
	s.clearPendingSteer()
	return nil
}

// finishCancelDrainedSteer resolves the second RPC after Turn 1 already ended during cancel drain.
func (s *State) finishCancelDrainedSteer(ctx context.Context, stopReason string, rpcErr error) error {
	s.pendingSteerID = 0
	if s.priorOutcome.Failure == nil && rpcErr == nil && stopReason == StopReasonEndTurn {
		return s.deliverCompletedSteer(ctx)
	}
	if err := s.flushOutputs(ctx); err != nil {
		return err
	}
	if err := s.recordDrainedSteerOutcome(ctx, stopReason, rpcErr); err != nil {
		return err
	}
	return s.publishOutcome(ctx, s.priorOutcome, "", nil)
}

// recordDrainedSteerOutcome emits diagnostics and propagates session-loss from a canceled or failed Turn 2.
func (s *State) recordDrainedSteerOutcome(ctx context.Context, stopReason string, rpcErr error) error {
	if rpcErr == nil {
		if stopReason == StopReasonRefusal {
			return s.emitDiagnostic(ctx, steerRefusalDiagnostic)
		}
		return nil
	}
	steerOutcome := s.classifyTurn(TurnInput{
		StopReason:      "",
		RPCError:        rpcErr,
		AccumulatedText: "",
	})
	if !steerOutcome.NonResumable {
		return s.emitDiagnostic(ctx, rpcErr.Error())
	}
	applySessionLoss(&s.priorOutcome, steerOutcome.Failure)
	return s.emitFailureDiagnostics(ctx, steerOutcome)
}

// handleDelegatedActiveWithSteer handles a Turn 1 response while a delegated steer is tracked.
func (s *State) handleDelegatedActiveWithSteer(ctx context.Context, frame framing.Envelope) (bool, error) {
	if s.pendingSteerCompleted {
		return true, s.finishTurn1AfterSteerCompleted(ctx, frame)
	}
	raw, rpcErr := frame.Response(framing.MethodSessionPrompt)
	stopReason := ""
	if rpcErr == nil {
		stopReason = decodeStopReason(raw)
	}
	if s.canceling {
		return true, s.saveCancelDrainedTurn1(ctx, stopReason, rpcErr)
	}
	if rpcErr == nil && (stopReason == StopReasonEndTurn || stopReason == StopReasonCancelled) {
		return true, s.promoteDelegatedSteerOnTurn1(ctx)
	}
	return false, nil
}

// saveCancelDrainedTurn1 flushes and classifies Turn 1 during Stop drain while waiting for Turn 2 to finish.
func (s *State) saveCancelDrainedTurn1(ctx context.Context, stopReason string, rpcErr error) error {
	if err := s.flushOutputs(ctx); err != nil {
		return err
	}
	outcome := s.classifyTurn(TurnInput{
		StopReason:      stopReason,
		RPCError:        rpcErr,
		AccumulatedText: s.Coalescer.AccumulatedText(),
	})
	// Check whether Turn 1 text/log already poisoned the session even if Turn 1 ended as canceled.
	if outcome.Failure == nil && rpcErr == nil {
		poison := s.classifyTurn(TurnInput{
			StopReason:      StopReasonEndTurn,
			RPCError:        nil,
			AccumulatedText: s.Coalescer.AccumulatedText(),
		})
		if poison.NonResumable {
			outcome = poison
		}
	}
	if outcome.Failure != nil {
		// Persist provider failure diagnostics immediately so a partial cancel drain cannot lose them.
		if err := s.emitFailureDiagnostics(ctx, outcome); err != nil {
			return err
		}
		outcome.Diagnostics = nil
	} else {
		// Isolate Turn 2's notice window from non-fatal Turn 1 notices while keeping tools and log offset intact.
		s.Coalescer.ResetFilter()
	}
	s.priorOutcome = outcome
	s.priorEnded = true
	s.activeID = 0
	s.steerAnswerOffset = s.Coalescer.AnswerCount()
	return nil
}

// promoteDelegatedSteerOnTurn1 flushes Turn 1, preserves non-resumable poison, and hands ownership to Turn 2.
func (s *State) promoteDelegatedSteerOnTurn1(ctx context.Context) error {
	if err := s.flushOutputs(ctx); err != nil {
		return err
	}
	// Preserve session-wide non-resumable failures instead of erasing them on early handoff,
	// even when Turn 1 ended with non-Stop canceled rather than end_turn.
	turn1Outcome := s.classifyTurn(TurnInput{
		StopReason:      StopReasonEndTurn,
		RPCError:        nil,
		AccumulatedText: s.Coalescer.AccumulatedText(),
	})
	if turn1Outcome.NonResumable {
		return s.publishOutcome(ctx, turn1Outcome, StopReasonEndTurn, nil)
	}
	if err := s.promotePendingSteer(ctx); err != nil {
		// Turn 1 already ended on the wire; deny permissions while keeping Turn 2 in flight for drain.
		s.activeID = 0
		return err
	}
	s.supersededID = 0
	return nil
}

// finishTurn1AfterSteerCompleted settles once Turn 1 responds after Turn 2 already returned end_turn.
func (s *State) finishTurn1AfterSteerCompleted(ctx context.Context, frame framing.Envelope) error {
	raw, rpcErr := frame.Response(framing.MethodSessionPrompt)
	stopReason := ""
	if rpcErr == nil {
		stopReason = decodeStopReason(raw)
	}
	if rpcErr != nil || stopReason == StopReasonRefusal {
		if err := s.flushOutputs(ctx); err != nil {
			return err
		}
		outcome := s.classifyTurn(TurnInput{
			StopReason:      stopReason,
			RPCError:        rpcErr,
			AccumulatedText: s.Coalescer.AccumulatedText(),
		})
		return s.publishOutcome(ctx, outcome, stopReason, rpcErr)
	}
	// Check whether already-flushed Turn 1 content established a session-wide failure before transferring.
	if stopReason == StopReasonEndTurn {
		turn1Outcome := s.classifyTurn(TurnInput{
			StopReason:      stopReason,
			RPCError:        nil,
			AccumulatedText: s.Coalescer.AccumulatedText(),
		})
		if turn1Outcome.Failure != nil {
			if err := s.flushOutputs(ctx); err != nil {
				return err
			}
			return s.publishOutcome(ctx, turn1Outcome, stopReason, nil)
		}
	}
	return s.deliverCompletedSteer(ctx)
}

// deliverCompletedSteer emits SteeringDelivered, flushes buffered candidate text under Turn 2, and settles.
func (s *State) deliverCompletedSteer(ctx context.Context) error {
	delivered := executionuc.NewBarrierEvent(executionuc.SteeringDelivered, s.Epoch).ForAttempt(s.pendingSteerAttemptID)
	if err := s.Emit(ctx, delivered); err != nil {
		s.clearTurnState()
		return err
	}
	// Flush buffered candidate output after delivery so the transcript assigns it to Turn 2 without duplication.
	if err := s.flushOutputs(ctx); err != nil {
		s.clearTurnState()
		return err
	}
	candidateText := s.Coalescer.AccumulatedTextFrom(s.steerAnswerOffset)
	outcome := s.classifyTurn(TurnInput{
		StopReason:      StopReasonEndTurn,
		RPCError:        nil,
		AccumulatedText: candidateText,
	})
	return s.publishOutcome(ctx, outcome, StopReasonEndTurn, nil)
}
