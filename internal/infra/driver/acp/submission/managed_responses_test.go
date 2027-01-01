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
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestManagedCorrectionRespondsFirst verifies ordered evidence, slot release, and isolation from the original result.
func TestManagedCorrectionRespondsFirst(t *testing.T) {
	t.Parallel()
	const endTurn = `{"stopReason":"end_turn"}`
	for _, tc := range []struct {
		name    string
		result  jsontext.Value
		failure jsontext.Value
		want    uc.DriverEventKind
	}{
		{
			name: "refused RPC error", result: nil, want: uc.SteeringRefused,
			failure: jsontext.Value(`{"code":-32602,"message":"prompt refused"}`),
		},
		{
			name: "refused stop reason", result: jsontext.Value(`{"stopReason":"` + submission.StopReasonRefusal + `"}`),
			failure: nil, want: uc.SteeringRefused,
		},
		{
			name: "ambiguous RPC error", result: nil, want: uc.SteeringUncertain,
			failure: jsontext.Value(`{"code":-32603,"message":"internal error"}`),
		},
		{
			name: "absent stop reason", result: jsontext.Value(`{}`), failure: nil, want: uc.SteeringUncertain,
		},
		{
			name: "limit stop reason", result: jsontext.Value(`{"stopReason":"max_tokens"}`),
			failure: nil, want: uc.SteeringUncertain,
		},
		{name: "clean response", result: jsontext.Value(endTurn), failure: nil, want: uc.SteeringDelivered},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange one ordinary prompt and a correction in flight.
			var out bytes.Buffer
			var events []uc.DriverEvent
			st := newManagedSteerTestState(true, &out, &events)
			closedBlocks := 0
			st.CloseOpenBlock = func(context.Context) error {
				closedBlocks++
				return nil
			}
			action := sendManagedCorrection(t, &st)

			// Act on the correction before the original reply.
			handled, _, err := st.HandleResponse(t.Context(), managedPromptResponse("2", tc.result, tc.failure))
			require.NoError(t, err)

			// Assert one correlated outcome is observable immediately without closing the live original block.
			require.True(t, handled)
			require.True(t, st.InFlight())
			require.Zero(t, closedBlocks)
			require.Len(t, events, 3)
			event := events[2]
			require.Equal(t, tc.want, event.Kind)
			require.Equal(t, action.ID, event.ItemID)
			require.Equal(t, action.AttemptID, event.AttemptID)
			require.Equal(t, st.Epoch, event.HandleEpoch)
			if tc.want == uc.SteeringDelivered {
				require.NoError(t, event.Cause)
			} else {
				require.Error(t, event.Cause)
			}

			// Act by using the newly available slot, then drain both responses.
			action.ID = "follower"
			require.NoError(t, st.SteerManaged(t.Context(), "s1", action, nil))
			for _, id := range []string{"3", "1"} {
				handled, _, err = st.HandleResponse(
					t.Context(),
					managedPromptResponse(id, jsontext.Value(endTurn), nil),
				)
				require.NoError(t, err)
				require.True(t, handled)
			}

			// Assert the refusal never becomes the ordinary reply's failure.
			require.False(t, st.InFlight())
			require.Len(t, events, 7)
			require.Equal(t, uc.SteeringDelivered, events[4].Kind)
			require.NoError(t, events[4].Cause)
			require.Equal(t, uc.TargetClosed, events[5].Kind)
			require.Equal(t, uc.TurnSettled, events[6].Kind)
			require.NoError(t, events[6].Result.MustGet().Failure)
		})
	}
}

// TestManagedSteerHandoverAndConsecutiveSteer verifies original end_turn hands ownership to the correction
// and keeps the active attempt steerable for subsequent corrections.
func TestManagedSteerHandoverAndConsecutiveSteer(t *testing.T) {
	t.Parallel()
	const endTurn = `{"stopReason":"end_turn"}`

	// Arrange an active managed prompt with buffered pre-handover text and a concurrent steer.
	var out bytes.Buffer
	var events []uc.DriverEvent
	st := newManagedSteerTestState(true, &out, &events)
	var closedBlocks int
	st.CloseOpenBlock = func(_ context.Context) error {
		closedBlocks++
		events = append(
			events,
			uc.NewBlockClosedEvent(st.Epoch, st.AttemptID(), "text:1", mo.None[execution.Progress]()),
		)
		return nil
	}
	action := sendManagedCorrection(t, &st)
	st.Coalescer.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"before"}}}`,
	), true)

	// Act: original request completes cleanly while steerReqID is in flight.
	handled, _, err := st.HandleResponse(t.Context(), managedPromptResponse("1", jsontext.Value(endTurn), nil))
	require.NoError(t, err)

	// Assert open prose closes before SteeringDelivered and a 2nd steer succeeds.
	require.True(t, handled)
	require.True(t, st.InFlight())
	require.Equal(t, 1, closedBlocks)
	require.Len(t, events, 4)
	require.Equal(t, uc.BlockClosed, events[2].Kind)
	require.Equal(t, uc.SteeringDelivered, events[3].Kind)
	require.Equal(t, action.ID, events[3].ItemID)
	require.Equal(t, action.AttemptID, events[3].AttemptID)
	require.NoError(t, events[3].Cause)

	// Act: stream continuation, send a second correction against the promoted request, hand over again, and finish.
	st.Coalescer.Handle(jsontext.Value(
		`{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"-after"}}}`,
	), true)
	second := action
	second.ID = "correction-2"
	second.Text = "adjust again"
	require.NoError(t, st.SteerManaged(t.Context(), "s1", second, nil))
	handled, _, err = st.HandleResponse(t.Context(), managedPromptResponse("2", jsontext.Value(endTurn), nil))
	require.NoError(t, err)
	require.True(t, handled)
	require.True(t, st.InFlight())
	require.Equal(t, 2, closedBlocks)
	require.Equal(t, uc.BlockClosed, events[len(events)-2].Kind)
	require.Equal(t, uc.SteeringDelivered, events[len(events)-1].Kind)
	require.Equal(t, second.ID, events[len(events)-1].ItemID)

	handled, _, err = st.HandleResponse(t.Context(), managedPromptResponse("3", jsontext.Value(endTurn), nil))
	require.NoError(t, err)
	require.True(t, handled)
	require.False(t, st.InFlight())

	// Assert TargetClosed precedes TurnSettled and the contiguous text block was preserved across handover.
	require.Equal(t, uc.TargetClosed, events[len(events)-3].Kind)
	require.Equal(t, uc.Output, events[len(events)-2].Kind)
	require.Equal(t, "before-after", events[len(events)-2].Progress.MustGet().Text)
	require.Equal(t, uc.TurnSettled, events[len(events)-1].Kind)
	require.Equal(t, "before-after", events[len(events)-1].Result.MustGet().Response)
	require.NoError(t, events[len(events)-1].Result.MustGet().Failure)
}

// TestManagedSteerHandoverPreservesPoison verifies non-resumable original failures close the target without promoting.
func TestManagedSteerHandoverPreservesPoison(t *testing.T) {
	t.Parallel()
	const endTurn = `{"stopReason":"end_turn"}`

	// Arrange a classifier flagging the original response as session-wide non-resumable poison.
	var out bytes.Buffer
	var events []uc.DriverEvent
	st := newManagedSteerTestState(true, &out, &events)
	poison := errors.New("session poisoned")
	st.Classify = func(in submission.TurnInput) submission.TurnOutcome {
		if in.RPCError != nil {
			return submission.StandardClassify(in)
		}
		return submission.TurnOutcome{
			Response:     "",
			Failure:      poison,
			Stopped:      false,
			NonResumable: true,
			Diagnostics:  nil,
		}
	}
	sendManagedCorrection(t, &st)

	// Act: original responds with end_turn while poisoned, then the correction is canceled during drain.
	handled, _, err := st.HandleResponse(t.Context(), managedPromptResponse("1", jsontext.Value(endTurn), nil))
	require.NoError(t, err)
	require.True(t, handled)
	require.True(t, st.InFlight())
	require.Equal(t, uc.TargetClosed, events[len(events)-1].Kind)

	handled, _, err = st.HandleResponse(
		t.Context(),
		managedPromptResponse("2", jsontext.Value(`{"stopReason":"`+submission.StopReasonCancelled+`"}`), nil),
	)
	require.NoError(t, err)
	require.True(t, handled)
	require.False(t, st.InFlight())

	// Assert no SteeringDelivered fired and TurnSettled preserved NonResumable poison.
	require.Equal(t, uc.SteeringUncertain, events[len(events)-2].Kind)
	require.Equal(t, uc.TurnSettled, events[len(events)-1].Kind)
	res := events[len(events)-1].Result.MustGet()
	require.True(t, res.NonResumable)
	require.ErrorIs(t, res.Failure, poison)
}

// TestManagedSteerOriginalErrorDoesNotPromote verifies an original RPC error closes the target and drains the steer.
func TestManagedSteerOriginalErrorDoesNotPromote(t *testing.T) {
	t.Parallel()

	// Arrange an active managed prompt with a concurrent correction in flight.
	var out bytes.Buffer
	var events []uc.DriverEvent
	st := newManagedSteerTestState(true, &out, &events)
	sendManagedCorrection(t, &st)

	// Act: original fails with an RPC error, then the correction returns canceled.
	handled, _, err := st.HandleResponse(
		t.Context(),
		managedPromptResponse("1", nil, jsontext.Value(`{"code":-32603,"message":"turn failed"}`)),
	)
	require.NoError(t, err)
	require.True(t, handled)
	require.True(t, st.InFlight())
	require.Equal(t, uc.TargetClosed, events[len(events)-1].Kind)

	handled, _, err = st.HandleResponse(
		t.Context(),
		managedPromptResponse("2", jsontext.Value(`{"stopReason":"`+submission.StopReasonCancelled+`"}`), nil),
	)
	require.NoError(t, err)
	require.True(t, handled)
	require.False(t, st.InFlight())

	// Assert the correction settles uncertain and TurnSettled carries the original failure.
	require.Equal(t, uc.SteeringUncertain, events[len(events)-2].Kind)
	require.Equal(t, uc.TurnSettled, events[len(events)-1].Kind)
	require.ErrorContains(t, events[len(events)-1].Result.MustGet().Failure, "turn failed")
}

// TestManagedCorrectionSessionPoison verifies correlated poison terminates observation rather than freeing the slot.
func TestManagedCorrectionSessionPoison(t *testing.T) {
	t.Parallel()

	// Arrange a profile classifier that identifies the correction's RPC error as session-wide poison.
	var out bytes.Buffer
	var events []uc.DriverEvent
	st := newManagedSteerTestState(true, &out, &events)
	poison := errors.New("session is not reusable")
	st.Classify = func(in submission.TurnInput) submission.TurnOutcome {
		require.Error(t, in.RPCError)
		return submission.TurnOutcome{
			Response:     "",
			Failure:      poison,
			Stopped:      false,
			NonResumable: true,
			Diagnostics:  nil,
		}
	}
	sendManagedCorrection(t, &st)

	// Act on a correlated RPC error while the original prompt remains open.
	handled, _, err := st.HandleResponse(t.Context(), managedPromptResponse(
		"2", nil, jsontext.Value(`{"code":-32602,"message":"invalid session"}`),
	))

	// Assert poison is reported to the protocol owner without discharging the native slot as safe.
	require.True(t, handled)
	require.ErrorIs(t, err, poison)
	require.Len(t, events, 2)
}

// sendManagedCorrection sends an original prompt followed by one correction.
func sendManagedCorrection(t *testing.T, st *submission.State) chat.Action {
	t.Helper()
	const attemptID = 7
	require.NoError(t, st.Submit(t.Context(), t.Context(), "s1", uc.Input{
		Trailing:  nil,
		Images:    nil,
		AttemptID: attemptID,
		Text:      "original",
		Frozen:    "",
		Context:   "",
	}, false))
	action := chat.Action{
		Binding:            mo.None[chat.PromptBinding](),
		Images:             nil,
		ID:                 "correction",
		Kind:               chat.Steer,
		Text:               "adjust",
		AttemptID:          attemptID,
		CapabilityRevision: 1,
	}
	require.NoError(t, st.SteerManaged(t.Context(), "s1", action, nil))
	return action
}

// managedPromptResponse constructs an ACP response correlated to a sent prompt.
func managedPromptResponse(id string, result, failure jsontext.Value) framing.Envelope {
	return framing.Envelope{
		Version: framing.RPCVersion,
		ID:      jsontext.Value(id),
		Method:  "",
		Params:  nil,
		Result:  result,
		Error:   failure,
	}
}
