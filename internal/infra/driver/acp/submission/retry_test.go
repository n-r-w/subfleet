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

	transient := func(id string) framing.Envelope {
		return framing.Envelope{
			Version: framing.RPCVersion,
			ID:      jsontext.Value(id),
			Method:  "",
			Params:  nil,
			Result:  nil,
			Error:   jsontext.Value(`{"code":-32000,"message":"transient"}`),
		}
	}
	newPendingRetryState := func(
		epoch uint64, supportsSteering bool, buf *bytes.Buffer, emitted *[]executionuc.DriverEvent,
	) submission.State {
		var nextID int64
		return submission.State{
			Epoch:            epoch,
			Managed:          false,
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
			BeforeTurn:     nil,
			CloseOpenBlock: nil,
			NextID:         func() int64 { nextID++; return nextID },
			Write:          buf,
			Emit: func(_ context.Context, ev executionuc.DriverEvent) error {
				*emitted = append(*emitted, ev)
				return nil
			},
			OnPromptResult: nil,
		}
	}

	for _, tc := range []struct {
		name       string
		refreshErr error
	}{
		{"acknowledged", nil},
		{"stopping", executionuc.ErrStaleHandle},
		{"storage fault", errors.New("storage fault")},
		{"canceled", context.Canceled},
	} {
		t.Run("silent managed failure/"+tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange an eligible managed failure with no observed progress.
			var buf bytes.Buffer
			var emitted []executionuc.DriverEvent
			st := newPendingRetryState(2, false, &buf, &emitted)
			st.Managed = true
			st.BeforeTurn = func() {}
			require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
				AttemptID: 7,
				Text:      "task",
				Context:   "",
				Frozen:    "",
				Images:    nil,
				Trailing:  nil,
			}, false))
			emitted = nil
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			st.Emit = func(_ context.Context, ev executionuc.DriverEvent) error {
				emitted = append(emitted, ev)
				if ev.Kind == executionuc.RefreshEvidence {
					if errors.Is(tc.refreshErr, context.Canceled) {
						cancel()
					}
					return tc.refreshErr
				}
				return nil
			}
			// Act on the failed prompt response.
			handled, retry, err := st.HandleResponse(ctx, transient("1"))
			if errors.Is(tc.refreshErr, context.Canceled) {
				require.ErrorIs(t, err, context.Canceled)
				return
			}
			// Assert the evidence barrier precedes settlement and never schedules a replay.
			require.NoError(t, err)
			require.True(t, handled)
			require.False(t, retry.Retry)
			require.False(t, st.RetryPending())
			require.False(t, st.Active())
			require.GreaterOrEqual(t, len(emitted), 2)
			refresh := emitted[len(emitted)-2]
			require.Equal(t, executionuc.RefreshEvidence, refresh.Kind)
			require.EqualValues(t, 7, refresh.AttemptID)
			require.Equal(t, executionuc.TurnSettled, emitted[len(emitted)-1].Kind)
		})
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
			Managed:          false,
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
			BeforeTurn:     func() { beforeTurns++ },
			CloseOpenBlock: nil,
			NextID:         func() int64 { nextID++; return nextID },
			Write:          &buf,
			Emit: func(_ context.Context, ev executionuc.DriverEvent) error {
				emitted = append(emitted, ev)
				return nil
			},
			OnPromptResult: nil,
		}

		// Act: submit initial prompt (id=1), observe thinking-only output, fail, and dispatch retry 1 (id=2).
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
			Trailing:  nil,
			Images:    nil,
			AttemptID: 71,
			Text:      "initial task",
			Frozen:    "",
			Context:   "",
		}, false))
		st.NoteOutputs([]execution.Progress{{
			NestedTools: nil,
			Background:  false,
			Kind:        execution.Thinking,
			ToolServer:  "",
			ToolOutput:  "",
			Text:        "planning...",
			Tool:        "",
			ToolID:      "",
			Subject:     "",
			Args:        nil,
			Failed:      false,
		}}, nil)
		buf.Reset()
		handled, retry1, err := st.HandleResponse(t.Context(), transient("1"))
		require.NoError(t, err)
		require.True(t, handled)
		require.True(t, retry1.Retry)
		require.True(t, st.Active())
		require.False(t, st.InFlight())
		require.True(t, st.RetryPending())
		require.NoError(t, st.DispatchRetry(t.Context(), "s1", retry1.Prompt))

		// Assert thinking-only output did not mark concrete progress and retry 1 re-sent original blocks.
		require.Equal(t, 2, beforeTurns)
		require.Equal(t, executionuc.RetryInput, emitted[len(emitted)-1].Kind)
		require.Equal(t, int64(71), emitted[len(emitted)-1].AttemptID)
		require.Equal(t, 1, bytes.Count(buf.Bytes(), []byte{'\n'}))
		require.True(t, st.InFlight())
		require.False(t, st.RetryPending())
		require.Contains(t, buf.String(), "stay focused")
		require.Contains(t, buf.String(), "initial task")
		require.False(t, requests[0].HasProgress)

		// Act: observe concrete tool progress during attempt 2, fail again, dispatch retry 2 (id=3), then succeed.
		st.NoteOutputs([]execution.Progress{{
			NestedTools: nil,
			Background:  false,
			Kind:        execution.ToolCall,
			ToolServer:  "",
			ToolOutput:  "",
			Text:        "",
			Tool:        "read_file",
			ToolID:      "tc-1",
			Subject:     "a.go",
			Args:        nil,
			Failed:      false,
		}}, nil)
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
		require.Equal(t, executionuc.RetryInput, emitted[len(emitted)-1].Kind)
		require.Equal(t, int64(71), emitted[len(emitted)-1].AttemptID)
		require.Equal(t, 1, bytes.Count(buf.Bytes(), []byte{'\n'}))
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

	t.Run("uncommitted acceptance cannot start a retry after a transient reply", func(t *testing.T) {
		t.Parallel()

		// Arrange an input that reaches the peer, but whose acceptance cannot commit.
		var buf bytes.Buffer
		var emitted []executionuc.DriverEvent
		st := newPendingRetryState(5, false, &buf, &emitted)
		st.Emit = func(_ context.Context, ev executionuc.DriverEvent) error {
			if ev.Kind == executionuc.TurnAccepted {
				return executionuc.ErrStaleHandle
			}
			return nil
		}
		input := executionuc.Input{
			Trailing:  nil,
			Images:    nil,
			AttemptID: 71,
			Text:      "task",
			Frozen:    "",
			Context:   "",
		}
		require.ErrorIs(t, st.Submit(t.Context(), t.Context(), "s1", input, false), executionuc.ErrStaleHandle)

		// Act: the peer requests a permission, then fails the native prompt.
		grantErr := st.AuthorizePermission(t.Context())
		_, retry, err := st.HandleResponse(t.Context(), transient("1"))

		// Assert neither a grant nor a retry was authorized for an unaccepted prompt.
		require.ErrorIs(t, grantErr, executionuc.ErrStaleHandle)
		require.NoError(t, err)
		require.False(t, retry.Retry)
		require.Equal(t, 1, bytes.Count(buf.Bytes(), []byte{'\n'}))
	})

	t.Run("cancels pending retry cleanly as stopped", func(t *testing.T) {
		t.Parallel()

		// Arrange a turn paused in RetryPending state.
		var buf bytes.Buffer
		var emitted []executionuc.DriverEvent
		st := newPendingRetryState(5, false, &buf, &emitted)
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
			Trailing:  nil,
			Images:    nil,
			AttemptID: 71,
			Text:      "task",
			Frozen:    "",
			Context:   "",
		}, false))
		_, retry, err := st.HandleResponse(t.Context(), transient("1"))
		require.NoError(t, err)
		require.True(t, retry.Retry)

		// Act: refuse steer when steering is unsupported (keeping retry pending), then cancel pending retry.
		steerErr := st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
			Trailing:  nil,
			Images:    nil,
			AttemptID: 82,
			Text:      "steer",
			Frozen:    "",
			Context:   "",
		}, false)
		require.Error(t, steerErr)
		require.True(t, st.RetryPending())
		require.Equal(t, executionuc.SubmissionRejected, emitted[len(emitted)-1].Kind)
		require.Equal(t, int64(82), emitted[len(emitted)-1].AttemptID)

		// Act: deny the original instruction's retry commit after refusing the successor.
		denied := errors.New("commit failed")
		st.Emit = func(_ context.Context, ev executionuc.DriverEvent) error {
			emitted = append(emitted, ev)
			if ev.Kind == executionuc.RetryInput {
				return denied
			}
			return nil
		}
		err = st.DispatchRetry(t.Context(), "s1", retry.Prompt)

		// Assert the old owner requested a fresh commit and Stop can still settle it without a second write.
		require.ErrorIs(t, err, denied)
		require.Equal(t, int64(71), emitted[len(emitted)-1].AttemptID)
		require.Equal(t, 1, bytes.Count(buf.Bytes(), []byte{'\n'}))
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
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
			Trailing:  nil,
			Images:    nil,
			AttemptID: 71,
			Text:      "task",
			Frozen:    "",
			Context:   "",
		}, false))
		_, retry, err := st.HandleResponse(t.Context(), transient("1"))
		require.NoError(t, err)
		require.True(t, retry.Retry)
		buf.Reset()

		// Act: Stop cancels submission after the queue commit, before either disposition ACK is read.
		submitCtx, stop := context.WithCancel(t.Context())
		defer stop()
		emit := st.Emit
		st.Emit = func(ctx context.Context, ev executionuc.DriverEvent) error {
			if ev.Kind == executionuc.SteeringQueued {
				stop()
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			return emit(ctx, ev)
		}
		require.NoError(t, st.Submit(t.Context(), submitCtx, "s1", executionuc.Input{
			Trailing:  nil,
			Images:    nil,
			AttemptID: 82,
			Text:      "new direction",
			Frozen:    "",
			Context:   "",
		}, false))
		st.Emit = emit

		// Assert pending retry cleared, steer dispatched, and InputSent -> SteeringQueued -> SteeringDelivered emitted.
		require.False(t, st.RetryPending())
		require.True(t, st.InFlight())
		require.Contains(t, buf.String(), "new direction")
		n := len(emitted)
		for _, ev := range emitted[n-3:] {
			require.Equal(t, int64(82), ev.AttemptID)
		}
		require.Equal(t, []executionuc.DriverEventKind{
			executionuc.InputSent,
			executionuc.SteeringQueued,
			executionuc.SteeringDelivered,
		}, []executionuc.DriverEventKind{emitted[n-3].Kind, emitted[n-2].Kind, emitted[n-1].Kind})

		// Act: expire the obsolete timer, then retry the delivered steering prompt after a new failure.
		require.NoError(t, st.DispatchRetry(t.Context(), "s1", "obsolete"))
		_, retry, err = st.HandleResponse(t.Context(), transient("2"))
		require.NoError(t, err)
		require.True(t, retry.Retry)
		require.NoError(t, st.DispatchRetry(t.Context(), "s1", retry.Prompt))

		// Assert only the new direction was sent twice since the reset.
		require.Equal(t, executionuc.RetryInput, emitted[len(emitted)-1].Kind)
		require.Equal(t, int64(82), emitted[len(emitted)-1].AttemptID)
		require.Equal(t, 2, bytes.Count(buf.Bytes(), []byte{'\n'}))
		require.Equal(t, 2, bytes.Count(buf.Bytes(), []byte("new direction")))

		// Arrange another transient reply, then retire the handle between steering dispatch and delivery.
		_, retry, err = st.HandleResponse(t.Context(), transient("3"))
		require.NoError(t, err)
		require.True(t, retry.Retry)
		st.Emit = func(_ context.Context, ev executionuc.DriverEvent) error {
			if ev.Kind == executionuc.SteeringDelivered {
				return executionuc.ErrStaleHandle
			}
			return nil
		}

		// Act: the actor denies delivery after the native steering write; fire the prior timer.
		err = st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
			Trailing:  nil,
			Images:    nil,
			AttemptID: 93,
			Text:      "last",
			Frozen:    "",
			Context:   "",
		}, false)
		require.ErrorIs(t, err, executionuc.ErrStaleHandle)
		require.NoError(t, st.DispatchRetry(t.Context(), "s1", retry.Prompt))

		// Assert the native request still needs draining, but no stale replay or permission is possible.
		require.Equal(t, 3, bytes.Count(buf.Bytes(), []byte{'\n'}))
		require.True(t, st.InFlight())
		require.ErrorIs(t, st.AuthorizePermission(t.Context()), executionuc.ErrStaleHandle)
	})

	t.Run("queued steer skips retry planner and diagnostic emit failure leaves state consistent", func(t *testing.T) {
		t.Parallel()

		// Arrange an active turn with an already-queued concurrent steer.
		var buf bytes.Buffer
		var nextID int64
		plannerCalls := 0
		st := submission.State{
			Epoch:            7,
			Managed:          false,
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
			BeforeTurn:     nil,
			CloseOpenBlock: nil,
			NextID:         func() int64 { nextID++; return nextID },
			Write:          &buf,
			Emit:           func(context.Context, executionuc.DriverEvent) error { return nil },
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

		// Act: active turn (id=1) fails while steer (id=2) is queued.
		handled, retry, err := st.HandleResponse(t.Context(), transient("1"))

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
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", executionuc.Input{
			Trailing:  nil,
			Images:    nil,
			AttemptID: 93,
			Text:      "turn2",
			Frozen:    "",
			Context:   "",
		}, false))

		// Act: HandleResponse fails while emitting retry diagnostic.
		handled, retry, err = st.HandleResponse(t.Context(), transient("3"))

		// Assert error propagated and RetryPending stayed false.
		require.ErrorIs(t, err, sentinel)
		require.True(t, handled)
		require.False(t, retry.Retry)
		require.False(t, st.RetryPending())
	})
}
