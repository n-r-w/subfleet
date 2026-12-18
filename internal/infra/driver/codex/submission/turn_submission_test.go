//go:build !integration

package submission

import (
	"encoding/json/jsontext"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
)

// TestStartReplyCannotReuseTurnIdentity verifies that a fresh native turn cannot alias a retired one.
func TestStartReplyCannotReuseTurnIdentity(t *testing.T) {
	t.Parallel()
	// Arrange a seen-turn set that has previously observed one native turn.
	const previous = "previous"
	seen := map[string]struct{}{previous: {}}

	// Act on a reused identity, a blank identity and a valid new identity.
	_, duplicate := acceptedID(seen, framing.TurnStart, "", jsontext.Value(`{"turn":{"id":"previous"}}`))
	_, blank := acceptedID(seen, framing.TurnStart, "", jsontext.Value(`{"turn":{"id":" "}}`))
	id, accepted := acceptedID(seen, framing.TurnStart, "", jsontext.Value(`{"turn":{"id":"new"}}`))

	// Assert only the new native identity may own the next turn.
	require.ErrorContains(t, duplicate, previous)
	require.Error(t, blank)
	require.NoError(t, accepted)
	require.Equal(t, "new", id)
}

// TestSteerDeliveryRequiresMatchingUserItem checks that only a live matching user item proves delivery.
func TestSteerDeliveryRequiresMatchingUserItem(t *testing.T) {
	t.Parallel()
	// Arrange the flat shape used by both supported releases and a lookalike replay.
	const thread, turn = "thread", "turn"
	delivery := steerDelivery{
		AttemptID: 47,
		ClientID:  "unique",
		Prompt:    "same input",
	}
	const base = `{"threadId":"thread","turnId":"turn","item":{
		"type":"userMessage","id":"item","clientId":"unique","startedAtMs":15,
		"content":[{"type":"text","text":"same input","text_elements":[]}]}}`
	for _, tc := range []struct {
		name   string
		method string
		old    string
		value  string
		want   bool
	}{
		{name: "matching start", method: framing.ItemStarted, old: "", value: "", want: true},
		{name: "matching completion", method: framing.ItemCompleted, old: "", value: "", want: true},
		{name: "different thread", method: framing.ItemStarted, old: `"thread"`, value: `"other"`, want: false},
		{name: "different native turn", method: framing.ItemStarted, old: `"turn"`, value: `"other"`, want: false},
		{name: "repeated text", method: framing.ItemStarted, old: `"unique"`, value: `"previous"`, want: false},
		{name: "different payload", method: framing.ItemStarted, old: `"same input"`, value: `"other"`, want: false},
		{name: "missing item identity", method: framing.ItemStarted, old: `"id":"item"`, value: `"id":""`, want: false},
		{name: "not a live item event", method: framing.TurnCompleted, old: "", value: "", want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange the mutation for this evidence case.
			params := jsontext.Value(strings.Replace(base, tc.old, tc.value, 1))
			frame := framing.Envelope{
				Version: framing.RPCVersion,
				ID:      nil,
				Method:  tc.method,
				Params:  params,
				Result:  nil,
				Error:   nil,
			}

			// Act and assert that text, native identity and client input identity agree.
			require.Equal(t, tc.want, delivery.matches(frame, thread, turn))
		})
	}
}
