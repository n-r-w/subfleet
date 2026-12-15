//go:build !integration

package watch

import (
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/controller/watch/history"
)

// TestHistoryViewportIncrementalAndReflow checks that appends reuse rows while mutations and fold toggles reflow.
func TestHistoryViewportIncrementalAndReflow(t *testing.T) {
	t.Parallel()
	// Arrange a history with a pending tool call and a viewport formatted at a fixed width.
	var h history.History
	var vp historyViewport
	colors := testWatchTheme(t)

	var call operator.HistoryEvent
	call.Kind, call.PromptNumber = operator.Output, 1
	call.Payload.Kind = new(operator.ToolCall)
	call.Payload.Tool = new("read_file")
	call.Payload.ToolId = new("t-1")
	call.Payload.Subject = new("main.go")
	call.Payload.Args = map[string]any{"path": "main.go", "lines": "1-10"}
	h.Apply(&call)
	vp.format(&h, 80, 20, false, colors)
	require.Len(t, vp.rows, 1)
	require.Contains(t, ansi.Strip(vp.rows[0].text), "○  read_file")

	// Act by appending an independent answer event without mutating prior entries.
	var ans operator.HistoryEvent
	ans.Kind, ans.PromptNumber = operator.Output, 1
	ans.Payload.Kind = new(operator.Text)
	ans.Payload.Text = new("Done reading")
	h.Apply(&ans)
	vp.format(&h, 80, 20, false, colors)

	// Assert incremental formatting kept existing rows and appended the new answer.
	require.Equal(t, h.Revision(), vp.revision)
	require.Equal(t, uint64(0), vp.reflowRevision)
	require.Greater(t, len(vp.rows), 1)
	require.Contains(t, ansi.Strip(vp.rows[0].text), "○  read_file")

	// Act by settling the earlier tool call (in-place mutation bumps ReflowRevision).
	var res operator.HistoryEvent
	res.Kind, res.PromptNumber = operator.Output, 1
	res.Payload.Kind = new(operator.ToolResult)
	res.Payload.ToolId = new("t-1")
	res.Payload.IsError = new(false)
	res.Payload.Text = new("package main")
	h.Apply(&res)
	vp.format(&h, 80, 20, false, colors)

	// Assert the viewport detected the reflow revision and updated row 0 in place.
	require.Equal(t, h.ReflowRevision(), vp.reflowRevision)
	require.Contains(t, ansi.Strip(vp.rows[0].text), "✓  read_file")

	// Act by toggling expanded mode without changing width or history.
	rowsBeforeExpand := len(vp.rows)
	vp.format(&h, 80, 20, true, colors)

	// Assert expanded mode triggered reflow and revealed the structured tool arguments.
	require.Greater(t, len(vp.rows), rowsBeforeExpand)
}
