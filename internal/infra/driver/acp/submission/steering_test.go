//go:build !integration

package submission_test

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/submission"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// newDelegatedSteerTestState builds a delegated submission State wired to in-memory buffers for dual-RPC tests.
func newDelegatedSteerTestState(
	out *bytes.Buffer, emitted *[]executionuc.DriverEvent,
) (submission.State, *updates.Coalescer) {
	var nextID int64
	coalescer := updates.NewCoalescer(nil, nil, nil)
	st := submission.State{
		Epoch:            5,
		Managed:          false,
		SupportsSteering: true,
		Instructions:     "",
		NativePrompt:     true,
		FirstPromptSent:  true,
		Coalescer:        coalescer,
		Classify:         submission.StandardClassify,
		PlanRetry:        nil,
		BeforeTurn:       nil,
		NextID:           func() int64 { nextID++; return nextID },
		Write:            out,
		Emit: func(_ context.Context, ev executionuc.DriverEvent) error {
			*emitted = append(*emitted, ev)
			return nil
		},
	}
	return st, coalescer
}

// delegatedInput constructs a plain delegated prompt input for attemptID and text.
func delegatedInput(attemptID int64, text string) executionuc.Input {
	return executionuc.Input{
		Trailing:  nil,
		Images:    nil,
		AttemptID: attemptID,
		Text:      text,
		Context:   "",
	}
}

// promptResultEnvelope builds a JSON-RPC session/prompt result envelope with stopReason.
func promptResultEnvelope(id, stopReason string) framing.Envelope {
	return framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value(id),
		Method:  "",
		Params:  nil,
		Result:  jsontext.Value(`{"stopReason":"` + stopReason + `"}`),
		Error:   nil,
	}
}

// promptErrorEnvelope builds a JSON-RPC session/prompt error envelope with message.
func promptErrorEnvelope(id, message string) framing.Envelope {
	return framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value(id),
		Method:  "",
		Params:  nil,
		Result:  nil,
		Error:   jsontext.Value(`{"code":-32000,"message":"` + message + `"}`),
	}
}

// feedSessionUpdate routes one session/update frame through coalescer, mirroring protocol.dispatchNotification.
func feedSessionUpdate(
	t *testing.T, coalescer *updates.Coalescer, st *submission.State, raw string,
	emitted *[]executionuc.DriverEvent,
) {
	t.Helper()
	ev := coalescer.Handle(jsontext.Value(raw), st.InFlight())
	st.NoteOutputs(ev.Outputs, ev.PriorTurns)
	for i := range ev.Outputs {
		outEv := executionuc.NewOutputEvent(st.Epoch, ev.Outputs[i])
		outEv.PriorTurns = ev.PriorTurn(i)
		*emitted = append(*emitted, outEv)
	}
	if ev.StepBoundary {
		require.NoError(t, st.HandleStepBoundary(t.Context()))
	}
}

// emitTextChunk feeds one agent_message_chunk through coalescer and forwards flushed outputs into emitted.
func emitTextChunk(
	t *testing.T, coalescer *updates.Coalescer, st *submission.State, text string,
	emitted *[]executionuc.DriverEvent,
) {
	t.Helper()
	feedSessionUpdate(
		t, coalescer, st,
		`{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"`+
			text+`"}}}`,
		emitted,
	)
}

// emitUsageBoundary feeds one usage_update through coalescer, forwarding outputs and StepBoundary into st.
func emitUsageBoundary(
	t *testing.T, coalescer *updates.Coalescer, st *submission.State, emitted *[]executionuc.DriverEvent,
) {
	t.Helper()
	feedSessionUpdate(t, coalescer, st, `{"sessionId":"s1","update":{"sessionUpdate":"usage_update"}}`, emitted)
}

// TestDelegatedSteeringAgyTimings covers all three live agy 1.6.4 timing patterns, tool continuity,
// non-stop cancellation, consecutive steers, and post-promotion verification retry.
func TestDelegatedSteeringAgyTimings(t *testing.T) {
	t.Parallel()

	t.Run("early end_turn before any text preserves late Turn 1 chunks and marker", func(t *testing.T) {
		t.Parallel()

		// Arrange an active turn with no text yet when steering arrives (ISS.49 live case 1).
		var out bytes.Buffer
		var emitted []executionuc.DriverEvent
		beforeTurnCalls := 0
		st, coalescer := newDelegatedSteerTestState(&out, &emitted)
		st.BeforeTurn = func() { beforeTurnCalls++ }
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(71, "turn1"), false))
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(82, "steer"), false))

		// Act: Turn 1 returns end_turn before text, then late chunks, usage_update, marker, and Turn 2 end_turn arrive.
		handled, _, err := st.HandleResponse(t.Context(), promptResultEnvelope("1", submission.StopReasonEndTurn))
		require.NoError(t, err)
		require.True(t, handled)
		require.True(t, st.Active())
		require.Equal(t, 1, beforeTurnCalls, "delegated promotion must not advance log offset past steer dispatch")

		emitTextChunk(t, coalescer, &st, "late-turn1", &emitted)
		emitUsageBoundary(t, coalescer, &st, &emitted)
		emitTextChunk(t, coalescer, &st, "MARKER-1", &emitted)
		_, _, err = st.HandleResponse(t.Context(), promptResultEnvelope("2", submission.StopReasonEndTurn))
		require.NoError(t, err)

		// Assert SteeringDelivered fired once and final response kept late chunks plus marker.
		require.False(t, st.Active())
		delivered := 0
		for _, ev := range emitted {
			if ev.Kind == executionuc.SteeringDelivered {
				delivered++
				require.Equal(t, int64(82), ev.AttemptID)
			}
		}
		require.Equal(t, 1, delivered)
		require.Equal(t, "late-turn1\nMARKER-1", emitted[len(emitted)-1].Result.MustGet().Response)
	})

	t.Run("early end_turn mid-stream flushes turn 1 chunk and preserves late chunks plus marker", func(t *testing.T) {
		t.Parallel()

		// Arrange an active turn that streamed chunk 1 before steering arrived (ISS.49 live case 2).
		var out bytes.Buffer
		var emitted []executionuc.DriverEvent
		st, coalescer := newDelegatedSteerTestState(&out, &emitted)
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(71, "turn1"), false))
		emitTextChunk(t, coalescer, &st, "chunk1 ", &emitted)
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(82, "steer"), false))

		// Act: Turn 1 returns end_turn, Turn 2 requests permission, then late chunks, usage_update, and marker arrive.
		handled, _, err := st.HandleResponse(t.Context(), promptResultEnvelope("1", submission.StopReasonEndTurn))
		require.NoError(t, err)
		require.True(t, handled)
		require.True(t, st.Active())
		require.NoError(t, st.AuthorizePermission(t.Context()))

		emitTextChunk(t, coalescer, &st, "chunk2", &emitted)
		emitUsageBoundary(t, coalescer, &st, &emitted)
		emitTextChunk(t, coalescer, &st, "MARKER", &emitted)
		_, _, err = st.HandleResponse(t.Context(), promptResultEnvelope("2", submission.StopReasonEndTurn))
		require.NoError(t, err)

		// Assert chunk1 flushed before SteeringDelivered, permission used attempt 82, and response kept chunk2+MARKER.
		require.False(t, st.Active())
		chunk1Idx, deliveredIdx, permIdx := -1, -1, -1
		for i, ev := range emitted {
			if ev.Kind == executionuc.Output && ev.Progress.IsPresent() && ev.Progress.MustGet().Text == "chunk1 " {
				chunk1Idx = i
			} else if ev.Kind == executionuc.SteeringDelivered {
				deliveredIdx = i
				require.Equal(t, int64(82), ev.AttemptID)
			} else if ev.Kind == executionuc.TurnEffect {
				permIdx = i
				require.Equal(t, int64(82), ev.AttemptID)
			}
		}
		require.GreaterOrEqual(t, chunk1Idx, 0)
		require.GreaterOrEqual(t, deliveredIdx, 0)
		require.GreaterOrEqual(t, permIdx, 0)
		require.Less(t, chunk1Idx, deliveredIdx)
		require.Greater(t, permIdx, deliveredIdx)
		require.Equal(t, "chunk2\nMARKER", emitted[len(emitted)-1].Result.MustGet().Response)
	})

	t.Run("steer after usage_update keeps marker arriving before next usage_update", func(t *testing.T) {
		t.Parallel()

		// Arrange Turn 1 completing its text and usage_update right before steering arrives (ISS.49 live case 3).
		var out bytes.Buffer
		var emitted []executionuc.DriverEvent
		st, coalescer := newDelegatedSteerTestState(&out, &emitted)
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(71, "turn1"), false))
		emitTextChunk(t, coalescer, &st, "turn1-text", &emitted)
		emitUsageBoundary(t, coalescer, &st, &emitted)
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(82, "steer"), false))

		// Act: Turn 1 returns end_turn, marker arrives before the next usage_update, then Turn 2 returns end_turn.
		_, _, err := st.HandleResponse(t.Context(), promptResultEnvelope("1", submission.StopReasonEndTurn))
		require.NoError(t, err)
		emitTextChunk(t, coalescer, &st, "MARKER-3", &emitted)
		emitUsageBoundary(t, coalescer, &st, &emitted)
		_, _, err = st.HandleResponse(t.Context(), promptResultEnvelope("2", submission.StopReasonEndTurn))
		require.NoError(t, err)

		// Assert Turn 2 settled cleanly with MARKER-3 and without Turn 1 text.
		require.False(t, st.Active())
		last := emitted[len(emitted)-1]
		require.Equal(t, executionuc.TurnSettled, last.Kind)
		require.Equal(t, "MARKER-3", last.Result.MustGet().Response)
	})

	t.Run(
		"inherited tool result keeps PriorTurns without marking Turn 2 progress and survives retry",
		func(t *testing.T) {
			t.Parallel()

			// Arrange Turn 1 with two unfinished tools, promoted to Turn 2 with a progress-sensitive retry planner.
			var out bytes.Buffer
			var emitted []executionuc.DriverEvent
			var seenHasProgress []bool
			st, coalescer := newDelegatedSteerTestState(&out, &emitted)
			st.PlanRetry = func(req submission.TurnRetryRequest) submission.TurnRetryDecision {
				seenHasProgress = append(seenHasProgress, req.HasProgress)
				prompt := ""
				if req.HasProgress {
					prompt = "Continue"
				}
				return submission.TurnRetryDecision{
					Retry:      true,
					Delay:      time.Millisecond,
					Prompt:     prompt,
					Diagnostic: "retrying",
				}
			}
			require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(71, "turn1"), false))
			feedSessionUpdate(
				t, coalescer, &st,
				`{"sessionId":"s1","update":{"sessionUpdate":"tool_call",`+
					`"toolCallId":"tc-before-retry","title":"bash","status":"in_progress"}}`,
				&emitted,
			)
			feedSessionUpdate(
				t, coalescer, &st,
				`{"sessionId":"s1","update":{"sessionUpdate":"tool_call",`+
					`"toolCallId":"tc-after-retry","title":"grep","status":"in_progress"}}`,
				&emitted,
			)
			require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(82, "steer-orig"), false))
			_, _, err := st.HandleResponse(t.Context(), promptResultEnvelope("1", submission.StopReasonEndTurn))
			require.NoError(t, err)

			// Act: tc-before-retry finishes after promotion (under Turn 1), then Turn 2 fails transiently with no Turn 2 output.
			feedSessionUpdate(
				t, coalescer, &st,
				`{"sessionId":"s1","update":{"sessionUpdate":"tool_call_update",`+
					`"toolCallId":"tc-before-retry","status":"completed","rawOutput":"done-1"}}`,
				&emitted,
			)
			_, retry, err := st.HandleResponse(t.Context(), promptErrorEnvelope("2", "transient"))
			require.NoError(t, err)
			require.True(t, retry.Retry)
			require.Empty(t, retry.Prompt, "prior-turn tool result must not mark Turn 2 progress")
			require.Equal(t, []bool{false}, seenHasProgress)

			// Act: dispatch Turn 2 retry (replaying steer-orig), then finish tc-after-retry and settle Turn 2.
			out.Reset()
			require.NoError(t, st.DispatchRetry(t.Context(), "s1", retry.Prompt))
			require.Contains(t, out.String(), `"text":"steer-orig"`)
			feedSessionUpdate(
				t, coalescer, &st,
				`{"sessionId":"s1","update":{"sessionUpdate":"tool_call_update",`+
					`"toolCallId":"tc-after-retry","status":"completed","rawOutput":"done-2"}}`,
				&emitted,
			)
			emitTextChunk(t, coalescer, &st, "turn2-done", &emitted)
			_, _, err = st.HandleResponse(t.Context(), promptResultEnvelope("3", submission.StopReasonEndTurn))
			require.NoError(t, err)

			// Assert both inherited tool results carried PriorTurns=1 and Turn 2 settled cleanly.
			results := make(map[string]int64)
			for _, ev := range emitted {
				if ev.Kind == executionuc.Output && ev.Progress.IsPresent() &&
					ev.Progress.MustGet().Kind == execution.ToolResult {
					results[ev.Progress.MustGet().ToolID] = ev.PriorTurns
				}
			}
			require.Equal(t, map[string]int64{"tc-before-retry": 1, "tc-after-retry": 1}, results)
			require.Equal(t, "turn2-done", emitted[len(emitted)-1].Result.MustGet().Response)
		},
	)

	t.Run("turn 1 canceled without stop promotes steer and settles turn 2", func(t *testing.T) {
		t.Parallel()

		// Arrange an active turn with a queued steer and no cancellation drain.
		var out bytes.Buffer
		var emitted []executionuc.DriverEvent
		st, coalescer := newDelegatedSteerTestState(&out, &emitted)
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(71, "turn1"), false))
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(82, "steer"), false))

		// Act: Turn 1 returns canceled (peer preempted it for steer), Turn 2 answers and finishes.
		_, _, err := st.HandleResponse(t.Context(), promptResultEnvelope("1", submission.StopReasonCancelled))
		require.NoError(t, err)
		require.True(t, st.Active())
		require.NoError(t, st.AuthorizePermission(t.Context()))
		emitTextChunk(t, coalescer, &st, "preempted-answer", &emitted)
		_, _, err = st.HandleResponse(t.Context(), promptResultEnvelope("2", submission.StopReasonEndTurn))
		require.NoError(t, err)

		// Assert SteeringDelivered fired for attempt 82 before TurnSettled.
		require.False(t, st.Active())
		deliveredIdx, permIdx := -1, -1
		for i, ev := range emitted {
			if ev.Kind == executionuc.SteeringDelivered {
				deliveredIdx = i
				require.Equal(t, int64(82), ev.AttemptID)
			} else if ev.Kind == executionuc.TurnEffect {
				permIdx = i
				require.Equal(t, int64(82), ev.AttemptID)
			}
		}
		require.GreaterOrEqual(t, deliveredIdx, 0)
		require.Greater(t, permIdx, deliveredIdx)
		last := emitted[len(emitted)-1]
		require.Equal(t, executionuc.TurnSettled, last.Kind)
		require.Equal(t, "preempted-answer", last.Result.MustGet().Response)
	})

	t.Run("consecutive delegated steers promote across turns 1, 2, and 3", func(t *testing.T) {
		t.Parallel()

		// Arrange Turn 1 followed by steer Turn 2, promoted on Turn 1 end_turn, then steer Turn 3.
		var out bytes.Buffer
		var emitted []executionuc.DriverEvent
		st, coalescer := newDelegatedSteerTestState(&out, &emitted)
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(71, "turn1"), false))
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(82, "steer2"), false))

		// Act: Turn 1 returns end_turn promoting Turn 2, then Turn 3 steers Turn 2 and settles cleanly.
		_, _, err := st.HandleResponse(t.Context(), promptResultEnvelope("1", submission.StopReasonEndTurn))
		require.NoError(t, err)
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(93, "steer3"), false))
		_, _, err = st.HandleResponse(t.Context(), promptResultEnvelope("2", submission.StopReasonEndTurn))
		require.NoError(t, err)
		emitTextChunk(t, coalescer, &st, "turn3-answer", &emitted)
		_, _, err = st.HandleResponse(t.Context(), promptResultEnvelope("3", submission.StopReasonEndTurn))
		require.NoError(t, err)

		// Assert both steers emitted SteeringDelivered in order and Turn 3 settled cleanly.
		require.False(t, st.Active())
		var deliveredAttempts []int64
		for _, ev := range emitted {
			if ev.Kind == executionuc.SteeringDelivered {
				deliveredAttempts = append(deliveredAttempts, ev.AttemptID)
			}
		}
		require.Equal(t, []int64{82, 93}, deliveredAttempts)
		require.Equal(t, "turn3-answer", emitted[len(emitted)-1].Result.MustGet().Response)
	})

	t.Run("promoted steer retry after current-turn progress dispatches continuation", func(t *testing.T) {
		t.Parallel()

		// Arrange a promoted steer whose retry planner switches to continuation after Turn 2 progress.
		var out bytes.Buffer
		var emitted []executionuc.DriverEvent
		st, coalescer := newDelegatedSteerTestState(&out, &emitted)
		st.PlanRetry = func(req submission.TurnRetryRequest) submission.TurnRetryDecision {
			prompt := ""
			if req.HasProgress {
				prompt = "Continue"
			}
			return submission.TurnRetryDecision{
				Retry:      true,
				Delay:      time.Millisecond,
				Prompt:     prompt,
				Diagnostic: "retrying",
			}
		}
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(71, "turn1"), false))
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(82, "steer2"), false))
		_, _, err := st.HandleResponse(t.Context(), promptResultEnvelope("1", submission.StopReasonEndTurn))
		require.NoError(t, err)

		// Act: Turn 2 emits current-turn text progress and then fails transiently.
		emitTextChunk(t, coalescer, &st, "progress", &emitted)
		emitUsageBoundary(t, coalescer, &st, &emitted)
		_, retry, err := st.HandleResponse(t.Context(), promptErrorEnvelope("2", "transient"))
		require.NoError(t, err)
		require.True(t, retry.Retry)
		require.Equal(t, "Continue", retry.Prompt)
		require.NoError(t, st.DispatchRetry(t.Context(), "s1", retry.Prompt))

		// Assert RetryInput targeted attempt 82 and wrote the continuation prompt.
		require.Equal(t, executionuc.RetryInput, emitted[len(emitted)-1].Kind)
		require.Equal(t, int64(82), emitted[len(emitted)-1].AttemptID)
		require.Contains(t, out.String(), `"text":"Continue"`)
	})
}
