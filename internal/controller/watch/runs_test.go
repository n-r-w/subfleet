//go:build !integration

package watch

import (
	"io"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
)

// TestRunNavigation checks compact paging and selection independently of the pinned, paused journal.
func TestRunNavigation(t *testing.T) {
	t.Parallel()
	// Arrange a long paused journal and a newer closure behind an active run.
	m := newModel(t.Context(), client{}, "/project", testWatchTheme(t))
	m.Update(tea.WindowSizeMsg{Width: 24, Height: 16})
	stream := newWatchTestStream(t)
	m.subscribe = func(string, int64) *subscription { return stream }
	m.key("p")
	m.Update(collection{
		sessions: []operator.Session{watchTestSession("sf-7", 10)},
		err:      nil,
	})
	m.Update(received{
		stream: stream,
		events: []operator.HistoryEvent{watchTestAnswer("sf-7", 8, strings.Repeat("passage\n\n", 20))},
		err:    nil,
	})
	m.move(historyPane, -4)
	top := m.selection.history.top
	require.Positive(t, top)
	run := operator.WorkflowRun{
		Agent:        new("reviewer"),
		Initiator:    "parent",
		RunId:        "ONE",
		WorkflowId:   "draft",
		StageId:      "check",
		Status:       operator.WorkflowRunStatusActive,
		Revision:     2,
		Cwd:          "/alias",
		PhysicalCwd:  "/very/long/physical/path/WORKTREE",
		GitCommonDir: new("/git"),
		CreatedAt:    time.Unix(1, 0).UTC(),
		UpdatedAt:    time.Unix(2, 0).UTC(),
		SessionId:    new("sf-88"),
		SuccessorId:  nil,
	}
	closed := run
	closed.RunId, closed.WorkflowId = "TWO", "new"
	closed.Status, closed.UpdatedAt = operator.WorkflowRunStatusReplaced, time.Unix(3, 0).UTC()
	closed.SuccessorId = new("ONE")
	// Act by opening workflow details and evicting the journal from discovery.
	m.Update(runCollection{
		runs: []operator.WorkflowRun{run, closed},
		err:  nil,
	})
	m.key("w")
	m.Update(collection{})
	// Assert the latest summary is not the first active row and the selected details page to the end.
	frame := func() string { return ansi.Strip(m.View().Content) }
	require.Contains(t, frame(), "new")
	var pages strings.Builder
	for range 8 {
		previous := frame()
		pages.WriteString(previous)
		m.key("pgdown")
		if frame() == previous {
			break
		}
	}
	visible := strings.Join(strings.Fields(pages.String()), "")
	for _, fact := range []string{
		"draft", "check", "reviewer", "parent", "sf-88", "/alias", "WORKTREE", "/git", "00:01Z", "00:02Z",
	} {
		require.Contains(t, visible, fact)
	}
	// Act by paging back and moving the run while it changes position on refresh.
	for range 8 {
		m.key("pgup")
	}
	require.Contains(t, frame(), "draft")
	m.key("down")
	run.Status = operator.WorkflowRunStatusExited
	m.Update(runCollection{
		runs: []operator.WorkflowRun{closed, run},
		err:  nil,
	})
	m.Update(runCollection{
		runs: nil,
		err:  io.ErrUnexpectedEOF,
	})
	// Assert refresh failure retains the chosen run and never moves or reopens history.
	require.Contains(t, frame(), io.ErrUnexpectedEOF.Error())
	require.Contains(t, frame(), "new")
	require.NotContains(t, frame(), "draft")
	require.Same(t, stream, m.selection.stream)
	require.Equal(t, int64(8), m.selection.cursor)
	require.Equal(t, top, m.selection.history.top)
	// Act by interrupting history while the journal is paused outside discovery.
	m.Update(received{
		stream: stream,
		events: nil,
		err:    io.EOF,
	})
	resumed := newWatchTestStream(t)
	m.subscribe = func(id string, after int64) *subscription {
		require.Equal(t, "sf-7", id)
		require.Equal(t, int64(8), after)
		return resumed
	}
	m.Update(collection{})
	m.Update(received{
		stream: resumed,
		events: []operator.HistoryEvent{watchTestAnswer("sf-7", 9, "new event")},
		err:    nil,
	})
	// Assert replay advances the cursor without moving the reading position.
	require.Equal(t, int64(9), m.selection.cursor)
	require.Equal(t, top, m.selection.history.top)
	// Act on actual denial of the run collection only.
	m.Update(runCollection{
		runs: nil,
		err: &rejection{
			status: 403,
			detail: "denied",
		},
	})
	// Assert the affected data clears, but the omitted journal stays pinned.
	require.NotContains(t, frame(), "new")
	require.Same(t, resumed, m.selection.stream)
}
