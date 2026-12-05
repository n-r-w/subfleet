//go:build !integration

package settlement

import (
	"encoding/json/jsontext"
	"testing"

	"github.com/stretchr/testify/require"

	state "github.com/n-r-w/subfleet-go/internal/domain/session"
	"github.com/n-r-w/subfleet-go/internal/driver/codex/framing"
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
