//go:build !integration

package settlement

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"testing"

	"github.com/stretchr/testify/require"

	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/driver/codex/framing"
)

// TestNativeToolProgressKeepsStatus verifies that a nonzero command exit is tool progress, not a result.
func TestNativeToolProgressKeepsStatus(t *testing.T) {
	t.Parallel()
	// Arrange a native item whose command failed after writing output.
	n := framing.Notification{
		ThreadID:  "thread",
		TurnID:    "turn",
		Turn:      framing.NativeTurn{},
		Error:     framing.TurnError{},
		WillRetry: false,
		Item: jsontext.Value(
			`{"type":"commandExecution","id":"cmd","command":"fixture","exitCode":2,"aggregatedOutput":"native detail"}`,
		),
	}

	// Act on the started and completed item notifications.
	var turn ObservedTurn
	started, _ := turn.progress(n, framing.ItemStarted)
	finished, _ := turn.progress(n, framing.ItemCompleted)

	// Assert correlation and useful failure details at the progress boundary.
	require.Equal(t, state.ToolCall, started.Kind)
	require.Equal(t, "cmd", started.ToolID)
	require.Equal(t, "fixture", started.Text)
	require.Equal(t, state.ToolResult, finished.Kind)
	require.Equal(t, started.ToolID, finished.ToolID)
	require.True(t, finished.Failed)
	require.Contains(t, finished.Text, "code 2\nnative detail")
}

// TestChangeArguments preserves numeric values in the recorded file change kind.
func TestChangeArguments(t *testing.T) {
	t.Parallel()

	// Arrange a structured change kind with a number beyond float64 precision.
	var item nativeItem
	require.NoError(t, json.Unmarshal([]byte(`{"changes":[{"path":"notes","kind":{"id":9007199254740993}}]}`), &item))

	// Act by encoding the arguments as journal data.
	data, err := json.Marshal(item.changeArguments())

	// Assert the number survives without rounding or quoting.
	require.NoError(t, err)
	require.Contains(t, string(data), `"id":9007199254740993`)
}

// TestMCPCompletion keeps supplied result data separate from tool failure classification.
func TestMCPCompletion(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, status, result, want string
	}{
		{"bodyless", "completed", "null", ""},
		{
			"failed", "failed", `{"content":[{"type":"text","text":"problem"}]}`,
			`{"content":[{"type":"text","text":"problem"}]}`,
		},
		{
			"structured", "completed", `{"structuredContent":{"n":9007199254740993},"_meta":{"flag":false}}`,
			`{"structuredContent":{"n":9007199254740993},"_meta":{"flag":false}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a native completion and its repeated notification.
			var turn ObservedTurn
			n := framing.Notification{
				ThreadID:  "thread",
				TurnID:    "turn",
				Turn:      framing.NativeTurn{},
				Error:     framing.TurnError{},
				WillRetry: false,
				Item: jsontext.Value(
					`{"type":"mcpToolCall","id":"query","status":"` + tc.status + `","result":` + tc.result + "}",
				),
			}

			// Act on both notifications.
			result, _ := turn.progress(n, framing.ItemCompleted)
			repeat, _ := turn.progress(n, framing.ItemCompleted)

			// Assert each item supplies at most one result and the status survives intact.
			require.Equal(t, state.ToolResult, result.Kind)
			require.Equal(t, tc.want, result.Text)
			require.Equal(t, tc.status == "failed", result.Failed)
			require.Empty(t, repeat.Kind)
		})
	}
}

// TestAnswerSelectionPrefersExplicitFinal verifies final, fallback and unavailable snapshot evidence.
func TestAnswerSelectionPrefersExplicitFinal(t *testing.T) {
	t.Parallel()
	// Arrange an observed final answer and a loaded snapshot with commentary on both sides of legacy text.
	turn := ObservedTurn{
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
	terminal := framing.NativeTurn{
		ID:        turn.id,
		Status:    completed,
		Error:     framing.TurnError{},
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
