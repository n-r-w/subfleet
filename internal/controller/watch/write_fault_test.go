//go:build !integration

package watch

import (
	"io"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/controller/watch/transport"
)

// TestWriteFault follows the selected summary independently of committed failures and stream errors.
func TestWriteFault(t *testing.T) {
	t.Parallel()
	// Arrange a paused journal and another session with only a recorded failure.
	m := newModel(t.Context(), &transport.Client{}, "/project", testWatchTheme(t))
	m.Update(tea.WindowSizeMsg{Width: 24, Height: 12})
	m.subscribe = func(string, int64) *journalStream {
		stream, _ := newWatchTestStream(t)
		return stream
	}
	current, other := watchTestSession("sf-1", 1), watchTestSession("sf-2", 1)
	other.Failure = &operator.Failure{
		Code:           "failed",
		Message:        "recorded",
		Uncertain:      false,
		MayHaveEffects: nil,
	}
	refresh := func() {
		m.Update(collection{
			sessions: []operator.Session{current, other},
			err:      nil,
		})
	}
	refresh()
	stream := m.selection.stream
	m.key("p")
	m.Update(
		received{
			stream: stream,
			batch: transport.Batch{
				Stream:   nil,
				Events:   []operator.HistoryEvent{watchTestAnswer("sf-1", 1, strings.Repeat("passage\n\n", 20))},
				Admitted: false,
				Err:      nil,
				Closed:   false,
			},
		},
	)
	m.move(historyPane, -4)
	top := m.selection.viewport.top
	frame := func() string { return ansi.Strip(m.View().Content) }
	// Act on a summary-only failure and page through its full cause at minimum size.
	current.WriteFault = &operator.Failure{
		Code:           "storage_write_failed",
		Message:        "HEAD\n" + strings.Repeat("x", 90) + "\nTAIL",
		Uncertain:      true,
		MayHaveEffects: nil,
	}
	refresh()
	// Assert the alert does not take the last journal row.
	require.Contains(t, frame(), "Storage error")
	require.Contains(t, frame(), "HEAD")
	require.Contains(t, frame(), "passage")
	// Act by paging the alert without moving the journal.
	m.key("tab")
	for range 20 {
		m.key("pgdown")
	}
	refresh()
	// Assert an unchanged refresh retains both reading positions.
	require.Contains(t, frame(), "TAIL")
	require.Contains(t, frame(), "Storage error")
	require.Equal(t, top, m.selection.viewport.top)
	require.Equal(t, int64(1), m.selection.cursor)
	require.Same(t, stream, m.selection.stream)
	// Act by resizing and interrupting the journal, then reading from the start.
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 32})
	m.Update(received{
		stream: stream,
		batch: transport.Batch{
			Stream:   nil,
			Events:   nil,
			Admitted: false,
			Err:      io.EOF,
			Closed:   true,
		},
	})
	m.key("pgup")
	// Assert both diagnostics are visible above the retained history.
	require.Contains(t, frame(), "HEAD")
	require.Contains(t, frame(), io.EOF.Error())
	require.Contains(t, frame(), "passage")
	// Act and assert: selection changes and fresh summaries determine the live alert.
	m.key("tab")
	m.key("down")
	require.NotContains(t, frame(), "Storage error")
	m.key("up")
	require.Contains(t, frame(), "HEAD")
	current.WriteFault = nil
	refresh()
	require.NotContains(t, frame(), "Storage error")
	require.NotContains(t, frame(), "HEAD")
}
