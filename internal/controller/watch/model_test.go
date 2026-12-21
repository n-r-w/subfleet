//go:build !integration

package watch

import (
	"context"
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

	"github.com/n-r-w/subfleet/internal/controller/watch/theme"
	"github.com/n-r-w/subfleet/internal/controller/watch/viewdata"
)

// TestWatchResumesAppliedHistory checks that interruption preserves history and waits for renewed list admission.
func TestWatchResumesAppliedHistory(t *testing.T) {
	t.Parallel()
	const (
		id         = "sf-1"
		appliedSeq = 7
		laterSeq   = 8
		oldAnswer  = "RECORDED_ANSWER"
		newAnswer  = "RESUMED_ANSWER"
	)
	// Arrange a selection whose list summary knows about a newer event than the reader has applied.
	ctrl := gomock.NewController(t)
	m, journals := newTestModel(t, ctrl, "/project")
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 25})
	var cursors []int64
	var stream *journalStream
	var queue chan Batch
	m.subscribe = func(journal Journal) *journalStream {
		cursors = append(cursors, journal.Cursor())
		stream, queue = newWatchTestStream(t)
		return stream
	}
	list := collection{
		sessions: []viewdata.Session{watchTestSession(id, laterSeq)},
		err:      nil,
	}
	read := m.useCollection(list)
	require.NotNil(t, read)
	apply := journals[m.selection.journal]

	// Act by applying a history batch that ends with an interrupted SSE frame.
	queue <- Batch{
		Apply:    func() { apply(appliedSeq, watchTestAnswerEntry(oldAnswer)) },
		Admitted: false,
		Err:      io.ErrUnexpectedEOF,
		Closed:   false,
	}
	_, next := m.Update(read())

	// Assert that the applied text survives and there is no immediate journal reopen.
	require.Nil(t, next)
	require.Contains(t, ansi.Strip(m.View().Content), oldAnswer)
	require.Equal(t, []int64{0}, cursors)

	// Act and assert: a failed list keeps the retained transcript without reopening history.
	m.Update(collection{
		sessions: nil,
		err:      io.ErrUnexpectedEOF,
	})
	require.Contains(t, ansi.Strip(m.View().Content), oldAnswer)
	require.Equal(t, []int64{0}, cursors)

	// Act by refreshing after the selected session ages out of the list.
	read = m.useCollection(collection{})
	require.Contains(t, ansi.Strip(m.View().Content), oldAnswer)
	require.Empty(t, m.sessions)

	// Assert that the reopen uses the applied event, not zero or the list's newer sequence.
	require.Equal(t, []int64{0, appliedSeq}, cursors)
	require.NotNil(t, read)

	// Act by delivering a repeated frame followed by the new event.
	queue <- Batch{
		Apply: func() {
			apply(appliedSeq, watchTestAnswerEntry(oldAnswer))
			apply(laterSeq, watchTestAnswerEntry(newAnswer))
		},
		Admitted: false,
		Err:      nil,
		Closed:   false,
	}
	m.Update(read())

	// Assert that the visible history contains the previously applied and the new answer once each.
	view := ansi.Strip(m.View().Content)
	require.Equal(t, 1, strings.Count(view, oldAnswer))
	require.Equal(t, 1, strings.Count(view, newAnswer))

	// Act on a clean interruption and a later refresh containing only another session.
	m.useEvents(received{
		stream: stream,
		batch: Batch{
			Apply:    nil,
			Admitted: false,
			Err:      io.EOF,
			Closed:   true,
		},
	})
	m.useCollection(collection{
		sessions: []viewdata.Session{watchTestSession("sf-2", 1)},
		err:      nil,
	})
	// Assert the original selection resumes from its last applied sequence.
	require.Equal(t, []int64{0, appliedSeq, laterSeq}, cursors)
	require.Contains(t, ansi.Strip(m.View().Content), newAnswer)
	// Act on actual denial rather than omission.
	m.useEvents(received{
		stream: stream,
		batch: Batch{
			Apply:    nil,
			Admitted: false,
			Err:      fmt.Errorf("%w: gone", ErrDenied),
			Closed:   false,
		},
	})
	// Assert the denied transcript is no longer visible.
	require.Nil(t, m.selection)
	require.NotContains(t, ansi.Strip(m.View().Content), newAnswer)
	require.Len(t, m.sessions, 1)
	require.Equal(t, "sf-2", m.sessions[0].ID)

	// Arrange a fresh selection, then deny the entire session list.
	m.Update(list)
	require.NotNil(t, m.selection)
	m.Update(collection{
		sessions: nil,
		err:      ErrDenied,
	})

	// Assert list denial clears both discovery and the selected journal.
	require.Empty(t, m.sessions)
	require.Nil(t, m.selection)
}

// TestWatchIgnoresQueuedHistoryAfterReselect checks that each selection of the same ID owns a different reader.
func TestWatchIgnoresQueuedHistoryAfterReselect(t *testing.T) {
	t.Parallel()
	const (
		id        = "sf-1"
		other     = "sf-2"
		oldAnswer = "ABANDONED_ANSWER"
		newAnswer = "CURRENT_ANSWER"
	)
	// Arrange two listed sessions and a journal delivery already queued for the first selection.
	ctrl := gomock.NewController(t)
	m, journals := newTestModel(t, ctrl, "/project")
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 25})
	var stream *journalStream
	var queue chan Batch
	m.subscribe = func(Journal) *journalStream {
		stream, queue = newWatchTestStream(t)
		return stream
	}
	oldRead := m.useCollection(collection{
		sessions: []viewdata.Session{watchTestSession(id, 12), watchTestSession(other, 0)},
		err:      nil,
	})
	require.NotNil(t, oldRead)
	oldApply := journals[m.selection.journal]
	queue <- Batch{
		Apply:    func() { oldApply(12, watchTestAnswerEntry(oldAnswer)) },
		Admitted: false,
		Err:      nil,
		Closed:   false,
	}

	// Act by selecting the other row, returning to the first, and completing the obsolete command.
	require.NotNil(t, m.move(listPane, 1))
	currentRead := m.move(listPane, -1)
	require.NotNil(t, currentRead)
	newApply := journals[m.selection.journal]
	_, next := m.Update(oldRead())

	// Assert that the obsolete command neither projects its answer nor schedules another receive.
	require.NotContains(t, ansi.Strip(m.View().Content), oldAnswer)
	require.Nil(t, next)

	// Act by delivering an earlier sequence from the new reader for the same global ID.
	queue <- Batch{
		Apply:    func() { newApply(7, watchTestAnswerEntry(newAnswer)) },
		Admitted: false,
		Err:      nil,
		Closed:   false,
	}
	m.Update(currentRead())

	// Assert that the obsolete delivery did not advance the current reader's cursor.
	view := ansi.Strip(m.View().Content)
	require.Contains(t, view, newAnswer)
	require.NotContains(t, view, oldAnswer)
}

// TestResumeQuietJournal checks that quiet-journal admission clears a disconnect error without losing the cursor.
func TestResumeQuietJournal(t *testing.T) {
	t.Parallel()
	// Arrange a selected session that applies seq 7 and loses its stream.
	ctrl := gomock.NewController(t)
	m, journals := newTestModel(t, ctrl, "/project")
	var cursors []int64
	var queue chan Batch
	m.subscribe = func(journal Journal) *journalStream {
		cursors = append(cursors, journal.Cursor())
		var stream *journalStream
		stream, queue = newWatchTestStream(t)
		return stream
	}
	read := m.useCollection(collection{
		sessions: []viewdata.Session{watchTestSession("sf-9", 7)},
		err:      nil,
	})
	require.NotNil(t, read)
	apply := journals[m.selection.journal]

	// Act through the last applied event and stream interruption.
	queue <- Batch{
		Apply:    func() { apply(7, watchTestAnswerEntry("evidence")) },
		Admitted: false,
		Err:      io.EOF,
		Closed:   true,
	}
	read = m.useEvents(read().(received))
	require.Nil(t, read)
	require.Equal(t, int64(7), m.selection.journal.Cursor())
	require.Error(t, m.selection.err)

	// Act on a list refresh omitting the session, followed by quiet-journal admission.
	read = m.useCollection(collection{})
	require.NotNil(t, read)
	queue <- Batch{
		Apply:    nil,
		Admitted: true,
		Err:      nil,
		Closed:   false,
	}
	m.Update(read())

	// Assert admission clears the error without losing the cursor and resumed from sequence 7.
	require.NoError(t, m.selection.err)
	require.Equal(t, int64(7), m.selection.journal.Cursor())
	require.Equal(t, []int64{0, 7}, cursors)
}

// testWatchTheme returns the default monitor theme for tests of presentation and interaction.
func testWatchTheme(t *testing.T) *theme.Theme {
	t.Helper()
	p, err := theme.Select(theme.Default)
	require.NoError(t, err)
	return p
}

// journalApplyFn appends one entry to a mock journal when seq advances past its cursor.
type journalApplyFn func(seq int64, entry viewdata.Entry)

// newTestModel builds a watch model wired to a mock Session and returns per-journal entry appenders.
func newTestModel(t *testing.T, ctrl *gomock.Controller, project string) (*model, map[Journal]journalApplyFn) {
	t.Helper()
	session := NewMockSession(ctrl)
	session.EXPECT().PhysicalCWD().Return(project).AnyTimes()
	appliers := make(map[Journal]journalApplyFn)
	session.EXPECT().OpenJournal(gomock.Any()).DoAndReturn(func(string) Journal {
		j, apply := newTestJournal(t, ctrl)
		appliers[j] = apply
		return j
	}).AnyTimes()
	return newModel(t.Context(), session, testWatchTheme(t)), appliers
}

// newTestJournal creates a mock Journal with an in-memory cursor and snapshot appender.
func newTestJournal(t *testing.T, ctrl *gomock.Controller) (*MockJournal, journalApplyFn) {
	t.Helper()
	var cursor int64
	var snap viewdata.HistorySnapshot
	j := NewMockJournal(ctrl)
	j.EXPECT().Cursor().DoAndReturn(func() int64 { return cursor }).AnyTimes()
	j.EXPECT().Snapshot().DoAndReturn(func() viewdata.HistorySnapshot { return snap }).AnyTimes()
	apply := func(seq int64, entry viewdata.Entry) {
		if seq <= cursor {
			return
		}
		snap.Entries = append(snap.Entries, entry)
		snap.Revision++
		cursor = seq
	}
	return j, apply
}

// newWatchTestStream supplies a buffered journal for direct execution of model commands.
func newWatchTestStream(t *testing.T) (*journalStream, chan Batch) {
	t.Helper()
	_, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	queue := make(chan Batch, 64)
	var stream *journalStream
	stream = &journalStream{
		receive: func() tea.Msg {
			batch, ok := <-queue
			if !ok {
				return received{
					stream: stream,
					batch: Batch{
						Apply:    nil,
						Admitted: false,
						Err:      io.EOF,
						Closed:   true,
					},
				}
			}
			return received{
				stream: stream,
				batch:  batch,
			}
		},
		cancel: cancel,
	}
	return stream, queue
}

// watchTestSession supplies a list row with the journal sequence last known to the list.
func watchTestSession(id string, seq int64) viewdata.Session {
	return viewdata.Session{
		ID:             id,
		OrchestratorID: "owner",
		LocalSessionID: id,
		Initiator:      "host",
		Agent:          "worker",
		Backend:        "",
		BackendAgent:   mo.None[string](),
		Model:          mo.None[string](),
		Thinking:       mo.None[string](),
		Description:    "",
		CWD:            "",
		PhysicalCWD:    "",
		Status:         viewdata.SessionRunning,
		WriteFault:     mo.None[viewdata.WriteFault](),
		LastEventSeq:   seq,
		CreatedAt:      time.Time{},
		UpdatedAt:      time.Time{},
	}
}

// watchTestAnswerEntry supplies a projected assistant answer entry for model tests.
func watchTestAnswerEntry(answer string) viewdata.Entry {
	return viewdata.Entry{
		Kind:         viewdata.AnswerEntry,
		Title:        "●  Assistant",
		ToolServer:   "",
		WorkflowCall: mo.None[viewdata.WorkflowCall](),
		Settlement:   "",
		Detail:       answer,
		Result:       "",
		Args:         nil,
		Workflow:     mo.None[viewdata.WorkflowEvent](),
		Subagent:     mo.None[viewdata.SubagentCall](),
		Hidden:       false,
		Status:       viewdata.StatusAssistant,
	}
}
