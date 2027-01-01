//go:build !integration

package submission_test

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"errors"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/submission"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestSubmitFirstPromptAndRefusalWithoutSteering verifies first-prompt instructions and RefusalError when active.
func TestSubmitFirstPromptAndRefusalWithoutSteering(t *testing.T) {
	t.Parallel()

	// Arrange a submission state without steering support and with standing instructions.
	var buf bytes.Buffer
	var emitted []executionuc.DriverEvent
	var nextID int64
	st := submission.State{
		Epoch:            1,
		Managed:          false,
		SupportsSteering: false,
		Instructions:     "be concise",
		NativePrompt:     false,
		FirstPromptSent:  false,
		Coalescer:        updates.NewCoalescer(nil, nil, nil),
		Classify:         submission.StandardClassify,
		PlanRetry:        nil,
		BeforeTurn:       nil,
		CloseOpenBlock:   nil,
		NextID:           func() int64 { nextID++; return nextID },
		Write:            &buf,
		Emit: func(_ context.Context, ev executionuc.DriverEvent) error {
			emitted = append(emitted, ev)
			return nil
		},
		OnPromptResult: nil,
	}

	// Act by submitting the first prompt.
	require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
		Trailing:  nil,
		Images:    nil,
		AttemptID: 71,
		Text:      "hello",
		Frozen:    "",
		Context:   "",
	}, false))

	// Assert InputSent and TurnAccepted were emitted and <system_instructions> follows the prompt with a blank line.
	require.True(t, st.Active())
	require.Len(t, emitted, 2)
	require.Equal(t, int64(71), emitted[0].AttemptID)
	require.Equal(t, int64(71), emitted[1].AttemptID)
	require.Equal(t, executionuc.InputSent, emitted[0].Kind)
	require.Equal(t, executionuc.TurnAccepted, emitted[1].Kind)
	require.Equal(t, []wirePromptBlock{
		{Type: "text", Text: "hello", MIME: ""},
		{Type: "text", Text: "\n\n<system_instructions>\nbe concise\n</system_instructions>", MIME: ""},
	}, decodePromptBlocks(t, buf.Bytes()))

	// Act by submitting an overlapping prompt while active without steering.
	err := st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
		Trailing:  nil,
		Images:    nil,
		AttemptID: 82,
		Text:      "overlap",
		Frozen:    "",
		Context:   "",
	}, false)

	// Assert RefusalError is returned and SubmissionRejected was emitted while turn stays active.
	require.Error(t, err)
	_, isRefusal := errors.AsType[executionuc.RefusalError](err)
	require.True(t, isRefusal)
	require.True(t, st.Active())
	require.Equal(t, executionuc.SubmissionRejected, emitted[len(emitted)-1].Kind)
	require.Equal(t, int64(82), emitted[len(emitted)-1].AttemptID)
	require.Equal(t, 1, bytes.Count(buf.Bytes(), []byte{'\n'}))
}

// TestConcurrentSteeringLifecycle verifies delegated steering promotes on Turn 1 end_turn, not usage_update.
func TestConcurrentSteeringLifecycle(t *testing.T) {
	t.Parallel()

	// Arrange a submission state with steering enabled and a coalescer for chunk streaming.
	var buf bytes.Buffer
	var emitted []executionuc.DriverEvent
	var nextID int64
	coalescer := updates.NewCoalescer(nil, nil, nil)
	st := submission.State{
		Epoch:            2,
		Managed:          false,
		SupportsSteering: true,
		Instructions:     "",
		NativePrompt:     true,
		FirstPromptSent:  false,
		Coalescer:        coalescer,
		Classify:         submission.StandardClassify,
		PlanRetry:        nil,
		BeforeTurn:       nil,
		CloseOpenBlock:   nil,
		NextID:           func() int64 { nextID++; return nextID },
		Write:            &buf,
		Emit: func(_ context.Context, ev executionuc.DriverEvent) error {
			emitted = append(emitted, ev)
			return nil
		},
		OnPromptResult: nil,
	}

	// Act: submit turn 1 (id=1), queue steer (id=2), receive an intervening usage_update, then settle id=1 and id=2.
	require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
		Trailing:  nil,
		Images:    nil,
		AttemptID: 71,
		Text:      "turn1",
		Frozen:    "",
		Context:   "",
	}, false))
	require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
		Trailing:  nil,
		Images:    nil,
		AttemptID: 82,
		Text:      "steer2",
		Frozen:    "",
		Context:   "",
	}, false))
	emitUsageBoundary(t, coalescer, &st, &emitted)
	// Assert usage_update alone did not prematurely promote steering while id=1 is still in flight.
	require.NoError(t, st.AuthorizePermission(t.Context()))
	require.Equal(t, int64(71), emitted[len(emitted)-1].AttemptID)

	handled, retry, err := st.HandleResponse(t.Context(), framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value("1"),
		Method:  "",
		Params:  nil,
		Result:  jsontext.Value(`{"stopReason":"end_turn"}`),
		Error:   nil,
	})
	require.NoError(t, err)
	require.True(t, handled)
	require.False(t, retry.Retry)
	require.True(t, st.Active(), "early Turn 1 end_turn must keep Turn 2 active")
	require.NoError(t, st.AuthorizePermission(t.Context()))
	require.Equal(t, int64(82), emitted[len(emitted)-1].AttemptID)

	coalescer.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"steered ok"}}}`,
	), st.InFlight())

	handled, retry, err = st.HandleResponse(t.Context(), framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value("2"),
		Method:  "",
		Params:  nil,
		Result:  jsontext.Value(`{"stopReason":"end_turn"}`),
		Error:   nil,
	})
	require.NoError(t, err)
	require.True(t, handled)
	require.False(t, retry.Retry)
	require.False(t, st.Active())

	// Assert exact event sequence and final steered answer.
	kinds := make([]executionuc.DriverEventKind, 0, len(emitted))
	for _, ev := range emitted {
		kinds = append(kinds, ev.Kind)
	}
	require.Equal(t, []executionuc.DriverEventKind{
		executionuc.InputSent,
		executionuc.TurnAccepted,
		executionuc.InputSent,
		executionuc.SteeringQueued,
		executionuc.TurnEffect,
		executionuc.SteeringDelivered,
		executionuc.TurnEffect,
		executionuc.Output,
		executionuc.TurnSettled,
	}, kinds)
	require.Equal(t, []int64{71, 71, 82, 82, 71, 82, 82, 0, 0}, []int64{
		emitted[0].AttemptID, emitted[1].AttemptID, emitted[2].AttemptID,
		emitted[3].AttemptID, emitted[4].AttemptID, emitted[5].AttemptID,
		emitted[6].AttemptID, emitted[7].AttemptID, emitted[8].AttemptID,
	})
	require.Equal(t, "steered ok", emitted[len(emitted)-1].Result.MustGet().Response)
	require.Equal(t, 2, bytes.Count(buf.Bytes(), []byte{'\n'}))
}

// TestAsyncSteerErrorBeforeDelivery verifies diagnostic emission on async steer rejection while Turn 1 completes.
func TestAsyncSteerErrorBeforeDelivery(t *testing.T) {
	t.Parallel()

	// Arrange an active turn (id=1) with a queued steer (id=2).
	var buf bytes.Buffer
	var emitted []executionuc.DriverEvent
	var nextID int64
	st := submission.State{
		Epoch:            3,
		Managed:          false,
		SupportsSteering: true,
		Instructions:     "",
		NativePrompt:     true,
		FirstPromptSent:  true,
		Coalescer:        updates.NewCoalescer(nil, nil, nil),
		Classify: func(in submission.TurnInput) submission.TurnOutcome {
			out := submission.StandardClassify(in)
			out.Diagnostics = []string{"turn1-diag"}
			return out
		},
		PlanRetry:      nil,
		BeforeTurn:     nil,
		CloseOpenBlock: nil,
		NextID:         func() int64 { nextID++; return nextID },
		Write:          &buf,
		Emit: func(_ context.Context, ev executionuc.DriverEvent) error {
			emitted = append(emitted, ev)
			return nil
		},
		OnPromptResult: nil,
	}

	require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
		Trailing:  nil,
		Images:    nil,
		AttemptID: 71,
		Text:      "turn1",
		Frozen:    "",
		Context:   "",
	}, false))
	require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
		Trailing:  nil,
		Images:    nil,
		AttemptID: 82,
		Text:      "steer2",
		Frozen:    "",
		Context:   "",
	}, false))

	// Act: steer RPC (id=2) fails asynchronously before SteeringDelivered.
	handled, retry, err := st.HandleResponse(t.Context(), framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value("2"),
		Method:  "",
		Params:  nil,
		Result:  nil,
		Error:   jsontext.Value(`{"code":-32000,"message":"steer rejected"}`),
	})
	require.NoError(t, err)
	require.True(t, handled)
	require.False(t, retry.Retry)
	require.True(t, st.Active(), "original turn must remain active")

	// Assert the rejected steering RPC did not transfer permission ownership.
	require.NoError(t, st.AuthorizePermission(t.Context()))
	require.Equal(t, executionuc.TurnEffect, emitted[len(emitted)-1].Kind)
	require.Equal(t, int64(71), emitted[len(emitted)-1].AttemptID)

	// Act: observe usage after the refusal, then complete the original prompt.
	emitUsageBoundary(t, st.Coalescer, &st, &emitted)
	handled, retry, err = st.HandleResponse(t.Context(), framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value("1"),
		Method:  "",
		Params:  nil,
		Result:  jsontext.Value(`{"stopReason":"end_turn"}`),
		Error:   nil,
	})
	require.NoError(t, err)
	require.True(t, handled)
	require.False(t, retry.Retry)
	require.False(t, st.Active())

	// Assert both diagnostics remain ordered around the permission request, before TurnSettled.
	require.Equal(t, executionuc.Output, emitted[len(emitted)-4].Kind)
	require.Equal(t, execution.Diagnostic, emitted[len(emitted)-4].Progress.MustGet().Kind)
	require.Contains(t, emitted[len(emitted)-4].Progress.MustGet().Text, "steer rejected")
	require.Equal(t, executionuc.Output, emitted[len(emitted)-2].Kind)
	require.Equal(t, "turn1-diag", emitted[len(emitted)-2].Progress.MustGet().Text)
	require.Equal(t, executionuc.TurnSettled, emitted[len(emitted)-1].Kind)
}

// newManagedSteerTestState builds a managed submission State wired to in-memory buffers for steering tests.
func newManagedSteerTestState(supports bool, out *bytes.Buffer, emitted *[]executionuc.DriverEvent) submission.State {
	var nextID int64
	return submission.State{
		Managed:          true,
		Epoch:            3,
		SupportsSteering: supports,
		Instructions:     "",
		NativePrompt:     true,
		FirstPromptSent:  false,
		Coalescer:        updates.NewCoalescer(nil, nil, nil),
		Classify:         nil,
		PlanRetry:        nil,
		BeforeTurn:       func() {},
		CloseOpenBlock:   nil,
		NextID: func() int64 {
			nextID++
			return nextID
		},
		Write: out,
		Emit: func(_ context.Context, ev executionuc.DriverEvent) error {
			*emitted = append(*emitted, ev)
			return nil
		},
		OnPromptResult: nil,
	}
}

// TestManagedGroup keeps an image-only member between the two captions.
func TestManagedGroup(t *testing.T) {
	t.Parallel()
	// Arrange an idle managed session.
	var out bytes.Buffer
	var events []executionuc.DriverEvent
	st := newManagedSteerTestState(true, &out, &events)
	var in executionuc.Input
	in.Text = "first"
	in.Trailing = []executionuc.Prompt{{Text: "", Images: []chat.ImageInput{{}}}, {Text: "last", Images: nil}}
	// Act with a single native prompt.
	require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", in, false))
	// Assert ordering on the wire.
	require.Regexp(t, `first.*image.*last`, out.String())
}

// TestSteerManagedWithImageHandsOverToCorrection verifies managed steering sends image blocks,
// confirms delivery on clean handover, and settles once the promoted request completes.
func TestSteerManagedWithImageHandsOverToCorrection(t *testing.T) {
	t.Parallel()

	// Arrange an active managed turn on attempt 7 with steering enabled.
	var out bytes.Buffer
	var emitted []executionuc.DriverEvent
	st := newManagedSteerTestState(true, &out, &emitted)
	require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
		Trailing:  nil,
		Images:    nil,
		AttemptID: 7,
		Text:      "turn1",
		Frozen:    "",
		Context:   "ctx",
	}, false))
	action := chat.Action{
		Binding:            mo.None[chat.PromptBinding](),
		Images:             nil,
		ID:                 "op-steer-1",
		Kind:               chat.Steer,
		Text:               "adjust",
		AttemptID:          7,
		CapabilityRevision: 1,
	}
	const pngMIME = "image/png"
	img := chat.Image{
		ID:        "img-1",
		MediaType: pngMIME,
		Size:      4,
		Width:     1,
		Height:    1,
	}
	images := []chat.ImageInput{{
		Image: img,
		Data:  []byte("png!"),
	}}

	// Act: send managed steer, then receive the original reply ahead of the correction.
	require.NoError(t, st.SteerManaged(t.Context(), "s1", action, images))
	require.Contains(t, out.String(), `"text":"adjust"`)
	require.Contains(t, out.String(), `"type":"image"`)
	require.Contains(t, out.String(), `"mimeType":"`+pngMIME+`"`)
	handled, _, err := st.HandleResponse(t.Context(), framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value("1"),
		Method:  "",
		Params:  nil,
		Result:  jsontext.Value(`{"stopReason":"end_turn"}`),
		Error:   nil,
	})
	require.NoError(t, err)
	require.True(t, handled)

	// Assert the original end_turn hands ownership to the correction and confirms delivery.
	require.True(t, st.Active())
	require.Len(t, emitted, 3)
	require.Equal(t, executionuc.TurnEffect, emitted[1].Kind)
	require.Equal(t, action.ID, emitted[1].ItemID)
	require.Equal(t, executionuc.SteeringDelivered, emitted[2].Kind)
	require.Equal(t, action.ID, emitted[2].ItemID)
	require.EqualValues(t, 7, emitted[2].AttemptID)
	require.NoError(t, emitted[2].Cause)

	// Act: the promoted correction responds cleanly.
	handled, _, err = st.HandleResponse(t.Context(), framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value("2"),
		Method:  "",
		Params:  nil,
		Result:  jsontext.Value(`{"stopReason":"end_turn"}`),
		Error:   nil,
	})
	require.NoError(t, err)
	require.True(t, handled)
	require.False(t, st.Active())

	// Assert target closure precedes the attempt's successful settlement.
	require.Len(t, emitted, 5)
	require.Equal(t, executionuc.TargetClosed, emitted[3].Kind)
	require.EqualValues(t, 7, emitted[3].AttemptID)
	require.Equal(t, executionuc.TurnSettled, emitted[4].Kind)
	require.NoError(t, emitted[4].Result.MustGet().Failure)
}

// TestManagedOriginalAnswerContinuesAfterTargetClosure verifies Stop cancel drain does not promote
// and keeps remaining output with the original reply.
func TestManagedOriginalAnswerContinuesAfterTargetClosure(t *testing.T) {
	t.Parallel()

	// Arrange an active managed turn with a buffered chunk, queued steer, and active Stop drain.
	var out bytes.Buffer
	var emitted []executionuc.DriverEvent
	st := newManagedSteerTestState(true, &out, &emitted)
	require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
		Trailing:  nil,
		Images:    nil,
		AttemptID: 9,
		Text:      "turn1",
		Frozen:    "",
		Context:   "",
	}, false))
	st.Coalescer.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"pre"}}}`,
	), true)
	require.NoError(t, st.SteerManaged(t.Context(), "s1", chat.Action{
		Binding:            mo.None[chat.PromptBinding](),
		Images:             nil,
		ID:                 "op-steer-2",
		Kind:               chat.Steer,
		Text:               "next",
		AttemptID:          9,
		CapabilityRevision: 1,
	}, nil))
	st.BeginCancel()

	// Act: first prompt ends with end_turn during Stop drain before any usage_update arrives.
	handled, _, err := st.HandleResponse(t.Context(), framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value("1"),
		Method:  "",
		Params:  nil,
		Result:  jsontext.Value(`{"stopReason":"end_turn"}`),
		Error:   nil,
	})
	require.NoError(t, err)
	require.True(t, handled)
	require.True(t, st.Active())

	// Assert Stop drain closes the target without promoting or settling yet.
	require.Len(t, emitted, 3)
	require.Equal(t, executionuc.TargetClosed, emitted[2].Kind)

	// Act: observe remaining output and a canceled correction after Stop.
	st.Coalescer.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"post"}}}`,
	), st.InFlight())
	handled, _, err = st.HandleResponse(t.Context(), framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value("2"),
		Method:  "",
		Params:  nil,
		Result:  jsontext.Value(`{"stopReason":"` + submission.StopReasonCancelled + `"}`),
		Error:   nil,
	})
	require.NoError(t, err)

	// Assert the canceled correction settles uncertain and does not take ownership of the original response.
	require.True(t, handled)
	require.False(t, st.Active())
	require.Len(t, emitted, 6)
	require.Equal(t, executionuc.SteeringUncertain, emitted[3].Kind)
	require.Equal(t, "op-steer-2", emitted[3].ItemID)
	require.Equal(t, "prepost", emitted[4].Progress.MustGet().Text)
	require.Equal(t, executionuc.TurnSettled, emitted[5].Kind)
	require.Equal(t, "prepost", emitted[5].Result.MustGet().Response)
}

// TestSteerManagedRefusals verifies unsupported, idle, wrong-attempt, and duplicate steers return RefusalError.
func TestSteerManagedRefusals(t *testing.T) {
	t.Parallel()

	// Arrange states covering unsupported steering, idle state, mismatched attempt, and duplicate steer.
	var out bytes.Buffer
	var emitted []executionuc.DriverEvent
	action := chat.Action{
		Binding:            mo.None[chat.PromptBinding](),
		Images:             nil,
		ID:                 "op-s",
		Kind:               chat.Steer,
		Text:               "hi",
		AttemptID:          5,
		CapabilityRevision: 1,
	}

	// Act & Assert: idle or unsupported states refuse with ErrStaleHandle.
	unsupported := newManagedSteerTestState(false, &out, &emitted)
	require.NoError(t, unsupported.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
		Trailing:  nil,
		Images:    nil,
		AttemptID: 5,
		Text:      "turn1",
		Frozen:    "",
		Context:   "",
	}, false))
	var ref executionuc.RefusalError
	require.ErrorAs(t, unsupported.SteerManaged(t.Context(), "s1", action, nil), &ref)
	require.ErrorIs(t, ref.Cause, executionuc.ErrStaleHandle)

	idle := newManagedSteerTestState(true, &out, &emitted)
	require.ErrorAs(t, idle.SteerManaged(t.Context(), "s1", action, nil), &ref)
	require.ErrorIs(t, ref.Cause, executionuc.ErrStaleHandle)

	// Act & Assert: mismatched attempt and duplicate concurrent steer refuse with ErrStaleHandle.
	active := newManagedSteerTestState(true, &out, &emitted)
	require.NoError(t, active.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
		Trailing:  nil,
		Images:    nil,
		AttemptID: 5,
		Text:      "turn1",
		Frozen:    "",
		Context:   "",
	}, false))
	wrong := action
	wrong.AttemptID = 6
	require.ErrorAs(t, active.SteerManaged(t.Context(), "s1", wrong, nil), &ref)
	require.ErrorIs(t, ref.Cause, executionuc.ErrStaleHandle)
	require.NoError(t, active.SteerManaged(t.Context(), "s1", action, nil))
	require.ErrorAs(t, active.SteerManaged(t.Context(), "s1", action, nil), &ref)
	require.ErrorIs(t, ref.Cause, executionuc.ErrStaleHandle)
}

// TestOnPromptResultCalledOnceBeforeSettlement verifies correlated prompt results invoke OnPromptResult
// once before settlement with finalizePending distinguishing active vs secondary steering ownership.
func TestOnPromptResultCalledOnceBeforeSettlement(t *testing.T) {
	t.Parallel()

	type observedResult struct {
		raw             string
		finalizePending bool
	}

	// Arrange a reusable managed submission setup capturing OnPromptResult calls and relevant events.
	newTracedState := func() (submission.State, *[]string, *[]observedResult) {
		var (
			out     bytes.Buffer
			trace   []string
			results []observedResult
		)
		st := newManagedSteerTestState(true, &out, nil)
		st.Emit = func(_ context.Context, ev executionuc.DriverEvent) error {
			if ev.Kind == executionuc.SteeringUncertain {
				trace = append(trace, "steering_uncertain")
			} else if ev.Kind == executionuc.SteeringRefused {
				trace = append(trace, "steering_refused")
			} else if ev.Kind == executionuc.TurnSettled {
				trace = append(trace, "turn_settled")
			}
			return nil
		}
		st.OnPromptResult = func(_ context.Context, raw jsontext.Value, finalizePending bool) {
			trace = append(trace, "prompt_result")
			results = append(results, observedResult{
				raw:             string(raw),
				finalizePending: finalizePending,
			})
		}
		return st, &trace, &results
	}

	origPayload := `{"stopReason":"end_turn","usage":{"inputTokens":10,"outputTokens":5,"totalTokens":15}}`
	steerPayload := `{"stopReason":"` + submission.StopReasonCancelled +
		`","usage":{"inputTokens":2,"outputTokens":1,"totalTokens":3}}`

	// Act: submit a managed prompt + correction, enter Stop drain, and deliver original then steer responses.
	st, trace, results := newTracedState()
	sendManagedCorrection(t, &st)
	st.BeginCancel()
	handled, _, err := st.HandleResponse(t.Context(), managedPromptResponse("1", jsontext.Value(origPayload), nil))
	require.NoError(t, err)
	require.True(t, handled)
	handled, _, err = st.HandleResponse(t.Context(), managedPromptResponse("2", jsontext.Value(steerPayload), nil))
	require.NoError(t, err)
	require.True(t, handled)

	// Assert each response invoked OnPromptResult once before settlement
	// (never repeated on the deferred originalResponse).
	require.Equal(t, []observedResult{
		{raw: origPayload, finalizePending: true},
		{raw: steerPayload, finalizePending: true},
	}, *results)
	require.Equal(t, []string{"prompt_result", "prompt_result", "steering_uncertain", "turn_settled"}, *trace)

	// Act: submit a managed turn whose secondary steering request refuses BEFORE the original finishes.
	st2, trace2, results2 := newTracedState()
	sendManagedCorrection(t, &st2)
	refusalPayload := `{"stopReason":"` + submission.StopReasonRefusal + `"}`
	handled, _, err = st2.HandleResponse(t.Context(), managedPromptResponse("2", jsontext.Value(refusalPayload), nil))
	require.NoError(t, err)
	require.True(t, handled)
	handled, _, err = st2.HandleResponse(t.Context(), managedPromptResponse("1", jsontext.Value(origPayload), nil))
	require.NoError(t, err)
	require.True(t, handled)

	// Assert the early secondary refusal passed finalizePending=false while the original passed true.
	require.Equal(t, []observedResult{
		{raw: refusalPayload, finalizePending: false},
		{raw: origPayload, finalizePending: true},
	}, *results2)
	require.Equal(t, []string{"prompt_result", "steering_refused", "prompt_result", "turn_settled"}, *trace2)

	// Act: run a native compaction command returning usage in its session/prompt result.
	compactPayload := `{"stopReason":"end_turn","usage":{"inputTokens":40,"outputTokens":10,"totalTokens":50}}`
	_, err = st.Compact(
		t.Context(),
		func(_ context.Context, _ string, _ any) (jsontext.Value, error) {
			return jsontext.Value(compactPayload), nil
		},
		"s1",
		"/compact",
		submission.StandardClassify,
	)
	require.NoError(t, err)

	// Assert native compaction also invokes OnPromptResult with finalizePending=true.
	require.Equal(t, observedResult{
		raw:             compactPayload,
		finalizePending: true,
	}, (*results)[len(*results)-1])
}
