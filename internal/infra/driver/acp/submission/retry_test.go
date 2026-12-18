//go:build !integration

package submission_test

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/submission"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestInTurnRetryLifecycleAndSteeringDuringBackoff verifies retry planning, replay/continue, cancel, and steering.
func TestInTurnRetryLifecycleAndSteeringDuringBackoff(t *testing.T) {
	t.Parallel()

	newPendingRetryState := func(
		epoch uint64, supportsSteering bool, buf *bytes.Buffer, emitted *[]executionuc.DriverEvent,
	) submission.State {
		var nextID int64
		return submission.State{
			Epoch:            epoch,
			SupportsSteering: supportsSteering,
			Instructions:     "",
			NativePrompt:     true,
			FirstPromptSent:  true,
			Coalescer:        updates.NewCoalescer(nil, nil, nil),
			Classify:         submission.StandardClassify,
			PlanRetry: func(submission.TurnRetryRequest) submission.TurnRetryDecision {
				return submission.TurnRetryDecision{
					Retry:      true,
					Delay:      5 * time.Second,
					Prompt:     "",
					Diagnostic: "retry",
				}
			},
			BeforeTurn: nil,
			NextID:     func() int64 { nextID++; return nextID },
			Write:      buf,
			Emit: func(_ context.Context, ev executionuc.DriverEvent) error {
				*emitted = append(*emitted, ev)
				return nil
			},
		}
	}

	t.Run("retries original prompt before progress and continuation prompt after progress", func(t *testing.T) {
		t.Parallel()

		// Arrange a submission state with fallback instructions and a two-retry planner.
		var buf bytes.Buffer
		var emitted []executionuc.DriverEvent
		var requests []submission.TurnRetryRequest
		var nextID int64
		beforeTurns := 0
		st := submission.State{
			Epoch:            4,
			SupportsSteering: true,
			Instructions:     "stay focused",
			NativePrompt:     false,
			FirstPromptSent:  false,
			Coalescer:        updates.NewCoalescer(nil, nil, nil),
			Classify:         submission.StandardClassify,
			PlanRetry: func(req submission.TurnRetryRequest) submission.TurnRetryDecision {
				requests = append(requests, req)
				prompt := ""
				if req.HasProgress {
					prompt = "Continue from where you stopped."
				}
				return submission.TurnRetryDecision{
					Retry:      req.Attempt <= 2,
					Delay:      5 * time.Second,
					Prompt:     prompt,
					Diagnostic: "retry scheduled",
				}
			},
			BeforeTurn: func() { beforeTurns++ },
			NextID:     func() int64 { nextID++; return nextID },
			Write:      &buf,
			Emit: func(_ context.Context, ev executionuc.DriverEvent) error {
				emitted = append(emitted, ev)
				return nil
			},
		}

		// Act: submit initial prompt (id=1), observe thinking-only output, fail, and dispatch retry 1 (id=2).
		require.NoError(t, st.Submit(t.Context(), "s1", executionuc.Input{
			Text:    "initial task",
			Context: "",
		}, false))
		st.NoteOutputs([]execution.Progress{{
			Kind:    execution.Thinking,
			Text:    "planning...",
			Tool:    "",
			ToolID:  "",
			Subject: "",
			Args:    nil,
			Failed:  false,
		}})
		buf.Reset()
		handled, retry1, err := st.HandleResponse(t.Context(), framing.Envelope{
			Version: framing.RPCVersion,
			ID:      jsontext.Value("1"),
			Method:  "",
			Params:  nil,
			Result:  nil,
			Error:   jsontext.Value(`{"code":-32000,"message":"transient"}`),
		})
		require.NoError(t, err)
		require.True(t, handled)
		require.True(t, retry1.Retry)
		require.True(t, st.Active())
		require.False(t, st.InFlight())
		require.True(t, st.RetryPending())
		require.NoError(t, st.DispatchRetry(t.Context(), "s1", retry1.Prompt))

		// Assert thinking-only output did not mark concrete progress and retry 1 re-sent original blocks.
		require.Equal(t, 2, beforeTurns)
		require.True(t, st.InFlight())
		require.False(t, st.RetryPending())
		require.Contains(t, buf.String(), "stay focused")
		require.Contains(t, buf.String(), "initial task")
		require.False(t, requests[0].HasProgress)

		// Act: observe concrete tool progress during attempt 2, fail again, dispatch retry 2 (id=3), then succeed.
		st.NoteOutputs([]execution.Progress{{
			Kind:    execution.ToolCall,
			Text:    "",
			Tool:    "read_file",
			ToolID:  "tc-1",
			Subject: "a.go",
			Args:    nil,
			Failed:  false,
		}})
		buf.Reset()
		handled, retry2, err := st.HandleResponse(t.Context(), framing.Envelope{
			Version: framing.RPCVersion,
			ID:      jsontext.Value("2"),
			Method:  "",
			Params:  nil,
			Result:  nil,
			Error:   jsontext.Value(`{"code":-32000,"message":"transient again"}`),
		})
		require.NoError(t, err)
		require.True(t, handled)
		require.True(t, retry2.Retry)
		require.True(t, requests[1].HasProgress)
		require.NoError(t, st.DispatchRetry(t.Context(), "s1", retry2.Prompt))
		require.Contains(t, buf.String(), "Continue from where you stopped.")
		require.NotContains(t, buf.String(), "initial task")

		handled, retry3, err := st.HandleResponse(t.Context(), framing.Envelope{
			Version: framing.RPCVersion,
			ID:      jsontext.Value("3"),
			Method:  "",
			Params:  nil,
			Result:  jsontext.Value(`{"stopReason":"end_turn"}`),
			Error:   nil,
		})
		require.NoError(t, err)
		require.True(t, handled)
		require.False(t, retry3.Retry)
		require.False(t, st.Active())
		require.Equal(t, executionuc.TurnSettled, emitted[len(emitted)-1].Kind)
		require.NoError(t, emitted[len(emitted)-1].Result.MustGet().Failure)
	})

	t.Run("cancels pending retry cleanly as stopped", func(t *testing.T) {
		t.Parallel()

		// Arrange a turn paused in RetryPending state.
		var buf bytes.Buffer
		var emitted []executionuc.DriverEvent
		st := newPendingRetryState(5, false, &buf, &emitted)
		require.NoError(t, st.Submit(t.Context(), "s1", executionuc.Input{
			Text:    "task",
			Context: "",
		}, false))
		_, retry, err := st.HandleResponse(t.Context(), framing.Envelope{
			Version: framing.RPCVersion,
			ID:      jsontext.Value("1"),
			Method:  "",
			Params:  nil,
			Result:  nil,
			Error:   jsontext.Value(`{"code":-32000,"message":"transient"}`),
		})
		require.NoError(t, err)
		require.True(t, retry.Retry)

		// Act: refuse steer when steering is unsupported (keeping retry pending), then cancel pending retry.
		steerErr := st.Submit(t.Context(), "s1", executionuc.Input{
			Text:    "steer",
			Context: "",
		}, false)
		require.Error(t, steerErr)
		require.True(t, st.RetryPending())
		require.NoError(t, st.CancelPendingRetry(t.Context()))

		// Assert turn settled as Stopped without error.
		require.False(t, st.Active())
		require.False(t, st.RetryPending())
		last := emitted[len(emitted)-1]
		require.Equal(t, executionuc.TurnSettled, last.Kind)
		require.True(t, last.Result.MustGet().Stopped)
		require.NoError(t, last.Result.MustGet().Failure)
	})

	t.Run("steering during retry backoff replaces pending retry immediately", func(t *testing.T) {
		t.Parallel()

		// Arrange a steering-capable state paused in RetryPending state.
		var buf bytes.Buffer
		var emitted []executionuc.DriverEvent
		st := newPendingRetryState(6, true, &buf, &emitted)
		require.NoError(t, st.Submit(t.Context(), "s1", executionuc.Input{
			Text:    "task",
			Context: "",
		}, false))
		_, retry, err := st.HandleResponse(t.Context(), framing.Envelope{
			Version: framing.RPCVersion,
			ID:      jsontext.Value("1"),
			Method:  "",
			Params:  nil,
			Result:  nil,
			Error:   jsontext.Value(`{"code":-32000,"message":"transient"}`),
		})
		require.NoError(t, err)
		require.True(t, retry.Retry)
		buf.Reset()

		// Act: submit a steering prompt while retry backoff is pending.
		require.NoError(t, st.Submit(t.Context(), "s1", executionuc.Input{
			Text:    "new direction",
			Context: "",
		}, false))

		// Assert pending retry cleared, steer dispatched, and InputSent -> SteeringQueued -> SteeringDelivered emitted.
		require.False(t, st.RetryPending())
		require.True(t, st.InFlight())
		require.Contains(t, buf.String(), "new direction")
		n := len(emitted)
		require.Equal(t, []executionuc.DriverEventKind{
			executionuc.InputSent,
			executionuc.SteeringQueued,
			executionuc.SteeringDelivered,
		}, []executionuc.DriverEventKind{emitted[n-3].Kind, emitted[n-2].Kind, emitted[n-1].Kind})
	})

	t.Run("queued steer skips retry planner and diagnostic emit failure leaves state consistent", func(t *testing.T) {
		t.Parallel()

		// Arrange an active turn with an already-queued concurrent steer.
		var buf bytes.Buffer
		var nextID int64
		plannerCalls := 0
		st := submission.State{
			Epoch:            7,
			SupportsSteering: true,
			Instructions:     "",
			NativePrompt:     true,
			FirstPromptSent:  true,
			Coalescer:        updates.NewCoalescer(nil, nil, nil),
			Classify:         submission.StandardClassify,
			PlanRetry: func(submission.TurnRetryRequest) submission.TurnRetryDecision {
				plannerCalls++
				return submission.TurnRetryDecision{
					Retry:      true,
					Delay:      time.Second,
					Prompt:     "",
					Diagnostic: "retry diag",
				}
			},
			BeforeTurn: nil,
			NextID:     func() int64 { nextID++; return nextID },
			Write:      &buf,
			Emit:       func(context.Context, executionuc.DriverEvent) error { return nil },
		}
		require.NoError(t, st.Submit(t.Context(), "s1", executionuc.Input{
			Text:    "turn1",
			Context: "",
		}, false))
		require.NoError(t, st.Submit(t.Context(), "s1", executionuc.Input{
			Text:    "steer2",
			Context: "",
		}, false))

		// Act: active turn (id=1) fails while steer (id=2) is queued.
		handled, retry, err := st.HandleResponse(t.Context(), framing.Envelope{
			Version: framing.RPCVersion,
			ID:      jsontext.Value("1"),
			Method:  "",
			Params:  nil,
			Result:  nil,
			Error:   jsontext.Value(`{"code":-32000,"message":"transient"}`),
		})

		// Assert retry planner was skipped and turn settled immediately.
		require.NoError(t, err)
		require.True(t, handled)
		require.False(t, retry.Retry)
		require.Equal(t, 0, plannerCalls)
		require.False(t, st.Active())

		// Arrange a turn whose retry diagnostic emit fails.
		sentinel := errors.New("emit canceled")
		st.Emit = func(_ context.Context, ev executionuc.DriverEvent) error {
			if ev.Kind == executionuc.Output {
				return sentinel
			}
			return nil
		}
		require.NoError(t, st.Submit(t.Context(), "s1", executionuc.Input{
			Text:    "turn2",
			Context: "",
		}, false))

		// Act: HandleResponse fails while emitting retry diagnostic.
		handled, retry, err = st.HandleResponse(t.Context(), framing.Envelope{
			Version: framing.RPCVersion,
			ID:      jsontext.Value("3"),
			Method:  "",
			Params:  nil,
			Result:  nil,
			Error:   jsontext.Value(`{"code":-32000,"message":"transient"}`),
		})

		// Assert error propagated and RetryPending stayed false.
		require.ErrorIs(t, err, sentinel)
		require.True(t, handled)
		require.False(t, retry.Retry)
		require.False(t, st.RetryPending())
	})
}
