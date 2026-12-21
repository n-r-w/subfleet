//go:build !integration

package watch

import (
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/controller/watch/viewdata"
)

// TestHistoryViewportIncrementalAndReflow checks that appends reuse rows while mutations and fold toggles reflow.
func TestHistoryViewportIncrementalAndReflow(t *testing.T) {
	t.Parallel()
	// Arrange a snapshot with a pending tool call and a viewport formatted at a fixed width.
	var vp historyViewport
	colors := testWatchTheme(t)
	snap := viewdata.HistorySnapshot{
		Entries: []viewdata.Entry{{
			Kind:         viewdata.ToolEntry,
			Title:        "○  read_file",
			ToolServer:   "",
			WorkflowCall: mo.None[viewdata.WorkflowCall](),
			Settlement:   "",
			Detail:       "main.go",
			Result:       "",
			Args: []viewdata.ToolArgument{
				{Key: "lines", Value: "1-10"},
				{Key: "path", Value: "main.go"},
			},
			Workflow: mo.None[viewdata.WorkflowEvent](),
			Subagent: mo.None[viewdata.SubagentCall](),
			Hidden:   false,
			Status:   viewdata.StatusInfo,
		}},
		SubagentRoles:  nil,
		Revision:       1,
		ReflowRevision: 0,
	}
	vp.format(snap, 80, 20, false, colors)
	require.Len(t, vp.rows, 1)
	require.Contains(t, ansi.Strip(vp.rows[0].text), "○  read_file")

	// Act by appending an independent answer event without mutating prior entries.
	snap.Entries = append(snap.Entries, watchTestAnswerEntry("Done reading"))
	snap.Revision++
	vp.format(snap, 80, 20, false, colors)

	// Assert incremental formatting kept existing rows and appended the new answer.
	require.Equal(t, snap.Revision, vp.revision)
	require.Equal(t, uint64(0), vp.reflowRevision)
	require.Greater(t, len(vp.rows), 1)
	require.Contains(t, ansi.Strip(vp.rows[0].text), "○  read_file")

	// Act by settling the earlier tool call (in-place mutation bumps ReflowRevision).
	snap.Entries[0].Title = "✓  read_file"
	snap.Entries[0].Status = viewdata.StatusSuccess
	snap.Entries[0].Result = "package main"
	snap.Revision++
	snap.ReflowRevision++
	vp.format(snap, 80, 20, false, colors)

	// Assert the viewport detected the reflow revision and updated row 0 in place.
	require.Equal(t, snap.ReflowRevision, vp.reflowRevision)
	require.Contains(t, ansi.Strip(vp.rows[0].text), "✓  read_file")

	// Act by toggling expanded mode without changing width or history.
	rowsBeforeExpand := len(vp.rows)
	vp.format(snap, 80, 20, true, colors)

	// Assert expanded mode triggered reflow and revealed the structured tool arguments.
	require.Greater(t, len(vp.rows), rowsBeforeExpand)
}
