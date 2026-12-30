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

// handleManagedResponse keeps the original attempt open until both native requests settle.
func (s *State) handleManagedResponse(ctx context.Context, frame framing.Envelope) (bool, error) {
	switch {
	case s.originalReqID != 0 && framing.IDMatches(frame.ID, s.originalReqID):
		s.originalReqID = 0
		s.originalResponse = mo.Some(frame)
		closed := executionuc.NewBarrierEvent(executionuc.TargetClosed, s.Epoch).ForAttempt(s.activeAttemptID)
		if err := s.Emit(ctx, closed); err != nil {
			return true, err
		}
	case s.steerReqID != 0 && framing.IDMatches(frame.ID, s.steerReqID):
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

// unverifiedCorrection describes a prompt response without attributable consumption evidence.
const unverifiedCorrection = "ACP did not provide proof that the correction was consumed"

// observeManagedCorrection reports only evidence attributable to this correction RPC.
func (s *State) observeManagedCorrection(ctx context.Context, frame framing.Envelope) error {
	raw, rpcErr := frame.Response(framing.MethodSessionPrompt)
	kind, cause := executionuc.SteeringUncertain, rpcErr
	stop := ""
	if rpcErr != nil {
		outcome := s.classifyTurn(TurnInput{
			StopReason:      "",
			RPCError:        rpcErr,
			AccumulatedText: "",
		})
		if outcome.Failure != nil {
			cause = outcome.Failure
		}
		if outcome.NonResumable {
			return ManagedSessionLossError{Cause: cause}
		}
	} else {
		stop = decodeStopReason(raw)
		cause = errors.New(unverifiedCorrection)
		if stop == StopReasonRefusal {
			cause = errors.New(steerRefusalDiagnostic)
		}
	}
	if refused(stop, rpcErr) {
		kind = executionuc.SteeringRefused
	}
	event := executionuc.NewBarrierEvent(kind, s.Epoch).ForAttempt(s.activeAttemptID)
	event.ItemID, event.Cause = s.steerOperation, cause
	// A correlated response clears the provider slot even when it cannot prove consumption.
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
