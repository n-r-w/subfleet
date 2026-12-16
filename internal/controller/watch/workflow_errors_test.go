//go:build !integration

package watch

import (
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/watch/viewdata"
)

// TestWorkflowErrors keeps a long diagnostic selected across polling and journal navigation.
func TestWorkflowErrors(t *testing.T) {
	t.Parallel()
	// Arrange a paused history and similarly timed operations with distinct scopes.
	ctrl := gomock.NewController(t)
	m, journals := newTestModel(t, ctrl, "/project")
	m.Update(tea.WindowSizeMsg{Width: 180, Height: 20})
	stream, _ := newWatchTestStream(t)
	m.subscribe = func(Journal) *journalStream { return stream }
	m.Update(collection{
		sessions: []viewdata.Session{watchTestSession("sf-1", 1)},
		err:      nil,
	})
	apply := journals[m.selection.journal]
	m.key("p")
	m.Update(
		received{
			stream: stream,
			batch: Batch{
				Apply:    func() { apply(1, watchTestAnswerEntry(strings.Repeat("passage\n\n", 25))) },
				Admitted: false,
				Err:      nil,
				Closed:   false,
			},
		},
	)
	m.move(historyPane, -4)
	top := m.selection.viewport.top
	frame := func() string { return ansi.Strip(m.View().Content) }
	first := viewdata.WorkflowError{
		Message:     "\x1b[31mSENSITIVE-HEAD\n" + strings.Repeat("X", 1400) + "\nSENSITIVE-TAIL",
		Operation:   "persist",
		OccurredAt:  time.Unix(1, 0).UTC(),
		Initiator:   mo.Some("Role"),
		PhysicalCWD: mo.Some("/work/tree"),
		RunID:       mo.Some("A"),
		SessionID:   mo.Some("sf-3"),
	}
	second := first
	second.SessionID = mo.Some("sf-5")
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
		failures: []viewdata.WorkflowError{second, first},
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
	first.SessionID = mo.Some("sf-3")
	m.Update(errorCollection{
		failures: []viewdata.WorkflowError{{}, second, first},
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
	require.Equal(t, int64(1), m.selection.journal.Cursor())
	require.Equal(t, top, m.selection.viewport.top)
	require.Contains(t, frame(), "[SCROLL")
	// Act and assert: a denial clears stale data, then an empty refresh restores the count.
	m.key("e")
	m.Update(errorCollection{
		failures: nil,
		err:      fmt.Errorf("%w: forbidden", ErrDenied),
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
	ctrl := gomock.NewController(t)
	m, _ := newTestModel(t, ctrl, "/project")
	m.subscribe = func(Journal) *journalStream {
		stream, _ := newWatchTestStream(t)
		return stream
	}
	s := watchTestSession("sf-1", 1)
	s.Initiator = "orchestrator"
	s.Agent = "worker"
	m.Update(collection{
		sessions: []viewdata.Session{s},
		err:      nil,
	})
	m.Update(errorCollection{
		failures: make([]viewdata.WorkflowError, 20),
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
