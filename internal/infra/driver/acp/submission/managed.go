package submission

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"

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
	const textParts = 2 // Guidance and the unmodified operator text.
	blocks := make([]promptBlock, 0, textParts+len(input.Images))
	contextText := input.Context
	if !s.NativePrompt && s.Instructions != "" {
		contextText = s.Instructions + "\n\n" + contextText
	}
	if contextText != "" {
		blocks = append(blocks, textBlock(fmt.Sprintf(instructionsFormat, contextText)))
	}
	for _, m := range input.Prompts() {
		if m.Text != "" {
			blocks = append(blocks, textBlock(m.Text))
		}
		blocks = appendImageBlocks(blocks, m.Images)
	}
	id := s.NextID()
	params := promptParams{
		SessionID: sessionID,
		Prompt:    blocks,
	}
	request := framing.Request{
		Version: framing.RPCVersion,
		ID:      id,
		Method:  framing.MethodSessionPrompt,
		Params:  params,
	}
	data, encodeErr := json.Marshal(request)
	if encodeErr != nil {
		return encodeErr
	}
	if len(data) >= framing.MaxRPCFrame {
		return executionuc.OverflowError{Cause: fmt.Errorf("ACP prompt exceeds %d bytes", framing.MaxRPCFrame)}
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
	s.activeID = id
	s.activeAttemptID = input.AttemptID
	return nil
}

// SteerManaged dispatches concurrent mid-turn guidance with optional image blocks.
func (s *State) SteerManaged(
	ctx context.Context, sessionID string, action chat.Action, images []chat.ImageInput,
) error {
	if !s.Managed || !s.SupportsSteering || !s.Active() ||
		s.activeAttemptID != action.AttemptID || s.pendingSteerID != 0 {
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
	s.pendingSteerID = id
	s.pendingSteerAttemptID = action.AttemptID
	s.pendingSteerItemID = action.ID
	s.pendingSteerIsCommand = false
	s.pendingSteerBlocks = blocks
	return nil
}

// appendImageBlocks converts image inputs into ACP image content blocks appended to blocks.
func appendImageBlocks(blocks []promptBlock, images []chat.ImageInput) []promptBlock {
	const image = "image"
	for _, part := range images {
		blocks = append(blocks, promptBlock{
			Type: image,
			Text: "",
			Data: part.Data,
			MIME: part.MediaType,
		})
	}
	return blocks
}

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
