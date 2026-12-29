//go:build !integration

package submission_test

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/submission"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestDelegatedSteeringReverseOrderAndRefusal covers steer responding before Turn 1 across outcomes,
// pre-send buffered chunk isolation, refusals, cancellations, and session-wide poison preservation.
func TestDelegatedSteeringReverseOrderAndRefusal(t *testing.T) {
	t.Parallel()

	t.Run("reverse steer isolates unflushed pre-send OLD chunk from NEW answer", func(t *testing.T) {
		t.Parallel()

		// Arrange Turn 1 buffering OLD without usage_update before steering arrives, then NEW arriving.
		var out bytes.Buffer
		var emitted []executionuc.DriverEvent
		st, coalescer := newDelegatedSteerTestState(&out, &emitted)
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(71, "turn1"), false))
		emitTextChunk(t, coalescer, &st, "OLD", &emitted)
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(82, "steer"), false))
		emitTextChunk(t, coalescer, &st, "NEW", &emitted)

		// Act: steer (id=2) returns end_turn before Turn 1 (id=1).
		handled, _, err := st.HandleResponse(t.Context(), promptResultEnvelope("2", submission.StopReasonEndTurn))
		require.NoError(t, err)
		require.True(t, handled)
		require.True(t, st.Active(), "must keep observing until Turn 1 also settles")
		err = st.Submit(t.Context(), t.Context(), "s1", delegatedInput(93, "third"), false)
		var refusal executionuc.RefusalError
		require.ErrorAs(t, err, &refusal)
		require.NoError(t, st.AuthorizePermission(t.Context()))
		require.Equal(t, int64(71), emitted[len(emitted)-1].AttemptID)

		// Act: Turn 1 (id=1) finally returns end_turn.
		handled, _, err = st.HandleResponse(t.Context(), promptResultEnvelope("1", submission.StopReasonEndTurn))
		require.NoError(t, err)
		require.True(t, handled)
		require.False(t, st.Active())

		// Assert OLD flushed before SteeringQueued, NEW flushed after SteeringDelivered, and response is only NEW.
		oldIdx, queuedIdx, deliveredIdx, newIdx := -1, -1, -1, -1
		for i, ev := range emitted {
			if ev.Kind == executionuc.Output && ev.Progress.IsPresent() {
				if ev.Progress.MustGet().Text == "OLD" {
					oldIdx = i
				} else if ev.Progress.MustGet().Text == "NEW" {
					newIdx = i
				}
			} else if ev.Kind == executionuc.SteeringQueued {
				queuedIdx = i
			} else if ev.Kind == executionuc.SteeringDelivered {
				deliveredIdx = i
				require.Equal(t, int64(82), ev.AttemptID)
			}
		}
		require.GreaterOrEqual(t, oldIdx, 0)
		require.Less(t, oldIdx, queuedIdx)
		require.Greater(t, deliveredIdx, queuedIdx)
		require.Greater(t, newIdx, deliveredIdx)
		last := emitted[len(emitted)-1]
		require.Equal(t, executionuc.TurnSettled, last.Kind)
		require.NoError(t, last.Result.MustGet().Failure)
		require.Equal(t, "NEW", last.Result.MustGet().Response)
	})

	t.Run("reverse steer with unflushed pre-send OLD and no new text returns empty response", func(t *testing.T) {
		t.Parallel()

		// Arrange Turn 1 buffering OLD without usage_update before steering arrives, and Turn 2 emitting no text.
		var out bytes.Buffer
		var emitted []executionuc.DriverEvent
		st, coalescer := newDelegatedSteerTestState(&out, &emitted)
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(71, "turn1"), false))
		emitTextChunk(t, coalescer, &st, "OLD", &emitted)
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(82, "steer"), false))

		// Act: Turn 2 returns end_turn, then Turn 1 returns end_turn with no post-steer text.
		_, _, err := st.HandleResponse(t.Context(), promptResultEnvelope("2", submission.StopReasonEndTurn))
		require.NoError(t, err)
		_, _, err = st.HandleResponse(t.Context(), promptResultEnvelope("1", submission.StopReasonEndTurn))
		require.NoError(t, err)

		// Assert Turn 2 settled cleanly with an empty response rather than replaying OLD.
		last := emitted[len(emitted)-1]
		require.Equal(t, executionuc.TurnSettled, last.Kind)
		require.NoError(t, last.Result.MustGet().Failure)
		require.Empty(t, last.Result.MustGet().Response)
	})

	t.Run("steer end_turn before turn 1 error preserves turn 1 failure without SteeringDelivered", func(t *testing.T) {
		t.Parallel()

		// Arrange an active turn (id=1) with a queued steer (id=2).
		var out bytes.Buffer
		var emitted []executionuc.DriverEvent
		st, _ := newDelegatedSteerTestState(&out, &emitted)
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(71, "turn1"), false))
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(82, "steer"), false))

		// Act: id=2 returns end_turn, then id=1 returns an RPC error.
		_, _, err := st.HandleResponse(t.Context(), promptResultEnvelope("2", submission.StopReasonEndTurn))
		require.NoError(t, err)
		_, _, err = st.HandleResponse(t.Context(), promptErrorEnvelope("1", "session broken"))
		require.NoError(t, err)

		// Assert no SteeringDelivered fired and TurnSettled preserved Turn 1's error.
		for _, ev := range emitted {
			require.NotEqual(t, executionuc.SteeringDelivered, ev.Kind)
		}
		last := emitted[len(emitted)-1]
		require.Equal(t, executionuc.TurnSettled, last.Kind)
		require.ErrorContains(t, last.Result.MustGet().Failure, "session broken")
	})

	t.Run("steer refusal before turn 1 end_turn emits diagnostic without SteeringDelivered", func(t *testing.T) {
		t.Parallel()

		// Arrange an active turn (id=1) with a queued steer (id=2).
		var out bytes.Buffer
		var emitted []executionuc.DriverEvent
		st, _ := newDelegatedSteerTestState(&out, &emitted)
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(71, "turn1"), false))
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(82, "steer"), false))

		// Act: id=2 returns refusal, then id=1 finishes normally.
		_, _, err := st.HandleResponse(t.Context(), promptResultEnvelope("2", submission.StopReasonRefusal))
		require.NoError(t, err)
		require.True(t, st.Active())
		_, _, err = st.HandleResponse(t.Context(), promptResultEnvelope("1", submission.StopReasonEndTurn))
		require.NoError(t, err)

		// Assert diagnostic was emitted for refusal and TurnSettled ran without SteeringDelivered.
		var sawDiag bool
		for _, ev := range emitted {
			require.NotEqual(t, executionuc.SteeringDelivered, ev.Kind)
			if ev.Kind == executionuc.Output && ev.Progress.IsPresent() &&
				ev.Progress.MustGet().Kind == execution.Diagnostic {
				sawDiag = true
			}
		}
		require.True(t, sawDiag)
		require.Equal(t, executionuc.TurnSettled, emitted[len(emitted)-1].Kind)
	})

	t.Run(
		"steer canceled before turn 1 canceled settles stopped without diagnostic or SteeringDelivered",
		func(t *testing.T) {
			t.Parallel()

			// Arrange an active turn (id=1) with a queued steer (id=2).
			var out bytes.Buffer
			var emitted []executionuc.DriverEvent
			st, _ := newDelegatedSteerTestState(&out, &emitted)
			require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(71, "turn1"), false))
			require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(82, "steer"), false))

			// Act: id=2 returns canceled first, then id=1 returns canceled.
			_, _, err := st.HandleResponse(t.Context(), promptResultEnvelope("2", submission.StopReasonCancelled))
			require.NoError(t, err)
			require.True(t, st.InFlight())
			_, _, err = st.HandleResponse(t.Context(), promptResultEnvelope("1", submission.StopReasonCancelled))
			require.NoError(t, err)

			// Assert no error diagnostic or SteeringDelivered fired and TurnSettled reported Stopped.
			require.False(t, st.InFlight())
			for _, ev := range emitted {
				require.NotEqual(t, executionuc.SteeringDelivered, ev.Kind)
				if ev.Kind == executionuc.Output && ev.Progress.IsPresent() {
					require.NotEqual(t, execution.Diagnostic, ev.Progress.MustGet().Kind)
				}
			}
			last := emitted[len(emitted)-1]
			require.Equal(t, executionuc.TurnSettled, last.Kind)
			require.True(t, last.Result.MustGet().Stopped)
		},
	)

	t.Run(
		"non-resumable Turn 1 or reverse Turn 2 poison overrides cancel and prevents silent reuse",
		func(t *testing.T) {
			t.Parallel()

			// Arrange Turn 1 whose classifier marks it NonResumable, ending with non-Stop canceled.
			var out bytes.Buffer
			var emitted []executionuc.DriverEvent
			st, _ := newDelegatedSteerTestState(&out, &emitted)
			st.Classify = func(submission.TurnInput) submission.TurnOutcome {
				return submission.TurnOutcome{
					Response:     "",
					Failure:      errors.New("poisoned-turn1"),
					Stopped:      false,
					NonResumable: true,
					Diagnostics:  []string{"poisoned-turn1"},
				}
			}
			require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(71, "turn1"), false))
			require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(82, "steer"), false))

			// Act: Turn 1 returns non-Stop canceled while classified NonResumable.
			_, _, err := st.HandleResponse(t.Context(), promptResultEnvelope("1", submission.StopReasonCancelled))
			require.NoError(t, err)

			// Assert Turn 1 did not promote Turn 2 and settled immediately as NonResumable.
			require.False(t, st.Active())
			for _, ev := range emitted {
				require.NotEqual(t, executionuc.SteeringDelivered, ev.Kind)
			}
			last := emitted[len(emitted)-1]
			require.Equal(t, executionuc.TurnSettled, last.Kind)
			require.True(t, last.Result.MustGet().NonResumable)
			require.False(t, last.Result.MustGet().Stopped)
			require.ErrorContains(t, last.Result.MustGet().Failure, "poisoned-turn1")

			// Arrange reverse order: Turn 2 returns a NonResumable RPC error, then Turn 1 returns canceled.
			emitted = nil
			st2, _ := newDelegatedSteerTestState(&out, &emitted)
			st2.Classify = func(in submission.TurnInput) submission.TurnOutcome {
				if in.RPCError != nil {
					return submission.TurnOutcome{
						Response:     "",
						Failure:      in.RPCError,
						Stopped:      false,
						NonResumable: true,
						Diagnostics:  []string{"poisoned-steer-rpc"},
					}
				}
				return submission.StandardClassify(in)
			}
			require.NoError(t, st2.Submit(t.Context(), t.Context(), "s1", delegatedInput(71, "turn1"), false))
			require.NoError(t, st2.Submit(t.Context(), t.Context(), "s1", delegatedInput(82, "steer"), false))

			// Act: Turn 2 fails with a NonResumable RPC error, then Turn 1 returns canceled.
			_, _, err = st2.HandleResponse(t.Context(), promptErrorEnvelope("2", "INVALID_THINKING_SIGNATURE"))
			require.NoError(t, err)
			_, _, err = st2.HandleResponse(t.Context(), promptResultEnvelope("1", submission.StopReasonCancelled))
			require.NoError(t, err)

			// Assert TurnSettled cleared Stopped and preserved NonResumable failure so the session is not reusable.
			last2 := emitted[len(emitted)-1]
			require.Equal(t, executionuc.TurnSettled, last2.Kind)
			require.True(t, last2.Result.MustGet().NonResumable)
			require.False(t, last2.Result.MustGet().Stopped)
			require.ErrorContains(t, last2.Result.MustGet().Failure, "INVALID_THINKING_SIGNATURE")
		},
	)
}

// TestDelegatedSteeringCancelDrainBothRPCs verifies Stop drains both in-flight RPCs across orderings,
// intervening usage updates, failed delivery ACKs, poison overrides, and partial drain diagnostics.
func TestDelegatedSteeringCancelDrainBothRPCs(t *testing.T) {
	t.Parallel()

	t.Run("usage_update between cancel replies never promotes or emits SteeringDelivered", func(t *testing.T) {
		t.Parallel()

		// Arrange two in-flight RPCs entering cancel drain.
		var out bytes.Buffer
		var emitted []executionuc.DriverEvent
		st, coalescer := newDelegatedSteerTestState(&out, &emitted)
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(71, "turn1"), false))
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(82, "steer"), false))
		st.BeginCancel()

		// Act: Turn 1 returns canceled, a usage_update arrives mid-drain, then Turn 2 returns canceled.
		_, _, err := st.HandleResponse(t.Context(), promptResultEnvelope("1", submission.StopReasonCancelled))
		require.NoError(t, err)
		require.True(t, st.InFlight(), "must keep draining until steer RPC also responds")
		emitUsageBoundary(t, coalescer, &st, &emitted)
		require.ErrorIs(t, st.AuthorizePermission(t.Context()), executionuc.ErrStaleHandle)
		for _, ev := range emitted {
			require.NotEqual(t, executionuc.SteeringDelivered, ev.Kind)
			require.NotEqual(t, executionuc.TurnSettled, ev.Kind)
		}

		_, _, err = st.HandleResponse(t.Context(), promptResultEnvelope("2", submission.StopReasonCancelled))
		require.NoError(t, err)

		// Assert both drained and TurnSettled reported Stopped without false SteeringDelivered.
		require.False(t, st.InFlight())
		for _, ev := range emitted {
			require.NotEqual(t, executionuc.SteeringDelivered, ev.Kind)
		}
		last := emitted[len(emitted)-1]
		require.Equal(t, executionuc.TurnSettled, last.Kind)
		require.True(t, last.Result.MustGet().Stopped)
	})

	t.Run("usage_update after denied delivery ACK neither retries ACK nor enables permissions", func(t *testing.T) {
		t.Parallel()

		// Arrange Turn 1 with a queued steer whose SteeringDelivered ACK is denied.
		var out bytes.Buffer
		var emitted []executionuc.DriverEvent
		deliveryAttempts := 0
		st, coalescer := newDelegatedSteerTestState(&out, &emitted)
		origEmit := st.Emit
		st.Emit = func(ctx context.Context, ev executionuc.DriverEvent) error {
			if ev.Kind == executionuc.SteeringDelivered {
				deliveryAttempts++
				return executionuc.ErrStaleHandle
			}
			return origEmit(ctx, ev)
		}
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(71, "turn1"), false))
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(82, "steer"), false))

		// Act: Turn 1 ends, delivery ACK fails, then usage_update arrives.
		_, _, err := st.HandleResponse(t.Context(), promptResultEnvelope("1", submission.StopReasonEndTurn))
		require.ErrorIs(t, err, executionuc.ErrStaleHandle)
		emitUsageBoundary(t, coalescer, &st, &emitted)

		// Assert no second delivery ACK was attempted and permissions stay denied.
		require.Equal(t, 1, deliveryAttempts)
		require.True(t, st.InFlight())
		require.ErrorIs(t, st.AuthorizePermission(t.Context()), executionuc.ErrStaleHandle)
	})

	t.Run("turn 1 end_turn then turn 2 canceled preserves turn 1 answer without SteeringDelivered", func(t *testing.T) {
		t.Parallel()

		// Arrange two in-flight RPCs entering cancel drain after Turn 1 produced text.
		var out bytes.Buffer
		var emitted []executionuc.DriverEvent
		st, coalescer := newDelegatedSteerTestState(&out, &emitted)
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(71, "turn1"), false))
		emitTextChunk(t, coalescer, &st, "completed-turn1", &emitted)
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(82, "steer"), false))
		st.BeginCancel()

		// Act: Turn 1 returns end_turn, then Turn 2 returns canceled.
		_, _, err := st.HandleResponse(t.Context(), promptResultEnvelope("1", submission.StopReasonEndTurn))
		require.NoError(t, err)
		require.True(t, st.InFlight())
		_, _, err = st.HandleResponse(t.Context(), promptResultEnvelope("2", submission.StopReasonCancelled))
		require.NoError(t, err)

		// Assert Turn 1's completed answer was preserved without claiming Turn 2 was steered.
		require.False(t, st.InFlight())
		for _, ev := range emitted {
			require.NotEqual(t, executionuc.SteeringDelivered, ev.Kind)
		}
		last := emitted[len(emitted)-1]
		require.Equal(t, executionuc.TurnSettled, last.Kind)
		require.False(t, last.Result.MustGet().Stopped)
		require.Equal(t, "completed-turn1", last.Result.MustGet().Response)
	})

	t.Run(
		"turn 1 canceled then turn 2 end_turn delivers isolated candidate answer without old prefix",
		func(t *testing.T) {
			t.Parallel()

			// Arrange Turn 1 flushing OLD before steering, then entering cancel drain where Turn 2 finishes.
			var out bytes.Buffer
			var emitted []executionuc.DriverEvent
			st, coalescer := newDelegatedSteerTestState(&out, &emitted)
			require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(71, "turn1"), false))
			emitTextChunk(t, coalescer, &st, "OLD", &emitted)
			require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(82, "steer"), false))
			st.BeginCancel()

			// Act: Turn 1 returns canceled, Turn 2 streams answer and returns end_turn.
			_, _, err := st.HandleResponse(t.Context(), promptResultEnvelope("1", submission.StopReasonCancelled))
			require.NoError(t, err)
			require.True(t, st.InFlight())
			emitTextChunk(t, coalescer, &st, "finished-before-cancel", &emitted)
			_, _, err = st.HandleResponse(t.Context(), promptResultEnvelope("2", submission.StopReasonEndTurn))
			require.NoError(t, err)

			// Assert SteeringDelivered preceded Turn 2's output and response excluded OLD.
			require.False(t, st.InFlight())
			n := len(emitted)
			require.Equal(t, executionuc.SteeringDelivered, emitted[n-3].Kind)
			require.Equal(t, int64(82), emitted[n-3].AttemptID)
			require.Equal(t, executionuc.Output, emitted[n-2].Kind)
			require.Equal(t, "finished-before-cancel", emitted[n-2].Progress.MustGet().Text)
			require.Equal(t, executionuc.TurnSettled, emitted[n-1].Kind)
			require.Equal(t, "finished-before-cancel", emitted[n-1].Result.MustGet().Response)
		},
	)

	t.Run("turn 1 canceled then turn 2 poison RPC overrides Stopped with NonResumable failure", func(t *testing.T) {
		t.Parallel()

		// Arrange two in-flight RPCs entering cancel drain where Turn 2 returns a poisoned RPC error.
		var out bytes.Buffer
		var emitted []executionuc.DriverEvent
		st, _ := newDelegatedSteerTestState(&out, &emitted)
		st.Classify = func(in submission.TurnInput) submission.TurnOutcome {
			if in.RPCError != nil {
				return submission.TurnOutcome{
					Response:     "",
					Failure:      in.RPCError,
					Stopped:      false,
					NonResumable: true,
					Diagnostics:  []string{"poisoned-cancel-steer"},
				}
			}
			return submission.StandardClassify(in)
		}
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(71, "turn1"), false))
		require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(82, "steer"), false))
		st.BeginCancel()

		// Act: Turn 1 returns canceled, then Turn 2 returns INVALID_THINKING_SIGNATURE.
		_, _, err := st.HandleResponse(t.Context(), promptResultEnvelope("1", submission.StopReasonCancelled))
		require.NoError(t, err)
		_, _, err = st.HandleResponse(t.Context(), promptErrorEnvelope("2", "INVALID_THINKING_SIGNATURE"))
		require.NoError(t, err)

		// Assert TurnSettled cleared Stopped and marked the session NonResumable.
		last := emitted[len(emitted)-1]
		require.Equal(t, executionuc.TurnSettled, last.Kind)
		require.False(t, last.Result.MustGet().Stopped)
		require.True(t, last.Result.MustGet().NonResumable)
		require.ErrorContains(t, last.Result.MustGet().Failure, "INVALID_THINKING_SIGNATURE")
	})

	t.Run(
		"turn 1 error during cancel emits diagnostic immediately and does not duplicate on full drain",
		func(t *testing.T) {
			t.Parallel()

			// Arrange two in-flight RPCs entering cancel drain where Turn 1 fails with an RPC error.
			var out bytes.Buffer
			var emitted []executionuc.DriverEvent
			st, _ := newDelegatedSteerTestState(&out, &emitted)
			require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(71, "turn1"), false))
			require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", delegatedInput(82, "steer"), false))
			st.BeginCancel()

			// Act: Turn 1 returns an RPC error; check diagnostic before Turn 2 even arrives (partial-drain safety).
			_, _, err := st.HandleResponse(t.Context(), promptErrorEnvelope("1", "turn1 failed during cancel"))
			require.NoError(t, err)
			require.True(t, st.InFlight())
			diagCount := 0
			for _, ev := range emitted {
				if ev.Kind == executionuc.Output && ev.Progress.IsPresent() &&
					ev.Progress.MustGet().Kind == execution.Diagnostic &&
					ev.Progress.MustGet().Text != "" {
					diagCount++
				}
			}
			require.Equal(t, 1, diagCount, "Turn 1 error diagnostic must survive even if Turn 2 drain times out")

			// Act: Turn 2 returns end_turn to finish full drain.
			_, _, err = st.HandleResponse(t.Context(), promptResultEnvelope("2", submission.StopReasonEndTurn))
			require.NoError(t, err)

			// Assert Turn 1 failure was preserved without SteeringDelivered or duplicate diagnostics.
			require.False(t, st.InFlight())
			finalDiags := 0
			for _, ev := range emitted {
				require.NotEqual(t, executionuc.SteeringDelivered, ev.Kind)
				if ev.Kind == executionuc.Output && ev.Progress.IsPresent() &&
					ev.Progress.MustGet().Kind == execution.Diagnostic {
					finalDiags++
				}
			}
			require.Equal(t, 1, finalDiags)
			last := emitted[len(emitted)-1]
			require.Equal(t, executionuc.TurnSettled, last.Kind)
			require.ErrorContains(t, last.Result.MustGet().Failure, "turn1 failed during cancel")
		},
	)
}
