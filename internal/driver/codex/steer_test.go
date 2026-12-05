//go:build !integration

package codex

import (
	"encoding/json/jsontext"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestSteerDeliveryRequiresMatchingUserItem checks that only a live matching user item proves delivery.
func TestSteerDeliveryRequiresMatchingUserItem(t *testing.T) {
	t.Parallel()
	// Arrange the flat shape used by both supported releases and a lookalike replay.
	const thread, turn = "thread", "turn"
	delivery := steerDelivery{
		clientID: "unique",
		prompt:   "same input",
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
		{name: "matching start", method: itemStarted, old: "", value: "", want: true},
		{name: "matching completion", method: itemCompleted, old: "", value: "", want: true},
		{name: "different thread", method: itemStarted, old: `"thread"`, value: `"other"`, want: false},
		{name: "different native turn", method: itemStarted, old: `"turn"`, value: `"other"`, want: false},
		{name: "repeated text", method: itemStarted, old: `"unique"`, value: `"previous"`, want: false},
		{name: "different payload", method: itemStarted, old: `"same input"`, value: `"other"`, want: false},
		{name: "missing item identity", method: itemStarted, old: `"id":"item"`, value: `"id":""`, want: false},
		{name: "not a live item event", method: turnCompleted, old: "", value: "", want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange the mutation for this evidence case.
			params := jsontext.Value(strings.Replace(base, tc.old, tc.value, 1))
			frame := envelope{
				Version: rpcVersion,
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

// TestAnswerSelectionPrefersExplicitFinal verifies final, fallback and unavailable snapshot evidence.
func TestAnswerSelectionPrefersExplicitFinal(t *testing.T) {
	t.Parallel()
	// Arrange an observed final answer and a loaded snapshot with commentary on both sides of legacy text.
	turn := observedTurn{
		id: "turn",
		text: answerText{
			final:    " explicit ",
			unphased: "observed legacy",
		},
		segment:      0,
		partitioned:  false,
		terminalOnly: false,
		items:        nil,
	}
	terminal := nativeTurn{
		ID:        turn.id,
		Status:    completed,
		Error:     turnError{},
		ItemsView: "full",
		Items: []jsontext.Value{
			jsontext.Value(`{"type":"agentMessage","phase":"commentary","text":"first progress"}`),
			jsontext.Value(`{"type":"agentMessage","phase":null,"text":"legacy snapshot"}`),
			jsontext.Value(`{"type":"agentMessage","phase":"partial_answer","text":"last progress"}`),
		},
	}

	// Act on loaded and unloaded snapshots, with and without a proven final answer.
	withFinal := turn.answer(terminal)
	turn.text.final = ""
	withLegacySnapshot := turn.answer(terminal)
	terminal.ItemsView = itemsUnloaded
	withUnloaded := turn.answer(terminal)

	// Assert that only the appropriate phase and loaded view can change the answer.
	require.Equal(t, " explicit ", withFinal)
	require.Equal(t, "legacy snapshot", withLegacySnapshot)
	require.Equal(t, "observed legacy", withUnloaded)
}
