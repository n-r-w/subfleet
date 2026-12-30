//go:build !integration

package submission_test

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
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
			name: "refused", result: nil, want: uc.SteeringRefused,
			failure: jsontext.Value(`{"code":-32602,"message":"prompt refused"}`),
		},
		{
			name: "ambiguous RPC error", result: nil, want: uc.SteeringUncertain,
			failure: jsontext.Value(`{"code":-32603,"message":"internal error"}`),
		},
		{name: "clean response", result: jsontext.Value(endTurn), failure: nil, want: uc.SteeringUncertain},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange one ordinary prompt and a correction in flight.
			var out bytes.Buffer
			var events []uc.DriverEvent
			st := newManagedSteerTestState(true, &out, &events)
			action := sendManagedCorrection(t, &st)

			// Act on the correction before the original reply.
			handled, _, err := st.HandleResponse(t.Context(), managedPromptResponse("2", tc.result, tc.failure))
			require.NoError(t, err)

			// Assert one correlated outcome is observable immediately, while the original still runs.
			require.True(t, handled)
			require.True(t, st.InFlight())
			require.Len(t, events, 3)
			event := events[2]
			require.Equal(t, tc.want, event.Kind)
			require.Equal(t, action.ID, event.ItemID)
			require.Equal(t, action.AttemptID, event.AttemptID)
			require.Equal(t, st.Epoch, event.HandleEpoch)
			require.Error(t, event.Cause)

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
			require.Equal(t, uc.TurnSettled, events[6].Kind)
			require.NoError(t, events[6].Result.MustGet().Failure)
		})
	}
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
