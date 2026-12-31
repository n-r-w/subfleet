//go:build !integration

package transcript

import (
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

func emptyFacts() execution.HistoryFacts {
	return execution.HistoryFacts{
		NestedTools:      nil,
		ToolBackground:   mo.None[bool](),
		ToolServer:       mo.None[string](),
		ToolOutput:       mo.None[string](),
		StoppedBy:        mo.None[string](),
		BackendID:        mo.None[string](),
		Prompt:           mo.None[string](),
		OutputKind:       mo.None[execution.OutputKind](),
		Text:             mo.None[string](),
		ToolName:         mo.None[string](),
		ToolCallID:       mo.None[string](),
		ToolSubject:      mo.None[string](),
		ToolArgs:         nil,
		Failed:           mo.None[bool](),
		Outcome:          mo.None[execution.Outcome](),
		Response:         mo.None[string](),
		Failure:          mo.None[execution.HistoryFailure](),
		Detail:           mo.None[string](),
		PaneScreen:       mo.None[string](),
		HandlerID:        mo.None[string](),
		InstalledVersion: mo.None[string](),
		Workflow:         mo.None[workflow.Event](),
	}
}

func makeEvent(
	seq, prompt int64,
	kind execution.EventKind,
	createdAt time.Time,
	facts execution.HistoryFacts,
) execution.HistoryEvent {
	return execution.HistoryEvent{
		SessionID:    "sf-1",
		Seq:          seq,
		PromptNumber: prompt,
		Kind:         kind,
		CreatedAt:    createdAt,
		Facts:        facts,
	}
}

// TestProjectorAll21EventKinds verifies projection of every domain execution.EventKind plus unknown kinds.
func TestProjectorAll21EventKinds(t *testing.T) {
	t.Parallel()

	// Arrange a zero-value projector and a sequence covering all 21 EventKinds and an unknown kind.
	var p Projector
	ts := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)

	// Act & Assert: internal lifecycle markers emit no patches or entries.
	silentKinds := []execution.EventKind{
		execution.BackendBound,
		execution.InputSent,
		execution.LaunchBound,
		execution.RuntimeBound,
		execution.RuntimeReleased,
		execution.CheckpointSaved,
		execution.InterruptIntent,
	}
	for i, kind := range silentKinds {
		res := p.Apply(makeEvent(int64(i+1), 1, kind, ts, emptyFacts()))
		require.Empty(t, res.Patches)
		require.False(t, res.RolesChanged)
	}
	require.Empty(t, p.Entries())

	// Act & Assert: SessionCreated emits SessionStarted.
	res := p.Apply(makeEvent(10, 0, execution.SessionCreated, ts, emptyFacts()))
	require.Len(t, res.Patches, 1)
	require.Equal(t, PatchAppend, res.Patches[0].Op)
	require.Equal(t, SessionStarted, res.Patches[0].Entry.Kind)
	require.Equal(t, StatusNeutral, res.Patches[0].Entry.Status)
	require.Equal(t, execution.SessionCreated, res.Patches[0].Entry.EventKind)
	require.Equal(t, ts, res.Patches[0].Entry.CreatedAt)

	// Act & Assert: TurnAccepted emits Prompt with normalized line endings.
	f := emptyFacts()
	f.Prompt = mo.Some("hello\r\nworld")
	res = p.Apply(makeEvent(11, 1, execution.TurnAccepted, ts, f))
	require.Len(t, res.Patches, 1)
	require.Equal(t, Prompt, res.Patches[0].Entry.Kind)
	require.Equal(t, int64(1), res.Patches[0].Entry.TurnNumber)
	require.Equal(t, "hello\nworld", res.Patches[0].Entry.Text)
	require.Equal(t, StatusInfo, res.Patches[0].Entry.Status)

	// Act & Assert: Output (text, thinking, diagnostic) emits Answer, Thinking, Diagnostic.
	for _, tc := range []struct {
		outKind execution.OutputKind
		want    EntryKind
		status  EntryStatus
		text    string
	}{
		{outKind: execution.Text, want: Answer, status: StatusAssistant, text: "answer\r\nline"},
		{outKind: execution.Thinking, want: Thinking, status: StatusNeutral, text: "reason\r\nstep"},
		{outKind: execution.Diagnostic, want: Diagnostic, status: StatusFailure, text: "stderr\r\nmsg"},
	} {
		of := emptyFacts()
		of.OutputKind = mo.Some(tc.outKind)
		of.Text = mo.Some(tc.text)
		outRes := p.Apply(makeEvent(12, 1, execution.Output, ts, of))
		require.Len(t, outRes.Patches, 1)
		require.Equal(t, PatchAppend, outRes.Patches[0].Op)
		require.Equal(t, tc.want, outRes.Patches[0].Entry.Kind)
		require.Equal(t, tc.status, outRes.Patches[0].Entry.Status)
		require.NotContains(t, outRes.Patches[0].Entry.Text, "\r")
	}

	// Act & Assert: InputQueued stores queued prompt silently, then TurnSteered accepts it.
	qf := emptyFacts()
	qf.Prompt = mo.Some("steered prompt")
	res = p.Apply(makeEvent(15, 2, execution.InputQueued, ts, qf))
	require.Empty(t, res.Patches)
	res = p.Apply(makeEvent(16, 2, execution.TurnSteered, ts, qf))
	require.Len(t, res.Patches, 1)
	require.Equal(t, Prompt, res.Patches[0].Entry.Kind)
	require.Equal(t, int64(2), res.Patches[0].Entry.TurnNumber)
	require.Equal(t, "steered prompt", res.Patches[0].Entry.Text)

	// Act & Assert: WorkflowEvent emits Workflow entry.
	wf := emptyFacts()
	wf.Workflow = mo.Some(workflow.Event{
		RunID:      "run-1",
		WorkflowID: "coding",
		Revision:   1,
		Kind:       workflow.EventInitialWorkflow,
		From:       mo.None[workflow.StageRef](),
		To: mo.Some(workflow.StageRef{
			ID:      "prepare",
			Summary: "Prepare",
		}),
		Ground:            mo.None[string](),
		Basis:             mo.None[string](),
		Reason:            mo.None[string](),
		SuccessorID:       mo.None[string](),
		SuccessorWorkflow: mo.None[string](),
		SuccessorStage:    mo.None[workflow.StageRef](),
		CreatedAt:         ts,
	})
	res = p.Apply(makeEvent(17, 2, execution.WorkflowEvent, ts, wf))
	require.Len(t, res.Patches, 1)
	require.Equal(t, Workflow, res.Patches[0].Entry.Kind)
	require.Equal(t, StatusInfo, res.Patches[0].Entry.Status)
	wfVal, ok := res.Patches[0].Entry.Workflow.Get()
	require.True(t, ok)
	require.Equal(t, "coding", wfVal.WorkflowID)

	// Act & Assert: SessionSuspended hides routine details and preserves fault details.
	for _, tc := range []struct {
		detail string
		want   string
	}{
		{detail: "stop", want: ""},
		{detail: "idle_ttl", want: ""},
		{detail: "daemon_shutdown", want: ""},
		{detail: "backend_detached", want: "backend_detached"},
	} {
		sf := emptyFacts()
		sf.Detail = mo.Some(tc.detail)
		sRes := p.Apply(makeEvent(18, 2, execution.SessionSuspended, ts, sf))
		require.Len(t, sRes.Patches, 1)
		require.Equal(t, SessionSuspended, sRes.Patches[0].Entry.Kind)
		require.Equal(t, tc.want, sRes.Patches[0].Entry.Detail)
		require.Equal(t, StatusNeutral, sRes.Patches[0].Entry.Status)
	}

	// Act & Assert: all 6 lifecycle failure EventKinds emit LifecycleFailure preferring Failure.Message over Detail.
	lifecycleFailures := []execution.EventKind{
		execution.SubmissionFailed,
		execution.ObservationLost,
		execution.SteeringFailed,
		execution.RuntimeCleanupBlocked,
		execution.RuntimeReleaseFailed,
		execution.ProcessExited,
	}
	for idx, kind := range lifecycleFailures {
		lf := emptyFacts()
		lf.Detail = mo.Some("fallback detail")
		if idx == 0 {
			lf.Failure = mo.Some(execution.HistoryFailure{
				Code:           "err",
				Message:        "primary failure message",
				Uncertain:      false,
				MayHaveEffects: mo.None[bool](),
			})
		}
		lRes := p.Apply(makeEvent(int64(25+idx), 2, kind, ts, lf))
		require.Len(t, lRes.Patches, 1)
		require.Equal(t, LifecycleFailure, lRes.Patches[0].Entry.Kind)
		require.Equal(t, kind, lRes.Patches[0].Entry.EventKind)
		require.Equal(t, StatusFailure, lRes.Patches[0].Entry.Status)
		if idx == 0 {
			require.Equal(t, "primary failure message", lRes.Patches[0].Entry.Detail)
		} else {
			require.Equal(t, "fallback detail", lRes.Patches[0].Entry.Detail)
		}
	}

	// Act & Assert: TurnFinished with Completed, Failed, and unknown outcome.
	ff := emptyFacts()
	ff.Outcome = mo.Some(execution.Failed)
	ff.Detail = mo.Some("provider timeout")
	res = p.Apply(makeEvent(40, 2, execution.TurnFinished, ts, ff))
	require.Len(t, res.Patches, 1)
	require.Equal(t, TurnFailed, res.Patches[0].Entry.Kind)
	require.Equal(t, execution.Failed, res.Patches[0].Entry.Outcome)
	require.Equal(t, "provider timeout", res.Patches[0].Entry.Detail)
	require.Equal(t, StatusFailure, res.Patches[0].Entry.Status)

	of := emptyFacts()
	of.Outcome = mo.Some(execution.Outcome("custom_state"))
	res = p.Apply(makeEvent(41, 2, execution.TurnFinished, ts, of))
	require.Len(t, res.Patches, 1)
	require.Equal(t, TurnFinishedOther, res.Patches[0].Entry.Kind)
	require.Equal(t, execution.Outcome("custom_state"), res.Patches[0].Entry.Outcome)
	require.Equal(t, StatusWarning, res.Patches[0].Entry.Status)

	// Act & Assert: unrecognized EventKind emits UnknownEvent.
	uf := emptyFacts()
	uf.Detail = mo.Some("future payload")
	res = p.Apply(makeEvent(42, 2, execution.EventKind("future_kind"), ts, uf))
	require.Len(t, res.Patches, 1)
	require.Equal(t, UnknownEvent, res.Patches[0].Entry.Kind)
	require.Equal(t, execution.EventKind("future_kind"), res.Patches[0].Entry.EventKind)
	require.Equal(t, "future payload", res.Patches[0].Entry.Detail)
	require.Equal(t, StatusNeutral, res.Patches[0].Entry.Status)

	// Assert indices are sequential across all stored entries.
	entries := p.Entries()
	for i, e := range entries {
		require.Equal(t, i, e.Index)
	}
}

// TestProjectorMultiPatchOutcomeStopped verifies answer append, prompt settlement, and interrupt diagnostic.
func TestProjectorMultiPatchOutcomeStopped(t *testing.T) {
	t.Parallel()

	// Arrange an accepted prompt with partial streamed output.
	var p Projector
	ts := time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC)
	pf := emptyFacts()
	pf.Prompt = mo.Some("Investigate bug")
	p.Apply(makeEvent(1, 1, execution.TurnAccepted, ts, pf))

	tf := emptyFacts()
	tf.OutputKind = mo.Some(execution.Text)
	tf.Text = mo.Some("First chunk")
	p.Apply(makeEvent(2, 1, execution.Output, ts, tf))

	// Act by finishing with OutcomeStopped carrying a distinct final response and an interrupt diagnostic.
	ff := emptyFacts()
	ff.Outcome = mo.Some(execution.Stopped)
	ff.Response = mo.Some("Unobserved tail answer")
	ff.Detail = mo.Some("interrupt timed out")
	res := p.Apply(makeEvent(3, 1, execution.TurnFinished, ts, ff))

	// Assert three atomic patches: Append Answer, Update Prompt settlement, Append InterruptDiagnostic.
	require.False(t, res.RolesChanged)
	require.Len(t, res.Patches, 3)

	require.Equal(t, PatchAppend, res.Patches[0].Op)
	require.Equal(t, Answer, res.Patches[0].Entry.Kind)
	require.Equal(t, 2, res.Patches[0].Entry.Index)
	require.Equal(t, "Unobserved tail answer", res.Patches[0].Entry.Text)

	require.Equal(t, PatchUpdate, res.Patches[1].Op)
	require.Equal(t, Prompt, res.Patches[1].Entry.Kind)
	require.Equal(t, 0, res.Patches[1].Entry.Index)
	require.Equal(t, SettlementInterrupted, res.Patches[1].Entry.Settlement)
	require.Equal(t, StatusInfo, res.Patches[1].Entry.Status)

	require.Equal(t, PatchAppend, res.Patches[2].Op)
	require.Equal(t, InterruptDiagnostic, res.Patches[2].Entry.Kind)
	require.Equal(t, 3, res.Patches[2].Entry.Index)
	require.Equal(t, "interrupt timed out", res.Patches[2].Entry.Detail)
	require.Equal(t, StatusFailure, res.Patches[2].Entry.Status)
}

// TestProjectorCanceledQueuedPrompt verifies a queued prompt stopped before acceptance emits one canceled Prompt patch.
func TestProjectorCanceledQueuedPrompt(t *testing.T) {
	t.Parallel()

	// Arrange an input queued for turn 2 without TurnAccepted or TurnSteered.
	var p Projector
	ts := time.Date(2026, 12, 15, 11, 5, 0, 0, time.UTC)
	qf := emptyFacts()
	qf.Prompt = mo.Some("Queued follow-up")
	require.Empty(t, p.Apply(makeEvent(1, 2, execution.InputQueued, ts, qf)).Patches)

	// Act by stopping turn 2 before start.
	ff := emptyFacts()
	ff.Outcome = mo.Some(execution.Stopped)
	res := p.Apply(makeEvent(2, 2, execution.TurnFinished, ts, ff))

	// Assert one PatchAppend with SettlementCanceled and StatusWarning.
	require.Len(t, res.Patches, 1)
	require.Equal(t, PatchAppend, res.Patches[0].Op)
	require.Equal(t, Prompt, res.Patches[0].Entry.Kind)
	require.Equal(t, int64(2), res.Patches[0].Entry.TurnNumber)
	require.Equal(t, "Queued follow-up", res.Patches[0].Entry.Text)
	require.Equal(t, SettlementCanceled, res.Patches[0].Entry.Settlement)
	require.Equal(t, StatusWarning, res.Patches[0].Entry.Status)
}

// TestProjectorDeduplicatesObservedAnswerOnCompletion verifies completed turns do not duplicate streamed answers.
func TestProjectorDeduplicatesObservedAnswerOnCompletion(t *testing.T) {
	t.Parallel()

	// Arrange an accepted prompt with two streamed text chunks.
	var p Projector
	ts := time.Date(2026, 12, 15, 11, 10, 0, 0, time.UTC)
	pf := emptyFacts()
	pf.Prompt = mo.Some("Summarize")
	p.Apply(makeEvent(1, 1, execution.TurnAccepted, ts, pf))

	t1 := emptyFacts()
	t1.OutputKind = mo.Some(execution.Text)
	t1.Text = mo.Some("Part 1")
	p.Apply(makeEvent(2, 1, execution.Output, ts, t1))

	t2 := emptyFacts()
	t2.OutputKind = mo.Some(execution.Text)
	t2.Text = mo.Some("Part 2")
	p.Apply(makeEvent(3, 1, execution.Output, ts, t2))

	// Act by completing with the already-observed final chunk.
	ff := emptyFacts()
	ff.Outcome = mo.Some(execution.Completed)
	ff.Response = mo.Some("Part 2")
	res := p.Apply(makeEvent(4, 1, execution.TurnFinished, ts, ff))

	// Assert zero patches are emitted because the answer was already observed.
	require.Empty(t, res.Patches)
	require.Len(t, p.Entries(), 3)
}

// TestProjectorToolCorrelationAndResultDeduplication checks tool call/result pairing and detail promotion.
func TestProjectorToolCorrelationAndResultDeduplication(t *testing.T) {
	t.Parallel()

	// Arrange two turns reusing the same native tool call ID.
	var p Projector
	ts := time.Date(2026, 12, 15, 11, 20, 0, 0, time.UTC)

	c1 := emptyFacts()
	c1.OutputKind = mo.Some(execution.ToolCall)
	c1.ToolName = mo.Some("first")
	c1.ToolCallID = mo.Some("shared-id")
	c1.ToolSubject = mo.Some("cmd-1\r\n  continued")
	c1.ToolArgs = map[string]any{"command": "run"}
	// Act by observing the first call before any result.
	r1 := p.Apply(makeEvent(1, 1, execution.Output, ts, c1))
	// Assert the pending entry has no completion time.
	require.Len(t, r1.Patches, 1)
	require.True(t, r1.Patches[0].Entry.CompletedAt.IsNone())
	require.Equal(t, ToolPending, r1.Patches[0].Entry.ToolState)
	require.Equal(t, "first", r1.Patches[0].Entry.ToolName)

	// Act by confirming the first call moved to the background without repeating its inputs.
	background := emptyFacts()
	background.OutputKind = mo.Some(execution.ToolCall)
	background.ToolCallID = c1.ToolCallID
	background.ToolBackground = mo.Some(true)
	confirmation := p.Apply(makeEvent(2, 1, execution.Output, ts.Add(time.Second), background))
	// Assert the same pending row retains its original start and inputs.
	require.Len(t, confirmation.Patches, 1)
	require.Equal(t, PatchUpdate, confirmation.Patches[0].Op)
	require.Equal(t, r1.Patches[0].Entry.Index, confirmation.Patches[0].Entry.Index)
	require.Equal(t, ts, confirmation.Patches[0].Entry.CreatedAt)
	require.Equal(t, "cmd-1\n  continued", confirmation.Patches[0].Entry.Subject)
	require.Equal(t, r1.Patches[0].Entry.ToolArgs, confirmation.Patches[0].Entry.ToolArgs)
	require.True(t, confirmation.Patches[0].Entry.ToolBackground)
	require.True(t, confirmation.Patches[0].Entry.CompletedAt.IsNone())

	c2 := emptyFacts()
	c2.OutputKind = mo.Some(execution.ToolCall)
	c2.ToolName = mo.Some("second")
	c2.ToolCallID = mo.Some("shared-id")
	p.Apply(makeEvent(2, 2, execution.Output, ts, c2))

	// Act by settling turn 1 as failed and turn 2 as succeeded without ToolName on results.
	res1 := emptyFacts()
	res1.OutputKind = mo.Some(execution.ToolResult)
	res1.ToolCallID = mo.Some("shared-id")
	res1.Failed = mo.Some(true)
	res1.Text = mo.Some("boom")
	completed := ts.Add(time.Second)
	out1 := p.Apply(makeEvent(3, 1, execution.Output, completed, res1))

	res2 := emptyFacts()
	res2.OutputKind = mo.Some(execution.ToolResult)
	res2.ToolCallID = mo.Some("shared-id")
	res2.Failed = mo.Some(false)
	res2.Text = mo.Some("ok output")
	out2 := p.Apply(makeEvent(4, 2, execution.Output, completed, res2))

	// Assert each result updated its matching turn's entry in place and preserved original ToolName.
	require.Len(t, out1.Patches, 1)
	require.Equal(t, PatchUpdate, out1.Patches[0].Op)
	require.Equal(t, 0, out1.Patches[0].Entry.Index)
	require.Equal(t, "first", out1.Patches[0].Entry.ToolName)
	require.Equal(t, ToolFailed, out1.Patches[0].Entry.ToolState)
	require.Equal(t, StatusFailure, out1.Patches[0].Entry.Status)
	require.Equal(t, "boom", out1.Patches[0].Entry.Result)
	require.Equal(t, "cmd-1\n  continued", out1.Patches[0].Entry.Subject)
	require.Equal(t, ts, out1.Patches[0].Entry.CreatedAt)
	require.Equal(t, mo.Some(completed), out1.Patches[0].Entry.CompletedAt)

	require.Len(t, out2.Patches, 1)
	require.Equal(t, PatchUpdate, out2.Patches[0].Op)
	require.Equal(t, 1, out2.Patches[0].Entry.Index)
	require.Equal(t, "second", out2.Patches[0].Entry.ToolName)
	require.Equal(t, ToolSucceeded, out2.Patches[0].Entry.ToolState)
	require.Equal(t, StatusSuccess, out2.Patches[0].Entry.Status)
	require.Equal(t, "ok output", out2.Patches[0].Entry.Detail)
	require.Empty(t, out2.Patches[0].Entry.Result)
	require.True(t, out2.Patches[0].Entry.SoleResult)

	// Act by correcting the paired result and observing an orphan result with the same ID in a third turn.
	corrected := completed.Add(time.Second)
	pairedCorrection := p.Apply(makeEvent(5, 2, execution.Output, corrected, res1))
	orphan := p.Apply(makeEvent(6, 3, execution.Output, completed, res2))
	orphanCorrection := p.Apply(makeEvent(7, 3, execution.Output, corrected, res1))
	// Assert only the paired correction has a completion time; neither correction moves the entry start.
	require.Equal(t, ts, pairedCorrection.Patches[0].Entry.CreatedAt)
	require.Equal(t, mo.Some(corrected), pairedCorrection.Patches[0].Entry.CompletedAt)
	require.Empty(t, pairedCorrection.Patches[0].Entry.Detail)
	require.False(t, pairedCorrection.Patches[0].Entry.SoleResult)
	require.Equal(t, "boom", pairedCorrection.Patches[0].Entry.Result)
	require.True(t, orphan.Patches[0].Entry.CompletedAt.IsNone())
	require.Equal(t, PatchUpdate, orphanCorrection.Patches[0].Op)
	require.Equal(t, completed, orphanCorrection.Patches[0].Entry.CreatedAt)
	require.True(t, orphanCorrection.Patches[0].Entry.CompletedAt.IsNone())

	// Act by replaying a confirmation after the first result is already settled.
	late := p.Apply(makeEvent(8, 1, execution.Output, corrected, background))
	// Assert the replay does not add a row or overwrite the settled call.
	require.Empty(t, late.Patches)
}
