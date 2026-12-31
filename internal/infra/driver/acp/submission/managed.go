package submission

import (
	"context"
	"errors"
	"fmt"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/handshake"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// submitManaged reserves the instruction before writing. A successful pipe write
// is not evidence: only attributable output, tools or successful settlement are.
func (s *State) submitManaged(ctx context.Context, sessionID string, input executionuc.Input) error {
	if s.Active() {
		return executionuc.RefusalError{Cause: errors.New("ACP turn already active")}
	}
	instructions := input.Context
	if !s.NativePrompt && s.Instructions != "" {
		if instructions != "" {
			instructions = s.Instructions + promptBlockSep + instructions
		} else {
			instructions = s.Instructions
		}
	}
	blocks := composePromptBlocks(input.Prompts(), instructions)
	id := s.NextID()
	params := promptParams{
		SessionID: sessionID,
		Prompt:    blocks,
	}
	barrier := executionuc.NewBarrierEvent(executionuc.GuidedInputSent, s.Epoch).ForAttempt(input.AttemptID)
	if err := s.Emit(ctx, barrier); err != nil {
		return err
	}
	s.BeforeTurn()
	s.Coalescer.Reset()
	if err := framing.WriteRequest(ctx, s.Write, id, framing.MethodSessionPrompt, params); err != nil {
		return err
	}
	s.originalReqID = id
	s.activeAttemptID = input.AttemptID
	return nil
}

// SteerManaged dispatches concurrent mid-turn guidance with optional image blocks.
func (s *State) SteerManaged(
	ctx context.Context, sessionID string, action chat.Action, images []chat.ImageInput,
) error {
	if !s.Managed || !s.SupportsSteering || s.originalReqID == 0 ||
		s.activeAttemptID != action.AttemptID || s.steerReqID != 0 {
		return executionuc.RefusalError{Cause: executionuc.ErrStaleHandle}
	}
	barrier := executionuc.NewBarrierEvent(executionuc.TurnEffect, s.Epoch).ForAttempt(action.AttemptID)
	barrier.ItemID = action.ID
	if err := s.Emit(ctx, barrier); err != nil {
		return executionuc.RefusalError{Cause: err}
	}
	blocks := make([]promptBlock, 0, 1+len(images))
	if action.Text != "" {
		blocks = append(blocks, textBlock(action.Text))
	}
	blocks = appendImageBlocks(blocks, images)
	id := s.NextID()
	params := promptParams{
		SessionID: sessionID,
		Prompt:    blocks,
	}
	if err := framing.WriteRequest(ctx, s.Write, id, framing.MethodSessionPrompt, params); err != nil {
		return err
	}
	s.steerReqID, s.steerOperation = id, action.ID
	return nil
}

// handleManagedResponse hands active ownership to a concurrent correction on clean original end_turn,
// or keeps the attempt open until both native requests settle on failure, poison, or Stop drain.
func (s *State) handleManagedResponse(ctx context.Context, frame framing.Envelope) (bool, error) {
	switch {
	case s.originalReqID != 0 && framing.IDMatches(frame.ID, s.originalReqID):
		s.observePromptResult(ctx, frame, true)
		if s.steerReqID != 0 {
			promoted, err := s.handleOriginalWithSteer(ctx, frame)
			if err != nil || promoted {
				return true, err
			}
		}
		s.originalReqID = 0
		s.originalResponse = mo.Some(frame)
		closed := executionuc.NewBarrierEvent(executionuc.TargetClosed, s.Epoch).ForAttempt(s.activeAttemptID)
		if err := s.Emit(ctx, closed); err != nil {
			return true, err
		}
	case s.steerReqID != 0 && framing.IDMatches(frame.ID, s.steerReqID):
		// While the original prompt is still running, a secondary correction response does not finalize its pending reading.
		s.observePromptResult(ctx, frame, s.originalReqID == 0)
		if err := s.observeManagedCorrection(ctx, frame); err != nil {
			return true, err
		}
	default:
		return false, nil
	}
	if original, ok := s.originalResponse.Get(); ok && s.steerReqID == 0 {
		_, err := s.settleActive(ctx, original)
		return true, err
	}
	return true, nil
}

// handleOriginalWithSteer resolves an original prompt response while a correction RPC is in flight.
// It confirms delivery and promotes steerReqID on a clean successful end_turn, or captures original
// failure/poison for drain before late output arrives.
func (s *State) handleOriginalWithSteer(ctx context.Context, frame framing.Envelope) (bool, error) {
	raw, rpcErr := frame.Response(framing.MethodSessionPrompt)
	clean := !s.canceling && rpcErr == nil && decodeStopReason(raw) == StopReasonEndTurn
	// Probe as end_turn when rpcErr == nil so Stop/cancel drain still catches text or log-only session loss
	// before late drain output arrives, without flushing or splitting the open managed prose block.
	outcome := s.classifyTurn(TurnInput{
		StopReason:      StopReasonEndTurn,
		RPCError:        rpcErr,
		AccumulatedText: s.Coalescer.AccumulatedText(),
		OpenText:        s.Coalescer.PeekOpenText(),
	})
	if !clean {
		if outcome.NonResumable {
			s.originalFailure = mo.Some(outcome)
		}
		return false, nil
	}
	if blocksHandover(outcome) {
		s.originalFailure = mo.Some(outcome)
		return false, nil
	}
	if s.CloseOpenBlock != nil {
		if err := s.CloseOpenBlock(ctx); err != nil {
			// Original already ended on the wire; retain its response so steerReqID still drains.
			s.originalReqID = 0
			s.originalResponse = mo.Some(frame)
			return false, err
		}
	}
	delivered := executionuc.NewBarrierEvent(executionuc.SteeringDelivered, s.Epoch).ForAttempt(s.activeAttemptID)
	delivered.ItemID = s.steerOperation
	if err := s.Emit(ctx, delivered); err != nil {
		// Original already ended on the wire; retain its response so steerReqID still drains.
		s.originalReqID = 0
		s.originalResponse = mo.Some(frame)
		return false, err
	}
	s.originalReqID = s.steerReqID
	s.steerReqID, s.steerOperation = 0, ""
	return true, nil
}

// mergeManagedOriginalFailure preserves a previously classified original failure or session loss across drain.
func mergeManagedOriginalFailure(saved, final TurnOutcome) TurnOutcome {
	if saved.NonResumable && (!final.NonResumable || final.Failure == nil) {
		return saved
	}
	if saved.Failure != nil && final.Failure == nil && !final.NonResumable {
		return saved
	}
	return final
}

// blocksHandover reports whether an original turn outcome is unsuccessful and must prevent steer promotion.
func blocksHandover(outcome TurnOutcome) bool {
	return outcome.Failure != nil || outcome.NonResumable || outcome.Stopped
}

// canceledCorrection diagnoses a concurrent steering RPC canceled before confirmation.
const canceledCorrection = "ACP prompt canceled while correction was in flight"

// observeManagedCorrection translates a direct correction RPC response into a correlated delivery outcome.
func (s *State) observeManagedCorrection(ctx context.Context, frame framing.Envelope) error {
	raw, rpcErr := frame.Response(framing.MethodSessionPrompt)
	var (
		kind  executionuc.DriverEventKind
		cause error
	)
	if rpcErr != nil {
		kind, cause = executionuc.SteeringUncertain, rpcErr
		outcome := s.classifyTurn(TurnInput{
			StopReason:      "",
			RPCError:        rpcErr,
			AccumulatedText: "",
			OpenText:        "",
		})
		if outcome.Failure != nil {
			cause = outcome.Failure
		}
		if outcome.NonResumable {
			return ManagedSessionLossError{Cause: cause}
		}
		if refused("", rpcErr) {
			kind = executionuc.SteeringRefused
		}
	} else {
		switch stop := decodeStopReason(raw); stop {
		case StopReasonEndTurn:
			kind = executionuc.SteeringDelivered
		case StopReasonRefusal:
			kind, cause = executionuc.SteeringRefused, errors.New(steerRefusalDiagnostic)
		case StopReasonCancelled:
			kind, cause = executionuc.SteeringUncertain, errors.New(canceledCorrection)
		default:
			kind, cause = executionuc.SteeringUncertain, incompleteTurn(stop)
		}
	}
	event := executionuc.NewBarrierEvent(kind, s.Epoch).ForAttempt(s.activeAttemptID)
	event.ItemID, event.Cause = s.steerOperation, cause
	// A correlated response clears the provider slot even when outcome remains uncertain.
	s.steerReqID, s.steerOperation = 0, ""
	return s.Emit(ctx, event)
}

// ManagedSessionLossError reports a correction response that makes the entire session non-resumable.
type ManagedSessionLossError struct {
	// Cause preserves the profile's classified provider failure.
	Cause error
}

// Error returns the classified provider failure.
func (e ManagedSessionLossError) Error() string { return e.Cause.Error() }

// Unwrap exposes the original classified cause.
func (e ManagedSessionLossError) Unwrap() error { return e.Cause }

// Command runs an advertised native command outside ordinary delivery and reports lost session continuity.
func (s *State) Command(
	ctx context.Context, call handshake.CallFunc, sessionID, text string,
) (nonResumable bool, err error) {
	return s.runNativePrompt(ctx, call, sessionID, text, s.Classify)
}

// Compact runs a native compaction exchange, distinguishing non-resumable failures from refusals.
func (s *State) Compact(
	ctx context.Context, call handshake.CallFunc, sessionID, text string, classify func(TurnInput) TurnOutcome,
) (nonResumable bool, err error) {
	return s.runNativePrompt(ctx, call, sessionID, text, classify)
}

// runNativePrompt sends only the native command and classifies its correlated response.
func (s *State) runNativePrompt(
	ctx context.Context, call handshake.CallFunc, sessionID, text string, classify func(TurnInput) TurnOutcome,
) (nonResumable bool, err error) {
	s.BeforeTurn()
	s.Coalescer.Reset()
	params := promptParams{
		SessionID: sessionID,
		Prompt:    []promptBlock{textBlock(text)},
	}
	raw, err := call(ctx, framing.MethodSessionPrompt, params)
	if s.OnPromptResult != nil {
		if err == nil {
			s.OnPromptResult(ctx, raw, true)
		} else {
			s.OnPromptResult(ctx, nil, true)
		}
	}
	stop, rpcErr := "", err
	if err == nil {
		stop = decodeStopReason(raw)
		rpcErr = incompleteTurn(stop)
	} else if _, ok := errors.AsType[framing.RPCError](err); !ok {
		return false, err
	}

	// Correlated errors can carry session-loss evidence even when their code normally means refusal.
	s.Coalescer.Flush()
	outcome := classify(TurnInput{
		StopReason:      stop,
		RPCError:        rpcErr,
		AccumulatedText: s.Coalescer.AccumulatedText(),
		OpenText:        "",
	})
	if outcome.Failure != nil && outcome.NonResumable {
		return true, outcome.Failure
	}
	if err != nil {
		// Use the original RPC code for disposition, but preserve the profile's diagnostic.
		cause := err
		if outcome.Failure != nil {
			cause = outcome.Failure
		}
		if refused("", err) {
			return false, executionuc.RefusalError{Cause: cause}
		}
		return false, cause
	}
	if outcome.Failure != nil {
		return false, executionuc.RefusalError{Cause: outcome.Failure}
	}
	if stop != StopReasonEndTurn {
		return false, executionuc.RefusalError{Cause: fmt.Errorf("ACP command stopped: %s", stop)}
	}
	return false, nil
}

// Only end_turn is success. In particular, output truncated at a token or
// turn limit remains partial, even when the response is otherwise valid.
func incompleteTurn(stop string) error {
	switch stop {
	case StopReasonEndTurn, StopReasonRefusal, StopReasonCancelled:
		return nil
	case "":
		return errors.New("ACP prompt returned no stop reason")
	default:
		return fmt.Errorf("ACP prompt stopped: %s", stop)
	}
}

// refused reports whether a stop reason or JSON-RPC error code represents a prompt refusal.
func refused(stop string, err error) bool {
	const invalidParams = -32602
	rpc, ok := errors.AsType[framing.RPCError](err)
	return stop == StopReasonRefusal || ok && rpc.Code != nil &&
		(*rpc.Code == invalidParams || *rpc.Code == framing.MethodNotFoundCode)
}
