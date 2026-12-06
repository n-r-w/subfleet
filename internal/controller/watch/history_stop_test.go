//go:build !integration

package watch

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
)

// TestHistoryStopsDeliveredSteering marks the delivered prompt and keeps the partial answer and diagnostics.
func TestHistoryStopsDeliveredSteering(t *testing.T) {
	t.Parallel()
	var replay history
	// Arrange an accepted turn and then transfer ownership to the delivered steering prompt.
	applyHistoryRecord(&replay, 1, operator.TurnAccepted, new("Original request"))
	applyHistoryRecord(&replay, 2, operator.InputQueued, new("Steering request"))
	applyHistoryRecord(&replay, 2, operator.TurnSteered, new("Steering request"))
	var output operator.HistoryEvent
	output.Kind, output.PromptNumber = operator.Output, 2
	output.Payload.Kind, output.Payload.Text = new(operator.Text), new("Partial answer")
	replay.apply(&output)
	replay.format(80, 40, false, testWatchTheme(t))

	// Act by stopping the steered turn and releasing its retained runtime. Then record a later failure and suspension.
	var finished operator.HistoryEvent
	finished.Kind, finished.PromptNumber = operator.TurnFinished, 2
	finished.Payload.Outcome, finished.Payload.Detail = new(operator.HistoryStopped), new("original interrupt fault")
	replay.apply(&finished)
	applyHistoryRecord(&replay, 2, operator.SessionSuspended, new("stop"))
	applyHistoryRecord(&replay, 2, operator.RuntimeReleased, new("stop"))
	applyHistoryRecord(&replay, 3, operator.TurnAccepted, new("Another request"))
	finished.PromptNumber = 3
	finished.Payload.Outcome, finished.Payload.Detail = new(operator.HistoryFailed), new("provider failed")
	replay.apply(&finished)
	applyHistoryRecord(&replay, 3, operator.SessionSuspended, new("idle_ttl"))
	applyHistoryRecord(&replay, 3, operator.SessionSuspended, new("daemon_shutdown"))
	applyHistoryRecord(&replay, 3, operator.SessionSuspended, new("backend_detached"))
	applyHistoryRecord(&replay, 3, operator.SessionSuspended, new("stop: original drain fault"))
	applyHistoryRecord(&replay, 3, operator.RuntimeCleanupBlocked, new("retained pane could not close"))
	applyHistoryRecord(&replay, 3, operator.ProcessExit, new("backend exited with status 24"))
	replay.format(80, 40, false, testWatchTheme(t))

	// Assert that only the delivered prompt is interrupted, routine release codes stay hidden, and diagnostics survive.
	visible := visibleHistory(replay.rows)
	require.Contains(t, visible, "Prompt · Turn 2 · interrupted")
	require.NotContains(t, visible, "Turn 1 · interrupted")
	require.NotContains(t, visible, "canceled before start")
	require.NotContains(t, visible, "Turn 2 stopped")
	require.Equal(t, 1, strings.Count(visible, "Steering request"))
	require.Equal(t, 5, strings.Count(visible, "Session suspended"))
	for _, text := range []string{
		"Original request", "Partial answer", "original interrupt fault", "Turn 3 failed", "provider failed",
		"backend_detached", "original drain fault", "retained pane could not close", "backend exited with status 24",
	} {
		require.Contains(t, visible, text)
	}
	for _, hidden := range []string{"\n   stop\n", "idle_ttl", "daemon_shutdown"} {
		require.NotContains(t, visible, hidden)
	}
}

// TestHistoryKeepsAnswerAcrossQueuedInput preserves the prior answer when a queued follow-up was not delivered.
func TestHistoryKeepsAnswerAcrossQueuedInput(t *testing.T) {
	t.Parallel()
	var replay history
	// Arrange an accepted prompt with an observed answer and a separate queued follow-up.
	applyHistoryRecord(&replay, 1, operator.TurnAccepted, new("Original request"))
	var output operator.HistoryEvent
	output.Kind, output.PromptNumber = operator.Output, 1
	output.Payload.Kind, output.Payload.Text = new(operator.Text), new("Observed answer")
	replay.apply(&output)
	applyHistoryRecord(&replay, 2, operator.InputSent, nil)
	applyHistoryRecord(&replay, 2, operator.InputQueued, new("Undelivered input"))

	// Act by completing the original turn and recording the unconfirmed delivery as a failure, not a stop.
	var finished operator.HistoryEvent
	finished.Kind, finished.PromptNumber = operator.TurnFinished, 1
	finished.Payload.Outcome, finished.Payload.Response = new(operator.HistoryCompleted), new("Observed answer")
	replay.apply(&finished)
	applyHistoryRecord(&replay, 2, operator.SteeringFailed, new("Pi did not confirm delivery"))
	replay.format(80, 40, false, testWatchTheme(t))

	// Assert that neither queue metadata nor a separate failure changes the original answer or reports acceptance.
	visible := visibleHistory(replay.rows)
	require.Equal(t, 1, strings.Count(visible, "Observed answer"))
	require.Contains(t, visible, "Pi did not confirm delivery")
	require.NotContains(t, visible, "Prompt · Turn 2")
}

// applyHistoryRecord projects a journal marker whose text is a prompt or a diagnostic detail.
func applyHistoryRecord(h *history, prompt int64, kind operator.HistoryEventKind, text *string) {
	var event operator.HistoryEvent
	event.Kind, event.PromptNumber = kind, prompt
	if kind == operator.TurnAccepted || kind == operator.TurnSteered || kind == operator.InputQueued {
		event.Payload.Prompt = text
	} else {
		event.Payload.Detail = text
	}
	h.apply(&event)
}
