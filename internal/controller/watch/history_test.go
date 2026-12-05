//go:build !integration

package watch

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet-go/api/operator"
)

// TestHistoryJoinsToolAndResult updates one tool entry without showing raw terminal instructions.
func TestHistoryJoinsToolAndResult(t *testing.T) {
	t.Parallel()
	// Arrange a committed call with multiline detail and a paired failed result with a terminal control.
	call := operator.HistoryEvent{
		Seq: 1, SessionId: "sf-1", PromptNumber: 1, Kind: operator.Output, CreatedAt: time.Time{},
		Payload: operator.HistoryPayload{
			BackendSessionId: nil, Prompt: nil, Kind: new(operator.ToolCall), Text: new("subject\nfull command"),
			Tool: new("inspect"), ToolId: new("call-1"), IsError: nil, Outcome: nil, Response: nil,
			Failure: nil, Detail: nil, PaneScreen: nil, HandlerId: nil, InstalledVersion: nil,
		},
	}
	result := call
	result.Seq = 2
	result.Payload.Kind = new(operator.ToolResult)
	result.Payload.Tool = nil
	result.Payload.IsError = new(true)
	result.Payload.Text = new("failed!\x1b[2J")
	var replay history

	// Act by projecting the paired records and drawing the folded view.
	replay.apply(&call)
	replay.apply(&result)
	replay.format(55, 10, false)
	folded := visibleHistory(replay.rows)

	// Assert that one tool row contains the status, compact subject and original failure safely.
	require.Equal(t, 1, strings.Count(folded, "inspect failed"))
	require.Contains(t, folded, "subject")
	require.Contains(t, folded, "failed!")
	require.NotContains(t, folded, "full command")
	for _, row := range replay.rows {
		require.NotContains(t, row.text, "\x1b[2J")
	}

	// Act by expanding and reflowing the same entry.
	replay.width = 0
	replay.format(40, 10, true)
	// Assert that expansion reveals the original detail and retains the one correlated failure.
	expanded := visibleHistory(replay.rows)
	require.Contains(t, expanded, "full command")
	require.Equal(t, 1, strings.Count(expanded, "inspect failed"))
}

// visibleHistory joins terminal text for assertions about formatted history.
func visibleHistory(rows []historyRow) string {
	var plain strings.Builder
	for _, row := range rows {
		plain.WriteString(ansi.Strip(row.text))
		plain.WriteByte('\n')
	}
	return plain.String()
}
