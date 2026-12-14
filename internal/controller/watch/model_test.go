//go:build !integration

package watch

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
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
	model := newModel(t.Context(), client{}, "/project", testWatchTheme(t))
	model.Update(tea.WindowSizeMsg{Width: 120, Height: 25})
	var cursors []int64
	var stream *subscription
	model.subscribe = func(requestID string, after int64) *subscription {
		require.Equal(t, id, requestID)
		cursors = append(cursors, after)
		stream = newWatchTestStream(t)
		return stream
	}
	list := collection{
		sessions: []operator.Session{watchTestSession(id, laterSeq)},
		err:      nil,
	}
	read := model.useCollection(list)
	require.NotNil(t, read)

	// Act by applying a history batch that ends with an interrupted SSE frame.
	stream.queue <- delivery{
		event: mo.Some(watchTestAnswer(id, appliedSeq, oldAnswer)),
		err:   nil,
	}
	stream.queue <- delivery{
		event: mo.None[operator.HistoryEvent](),
		err:   io.ErrUnexpectedEOF,
	}
	_, next := model.Update(read())

	// Assert that the applied text survives and there is no immediate journal reopen.
	require.Nil(t, next)
	require.Contains(t, ansi.Strip(model.View().Content), oldAnswer)
	require.Equal(t, []int64{0}, cursors)

	// Act and assert: a failed list keeps the retained transcript without reopening history.
	model.Update(collection{
		sessions: nil,
		err:      io.ErrUnexpectedEOF,
	})
	require.Contains(t, ansi.Strip(model.View().Content), oldAnswer)
	require.Equal(t, []int64{0}, cursors)

	// Act by refreshing after the selected session ages out of the list.
	read = model.useCollection(collection{})
	require.Contains(t, ansi.Strip(model.View().Content), oldAnswer)
	require.Empty(t, model.sessions)

	// Assert that the reopen uses the applied event, not zero or the list's newer sequence.
	require.Equal(t, []int64{0, appliedSeq}, cursors)
	require.NotNil(t, read)

	// Act by delivering a repeated frame followed by the new event.
	stream.queue <- delivery{
		event: mo.Some(watchTestAnswer(id, appliedSeq, oldAnswer)),
		err:   nil,
	}
	stream.queue <- delivery{
		event: mo.Some(watchTestAnswer(id, laterSeq, newAnswer)),
		err:   nil,
	}
	model.Update(read())

	// Assert that the visible history contains the previously applied and the new answer once each.
	view := ansi.Strip(model.View().Content)
	require.Equal(t, 1, strings.Count(view, oldAnswer))
	require.Equal(t, 1, strings.Count(view, newAnswer))

	// Act on a clean interruption and a later refresh containing only another session.
	model.useEvents(received{
		stream: stream,
		events: nil,
		err:    io.EOF,
	})
	model.useCollection(collection{
		sessions: []operator.Session{watchTestSession("sf-2", 1)},
		err:      nil,
	})
	// Assert the original selection resumes from its last applied sequence.
	require.Equal(t, []int64{0, appliedSeq, laterSeq}, cursors)
	require.Contains(t, ansi.Strip(model.View().Content), newAnswer)
	// Act on actual denial rather than omission.
	model.useEvents(received{
		stream: stream,
		events: nil,
		err: &rejection{
			status: 404,
			detail: "gone",
		},
	})
	// Assert the denied transcript is no longer visible.
	require.Nil(t, model.selection)
	require.NotContains(t, ansi.Strip(model.View().Content), newAnswer)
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
	model := newModel(t.Context(), client{}, "/project", testWatchTheme(t))
	model.Update(tea.WindowSizeMsg{Width: 120, Height: 25})
	var stream *subscription
	model.subscribe = func(string, int64) *subscription {
		stream = newWatchTestStream(t)
		return stream
	}
	oldRead := model.useCollection(collection{
		sessions: []operator.Session{watchTestSession(id, 12), watchTestSession(other, 0)},
		err:      nil,
	})
	require.NotNil(t, oldRead)
	stream.queue <- delivery{
		event: mo.Some(watchTestAnswer(id, 12, oldAnswer)),
		err:   nil,
	}

	// Act by selecting the other row, returning to the first, and completing the obsolete command.
	require.NotNil(t, model.move(listPane, 1))
	currentRead := model.move(listPane, -1)
	require.NotNil(t, currentRead)
	_, next := model.Update(oldRead())

	// Assert that the obsolete command neither projects its answer nor schedules another receive.
	require.NotContains(t, ansi.Strip(model.View().Content), oldAnswer)
	require.Nil(t, next)

	// Act by delivering an earlier sequence from the new reader for the same global ID.
	stream.queue <- delivery{
		event: mo.Some(watchTestAnswer(id, 7, newAnswer)),
		err:   nil,
	}
	model.Update(currentRead())

	// Assert that the obsolete delivery did not advance the current reader's cursor.
	view := ansi.Strip(model.View().Content)
	require.Contains(t, view, newAnswer)
	require.NotContains(t, view, oldAnswer)
}

// newWatchTestStream supplies a buffered journal for direct execution of model commands.
func newWatchTestStream(t *testing.T) *subscription {
	t.Helper()
	_, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	return &subscription{
		cancel: cancel,
		queue:  make(chan delivery, replayBatch),
	}
}

// watchTestSession supplies a list row with the journal sequence last known to the list.
func watchTestSession(id string, seq int64) operator.Session {
	return operator.Session{
		Agent:            "worker",
		AttachHint:       nil,
		Backend:          "",
		BackendSessionId: nil,
		Initiator:        "host",
		CreatedAt:        time.Time{},
		Cwd:              "",
		Description:      "",
		Driver:           "",
		Failure:          nil,
		HandlerId:        nil,
		HasRuntime:       false,
		Id:               id,
		InstalledVersion: nil,
		LastEventSeq:     seq,
		LastTurnAt:       nil,
		LocalSessionId:   id,
		BackendAgent:     nil,
		Model:            nil,
		OrchestratorId:   "owner",
		Outcome:          nil,
		PhysicalCwd:      "",
		PromptNumber:     1,
		Response:         nil,
		Status:           operator.Running,
		UpdatedAt:        time.Time{},
		WriteFault:       nil,
	}
}

// watchTestAnswer supplies a committed assistant text event for projection.
func watchTestAnswer(id string, seq int64, answer string) operator.HistoryEvent {
	return operator.HistoryEvent{
		CreatedAt:    time.Time{},
		Kind:         operator.Output,
		PromptNumber: 1,
		Seq:          seq,
		SessionId:    id,
		Payload: operator.HistoryPayload{
			BackendSessionId: nil,
			Prompt:           nil,
			Kind:             new(operator.Text),
			Text:             new(answer),
			Tool:             nil,
			ToolId:           nil,
			IsError:          nil,
			Outcome:          nil,
			Response:         nil,
			Failure:          nil,
			Detail:           nil,
			PaneScreen:       nil,
			HandlerId:        nil,
			InstalledVersion: nil,
			Subject:          nil,
			Args:             nil,
			Workflow:         nil,
		},
	}
}
