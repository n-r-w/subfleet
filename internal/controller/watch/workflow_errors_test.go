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
	"github.com/n-r-w/subfleet/internal/controller/watch/transport"
)

// TestWorkflowErrors keeps a long diagnostic selected across polling and journal navigation.
func TestWorkflowErrors(t *testing.T) {
	t.Parallel()
	// Arrange a paused history and similarly timed operations with distinct scopes.
	m := newModel(t.Context(), &transport.Client{}, "/project", testWatchTheme(t))
	m.Update(tea.WindowSizeMsg{Width: 180, Height: 20})
	stream, _ := newWatchTestStream(t)
	m.subscribe = func(string, int64) *journalStream { return stream }
	m.Update(collection{
		sessions: []operator.Session{watchTestSession("sf-1", 1)},
		err:      nil,
	})
	m.key("p")
	m.Update(
		received{
			stream: stream,
			batch: transport.Batch{
				Stream:   nil,
				Events:   []operator.HistoryEvent{watchTestAnswer("sf-1", 1, strings.Repeat("passage\n\n", 25))},
				Admitted: false,
				Err:      nil,
				Closed:   false,
			},
		},
	)
	m.move(historyPane, -4)
	top := m.selection.viewport.top
	frame := func() string { return ansi.Strip(m.View().Content) }
	first := operator.WorkflowError{
		Message:     "\x1b[31mSENSITIVE-HEAD\n" + strings.Repeat("X", 1400) + "\nSENSITIVE-TAIL",
		Operation:   "persist",
		OccurredAt:  time.Unix(1, 0).UTC(),
		Initiator:   new("Role"),
		PhysicalCwd: new("/work/tree"),
		RunId:       new("A"),
		SessionId:   new("sf-3"),
	}
	second := first
	second.SessionId = new("sf-5")
	// Act by opening errors before the first successful result.
	m.key("e")
	m.Update(errorCollection{
		failures: nil,
		err:      io.ErrUnexpectedEOF,
	})
	// Assert a failed refresh does not advertise an empty window.
	require.NotContains(t, frame(), "errors: 0")
	require.Contains(t, frame(), io.ErrUnexpectedEOF.Error())
	// Act by recovering and selecting the older entry via the wheel.
	m.Update(errorCollection{
		failures: []operator.WorkflowError{second, first},
		err:      nil,
	})
	mouse := tea.Mouse{Button: tea.MouseWheelDown, X: 1, Y: 2, Mod: 0}
	m.wheel(mouse)
	// Assert the selected diagnostic has its own attribution and timestamp.
	require.Contains(t, frame(), "2/2 persist")
	require.Contains(t, frame(), "1970-01-01T00:00:01Z")
	require.Contains(t, frame(), "Role")
	require.Contains(t, frame(), "/work/tree")
	require.Contains(t, frame(), "Run A")
	require.Contains(t, frame(), "Session sf-3")
	// Act by paging and refreshing with a newly decoded copy and another failure ahead.
	for range 6 {
		m.key("pgdown")
	}
	first.SessionId = new("sf-3")
	m.Update(errorCollection{
		failures: []operator.WorkflowError{{}, second, first},
		err:      nil,
	})
	m.Update(errorCollection{
		failures: nil,
		err:      io.ErrUnexpectedEOF,
	})
	// Assert transient failure leaves the page readable and signals stale data.
	require.Contains(t, frame(), "SENSITIVE-TAIL")
	require.Contains(t, frame(), io.ErrUnexpectedEOF.Error())
	require.Contains(t, frame(), "errors: !")
	// Act by returning to the session list.

	m.key("e")
	// Assert the journal never moved or reconnected.
	require.Same(t, stream, m.selection.stream)
	require.Equal(t, int64(1), m.selection.cursor)
	require.Equal(t, top, m.selection.viewport.top)
	require.Contains(t, frame(), "[SCROLL")
	// Act and assert: a denial clears stale data, then an empty refresh restores the count.
	m.key("e")
	m.Update(errorCollection{
		failures: nil,
		err: &transport.RejectionError{
			Status: 403,
			Detail: "forbidden",
		},
	})
	require.NotContains(t, frame(), "SENSITIVE-TAIL")
	m.Update(errorCollection{})
	require.Contains(t, frame(), "errors: 0")
	require.NotContains(t, frame(), "forbidden")
}

// TestCompactErrorCount checks the header through stacked and side-by-side layouts.
func TestCompactErrorCount(t *testing.T) {
	t.Parallel()
	// Arrange a full window and a pair of names that just fits the smallest terminal.
	m := newModel(t.Context(), &transport.Client{}, "/project", testWatchTheme(t))
	m.subscribe = func(string, int64) *journalStream {
		stream, _ := newWatchTestStream(t)
		return stream
	}
	s := watchTestSession("sf-1", 1)
	s.Initiator = "orchestrator"
	s.Agent = "worker"
	m.Update(collection{
		sessions: []operator.Session{s},
		err:      nil,
	})
	m.Update(errorCollection{
		failures: make([]operator.WorkflowError, 20),
		err:      nil,
	})
	// Act by shrinking the terminal.
	for _, width := range []int{140, 60, 40, 30, 24} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 12})
		// Assert both identities and the full count survive every header breakpoint.
		header, _, _ := strings.Cut(ansi.Strip(m.View().Content), "\n")
		require.Contains(t, header, "20")
		require.Contains(t, header, "orchestrator")
		require.Contains(t, header, "worker")
	}
}
