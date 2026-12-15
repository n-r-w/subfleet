//go:build !integration

package history

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
)

// TestHistoryStopsDeliveredSteering marks the delivered prompt and keeps the partial answer and diagnostics.
func TestHistoryStopsDeliveredSteering(t *testing.T) {
	t.Parallel()
	var replay History
	// Arrange an accepted turn and then transfer ownership to the delivered steering prompt.
	applyHistoryRecord(&replay, 1, operator.TurnAccepted, new("Original request"))
	applyHistoryRecord(&replay, 2, operator.InputQueued, new("Steering request"))
	applyHistoryRecord(&replay, 2, operator.TurnSteered, new("Steering request"))
	var output operator.HistoryEvent
	output.Kind, output.PromptNumber = operator.Output, 2
	output.Payload.Kind, output.Payload.Text = new(operator.Text), new("Partial answer")
	replay.Apply(&output)
	reflowBeforeStop := replay.ReflowRevision()

	// Act by stopping the steered turn and releasing its retained runtime. Then record a later failure and suspension.
	var finished operator.HistoryEvent
	finished.Kind, finished.PromptNumber = operator.TurnFinished, 2
	finished.Payload.Outcome, finished.Payload.Detail = new(operator.HistoryStopped), new("original interrupt fault")
	replay.Apply(&finished)
	applyHistoryRecord(&replay, 2, operator.SessionSuspended, new("stop"))
	applyHistoryRecord(&replay, 2, operator.RuntimeReleased, new("stop"))
	applyHistoryRecord(&replay, 3, operator.TurnAccepted, new("Another request"))
	finished.PromptNumber = 3
	finished.Payload.Outcome, finished.Payload.Detail = new(operator.HistoryFailed), new("provider failed")
	replay.Apply(&finished)
	applyHistoryRecord(&replay, 3, operator.SessionSuspended, new("idle_ttl"))
	applyHistoryRecord(&replay, 3, operator.SessionSuspended, new("daemon_shutdown"))
	applyHistoryRecord(&replay, 3, operator.SessionSuspended, new("backend_detached"))
	applyHistoryRecord(&replay, 3, operator.SessionSuspended, new("stop: original drain fault"))
	applyHistoryRecord(&replay, 3, operator.RuntimeCleanupBlocked, new("retained pane could not close"))
	applyHistoryRecord(&replay, 3, operator.ProcessExit, new("backend exited with status 24"))

	// Assert that only the delivered prompt is interrupted, routine release codes stay hidden, and diagnostics survive.
	require.Greater(t, replay.ReflowRevision(), reflowBeforeStop)
	entries := replay.Entries()
	var steeringCount, suspendedCount int
	var allTitles, allDetails []string
	for _, e := range entries {
		if e.Title == "▸  Prompt · Turn 2" {
			require.Equal(t, "interrupted", e.Settlement)
			require.Equal(t, StatusInfo, e.Status)
		}
		if e.Title == "▸  Prompt · Turn 1" {
			require.Empty(t, e.Settlement)
		}
		if e.Detail == "Steering request" {
			steeringCount++
		}
		if e.Title == "■  Session suspended" {
			suspendedCount++
			require.NotContains(t, []string{"stop", "idle_ttl", "daemon_shutdown"}, e.Detail)
		}
		require.NotEqual(t, "canceled before start", e.Settlement)
		require.NotContains(t, e.Title, "Turn 2 stopped")
		allTitles = append(allTitles, e.Title)
		allDetails = append(allDetails, e.Detail)
	}
	require.Equal(t, 1, steeringCount)
	require.Equal(t, 5, suspendedCount)
	require.Contains(t, allTitles, "×  Turn 3 failed")
	for _, want := range []string{
		"Original request", "Partial answer", "original interrupt fault", "provider failed",
		"backend_detached", "stop: original drain fault", "retained pane could not close",
		"backend exited with status 24",
	} {
		require.Contains(t, allDetails, want)
	}
}

// TestHistoryKeepsAnswerAcrossQueuedInput preserves the prior answer when a queued follow-up was not delivered.
func TestHistoryKeepsAnswerAcrossQueuedInput(t *testing.T) {
	t.Parallel()
	var replay History
	// Arrange an accepted prompt with an observed answer and a separate queued follow-up.
	applyHistoryRecord(&replay, 1, operator.TurnAccepted, new("Original request"))
	var output operator.HistoryEvent
	output.Kind, output.PromptNumber = operator.Output, 1
	output.Payload.Kind, output.Payload.Text = new(operator.Text), new("Observed answer")
	replay.Apply(&output)
	applyHistoryRecord(&replay, 2, operator.InputSent, nil)
	applyHistoryRecord(&replay, 2, operator.InputQueued, new("Undelivered input"))

	// Act by completing the original turn and recording the unconfirmed delivery as a failure, not a stop.
	var finished operator.HistoryEvent
	finished.Kind, finished.PromptNumber = operator.TurnFinished, 1
	finished.Payload.Outcome, finished.Payload.Response = new(operator.HistoryCompleted), new("Observed answer")
	replay.Apply(&finished)
	applyHistoryRecord(&replay, 2, operator.SteeringFailed, new("Pi did not confirm delivery"))

	// Assert that neither queue metadata nor a separate failure changes the original answer or reports acceptance.
	var answerCount int
	var foundSteeringErr bool
	for _, e := range replay.Entries() {
		if e.Kind == AnswerEntry && e.Detail == "Observed answer" {
			answerCount++
		}
		if e.Detail == "Pi did not confirm delivery" && e.Status == StatusFailure {
			foundSteeringErr = true
		}
		require.NotContains(t, e.Title, "Prompt · Turn 2")
	}
	require.Equal(t, 1, answerCount)
	require.True(t, foundSteeringErr)
}

// applyHistoryRecord projects a journal marker whose text is a prompt or a diagnostic detail.
func applyHistoryRecord(h *History, prompt int64, kind operator.HistoryEventKind, text *string) {
	var event operator.HistoryEvent
	event.Kind, event.PromptNumber = kind, prompt
	if kind == operator.TurnAccepted || kind == operator.TurnSteered || kind == operator.InputQueued {
		event.Payload.Prompt = text
	} else {
		event.Payload.Detail = text
	}
	h.Apply(&event)
}
