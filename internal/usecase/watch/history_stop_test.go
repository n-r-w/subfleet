//go:build !integration

package watch

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/controller/watch/viewdata"
)

// TestHistoryStopsDeliveredSteering marks the delivered prompt and keeps the partial answer and diagnostics.
func TestHistoryStopsDeliveredSteering(t *testing.T) {
	t.Parallel()
	var replay history
	// Arrange an accepted turn and then transfer ownership to the delivered steering prompt.
	applyHistoryRecord(&replay, 1, EventTurnAccepted, mo.Some("Original request"))
	applyHistoryRecord(&replay, 2, EventInputQueued, mo.Some("Steering request"))
	applyHistoryRecord(&replay, 2, EventTurnSteered, mo.Some("Steering request"))
	var output HistoryEvent
	output.Kind, output.PromptNumber = EventOutput, 2
	output.Payload.Kind, output.Payload.Text = mo.Some(OutputText), mo.Some("Partial answer")
	replay.Apply(&output)
	reflowBeforeStop := replay.ReflowRevision()

	// Act by stopping the steered turn and releasing its retained runtime. Then record a later failure and suspension.
	var finished HistoryEvent
	finished.Kind, finished.PromptNumber = EventTurnFinished, 2
	finished.Payload.Outcome, finished.Payload.Detail = mo.Some(OutcomeStopped), mo.Some("original interrupt fault")
	replay.Apply(&finished)
	applyHistoryRecord(&replay, 2, EventSessionSuspended, mo.Some("stop"))
	applyHistoryRecord(&replay, 2, EventRuntimeReleased, mo.Some("stop"))
	applyHistoryRecord(&replay, 3, EventTurnAccepted, mo.Some("Another request"))
	finished.PromptNumber = 3
	finished.Payload.Outcome, finished.Payload.Detail = mo.Some(OutcomeFailed), mo.Some("provider failed")
	replay.Apply(&finished)
	applyHistoryRecord(&replay, 3, EventSessionSuspended, mo.Some("idle_ttl"))
	applyHistoryRecord(&replay, 3, EventSessionSuspended, mo.Some("daemon_shutdown"))
	applyHistoryRecord(&replay, 3, EventSessionSuspended, mo.Some("backend_detached"))
	applyHistoryRecord(&replay, 3, EventSessionSuspended, mo.Some("stop: original drain fault"))
	applyHistoryRecord(&replay, 3, EventRuntimeCleanupBlocked, mo.Some("retained pane could not close"))
	applyHistoryRecord(&replay, 3, EventProcessExit, mo.Some("backend exited with status 24"))

	// Assert that only the delivered prompt is interrupted, routine release codes stay hidden, and diagnostics survive.
	require.Greater(t, replay.ReflowRevision(), reflowBeforeStop)
	entries := replay.Entries()
	var steeringCount, suspendedCount int
	var allTitles, allDetails []string
	for _, e := range entries {
		if e.Title == "▸  Prompt · Turn 2" {
			require.Equal(t, "interrupted", e.Settlement)
			require.Equal(t, viewdata.StatusInfo, e.Status)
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
	var replay history
	// Arrange an accepted prompt with an observed answer and a separate queued follow-up.
	applyHistoryRecord(&replay, 1, EventTurnAccepted, mo.Some("Original request"))
	var output HistoryEvent
	output.Kind, output.PromptNumber = EventOutput, 1
	output.Payload.Kind, output.Payload.Text = mo.Some(OutputText), mo.Some("Observed answer")
	replay.Apply(&output)
	applyHistoryRecord(&replay, 2, EventInputSent, mo.None[string]())
	applyHistoryRecord(&replay, 2, EventInputQueued, mo.Some("Undelivered input"))

	// Act by completing the original turn and recording the unconfirmed delivery as a failure, not a stop.
	var finished HistoryEvent
	finished.Kind, finished.PromptNumber = EventTurnFinished, 1
	finished.Payload.Outcome, finished.Payload.Response = mo.Some(OutcomeCompleted), mo.Some("Observed answer")
	replay.Apply(&finished)
	applyHistoryRecord(&replay, 2, EventSteeringFailed, mo.Some("Pi did not confirm delivery"))

	// Assert that neither queue metadata nor a separate failure changes the original answer or reports acceptance.
	var answerCount int
	var foundSteeringErr bool
	for _, e := range replay.Entries() {
		if e.Kind == viewdata.AnswerEntry && e.Detail == "Observed answer" {
			answerCount++
		}
		if e.Detail == "Pi did not confirm delivery" && e.Status == viewdata.StatusFailure {
			foundSteeringErr = true
		}
		require.NotContains(t, e.Title, "Prompt · Turn 2")
	}
	require.Equal(t, 1, answerCount)
	require.True(t, foundSteeringErr)
}

// applyHistoryRecord projects a journal marker whose text is a prompt or a diagnostic detail.
func applyHistoryRecord(h *history, prompt int64, kind HistoryEventKind, text mo.Option[string]) {
	var event HistoryEvent
	event.Kind, event.PromptNumber = kind, prompt
	if kind == EventTurnAccepted || kind == EventTurnSteered || kind == EventInputQueued {
		event.Payload.Prompt = text
	} else {
		event.Payload.Detail = text
	}
	h.Apply(&event)
}
