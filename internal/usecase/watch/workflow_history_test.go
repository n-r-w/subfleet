//go:build !integration

package watch

import (
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

func testWorkflowHistoryEvent(seq int64, ev *workflow.Event) execution.HistoryEvent {
	return execution.HistoryEvent{
		SessionID:    "sf-1",
		Seq:          seq,
		PromptNumber: 1,
		Kind:         execution.WorkflowEvent,
		CreatedAt:    ev.CreatedAt,
		Facts: execution.HistoryFacts{
			ToolServer:       mo.None[string](),
			ToolOutput:       mo.None[string](),
			StoppedBy:        mo.None[string](),
			BackendID:        mo.None[string](),
			PaneScreen:       mo.None[string](),
			HandlerID:        mo.None[string](),
			InstalledVersion: mo.None[string](),
			ToolArgs:         nil,
			Detail:           mo.None[string](),
			Failure:          mo.None[execution.HistoryFailure](),
			Failed:           mo.None[bool](),
			OutputKind:       mo.None[execution.OutputKind](),
			Outcome:          mo.None[execution.Outcome](),
			Prompt:           mo.None[string](),
			Response:         mo.None[string](),
			ToolSubject:      mo.None[string](),
			Text:             mo.None[string](),
			ToolName:         mo.None[string](),
			ToolCallID:       mo.None[string](),
			Workflow:         mo.Some(*ev),
		},
	}
}

func testToolHistoryEvent(
	seq int64,
	kind execution.OutputKind,
	tool, toolID, subject, text string,
	isError mo.Option[bool],
	at time.Time,
) execution.HistoryEvent {
	facts := testToolFacts(kind, tool, toolID, subject, text, nil, isError)
	facts.ToolServer = mo.Some("subfleet")
	return execution.HistoryEvent{
		SessionID:    "sf-1",
		Seq:          seq,
		PromptNumber: 1,
		Kind:         execution.Output,
		CreatedAt:    at,
		Facts:        facts,
	}
}

// TestHistoryWorkflowEventRendering checks collapsed and expanded cards for every workflow lifecycle kind.
func TestHistoryWorkflowEventRendering(t *testing.T) {
	t.Parallel()

	// Arrange one session history containing initial_workflow, activate, transition, replace, and exit events.
	var h history
	ts := time.Date(2026, 12, 14, 15, 4, 5, 0, time.UTC)
	events := []workflow.Event{
		{
			RunID:      "run-init",
			WorkflowID: "subagent-analysis",
			Revision:   1,
			Kind:       workflow.EventInitialWorkflow,
			From:       mo.None[workflow.StageRef](),
			To: mo.Some(workflow.StageRef{
				ID:      "discover",
				Summary: "Gather relevant code",
			}),
			Ground:            mo.None[string](),
			Basis:             mo.None[string](),
			Reason:            mo.None[string](),
			SuccessorID:       mo.None[string](),
			SuccessorWorkflow: mo.None[string](),
			SuccessorStage:    mo.None[workflow.StageRef](),
			CreatedAt:         ts,
		},
		{
			RunID:      "run-init",
			WorkflowID: "subagent-analysis",
			Revision:   2,
			Kind:       workflow.EventTransition,
			From: mo.Some(workflow.StageRef{
				ID:      "synthesize",
				Summary: "Synthesize findings and check gaps",
			}),
			To: mo.Some(workflow.StageRef{
				ID:      "deliver",
				Summary: "Deliver the verified analysis",
			}),
			Ground:            mo.Some("verified"),
			Basis:             mo.Some("All evidence cross-checked against source files"),
			Reason:            mo.None[string](),
			SuccessorID:       mo.None[string](),
			SuccessorWorkflow: mo.None[string](),
			SuccessorStage:    mo.None[workflow.StageRef](),
			CreatedAt:         ts.Add(time.Minute),
		},
		{
			RunID:      "run-init",
			WorkflowID: "subagent-analysis",
			Revision:   3,
			Kind:       workflow.EventReplace,
			From: mo.Some(workflow.StageRef{
				ID:      "deliver",
				Summary: "Deliver the verified analysis",
			}),
			To:                mo.None[workflow.StageRef](),
			Ground:            mo.None[string](),
			Basis:             mo.None[string](),
			Reason:            mo.None[string](),
			SuccessorID:       mo.Some("run-fix"),
			SuccessorWorkflow: mo.Some("bugfix"),
			SuccessorStage: mo.Some(workflow.StageRef{
				ID:      "reproduce",
				Summary: "Reproduce the bug",
			}),
			CreatedAt: ts.Add(2 * time.Minute),
		},
		{
			RunID:      "run-fix",
			WorkflowID: "bugfix",
			Revision:   1,
			Kind:       workflow.EventActivate,
			From:       mo.None[workflow.StageRef](),
			To: mo.Some(workflow.StageRef{
				ID:      "reproduce",
				Summary: "Reproduce the bug",
			}),
			Ground:            mo.None[string](),
			Basis:             mo.None[string](),
			Reason:            mo.None[string](),
			SuccessorID:       mo.None[string](),
			SuccessorWorkflow: mo.None[string](),
			SuccessorStage:    mo.None[workflow.StageRef](),
			CreatedAt:         ts.Add(2 * time.Minute),
		},
		{
			RunID:      "run-fix",
			WorkflowID: "bugfix",
			Revision:   2,
			Kind:       workflow.EventExit,
			From: mo.Some(workflow.StageRef{
				ID:      "reproduce",
				Summary: "Reproduce the bug",
			}),
			To:                mo.None[workflow.StageRef](),
			Ground:            mo.None[string](),
			Basis:             mo.None[string](),
			Reason:            mo.Some("Fix verified and tests green"),
			SuccessorID:       mo.None[string](),
			SuccessorWorkflow: mo.None[string](),
			SuccessorStage:    mo.None[workflow.StageRef](),
			CreatedAt:         ts.Add(3 * time.Minute),
		},
	}
	for i := range events {
		ev := testWorkflowHistoryEvent(int64(i+1), &events[i])
		h.Apply(&ev)
	}

	// Act by formatting the transcript in collapsed mode first.
	collapsed := renderTestHistory(t, &h, 100, false)

	// Assert compact cards show workflow names, stages, and exit reason without verbose basis or run IDs.
	for _, want := range []string{
		"initial_workflow · subagent-analysis",
		"Stage: discover · Gather relevant code",
		"workflow_transition · subagent-analysis",
		"From: synthesize · Synthesize findings and check gaps",
		"To: deliver · Deliver the verified analysis",
		"workflow_replace · subagent-analysis → bugfix",
		"From: subagent-analysis / deliver · Deliver the verified analysis",
		"To: bugfix / reproduce · Reproduce the bug",
		"workflow_activate · bugfix",
		"workflow_exit · bugfix",
		"Reason: Fix verified and tests green",
	} {
		require.Contains(t, collapsed, want)
	}
	for _, hidden := range []string{"Basis:", "Ground:", "Run: run-init", "Successor: run-fix"} {
		require.NotContains(t, collapsed, hidden)
	}

	// Act by expanding the same history with p.
	expanded := renderTestHistory(t, &h, 100, true)

	// Assert expanded mode exposes basis, ground, run ID, revision, and successor details.
	for _, want := range []string{
		"Ground: verified",
		"Basis: All evidence cross-checked against source files",
		"Run: run-init · r2",
		"Successor: run-fix",
		"Run: run-fix · r2",
	} {
		require.Contains(t, expanded, want)
	}
}

// TestHistoryWorkflowDeduplication suppresses matched workflow calls in either order, keeping failed and read rows.
func TestHistoryWorkflowDeduplication(t *testing.T) {
	t.Parallel()

	ts := time.Date(2026, 12, 14, 15, 10, 0, 0, time.UTC)
	cases := []struct {
		name      string
		afterCard bool
	}{
		{name: "call first", afterCard: false},
		{name: "card first", afterCard: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange a turn with a successful transition, a read-only workflow_list call, and a failed transition.
			var h history
			wfEvent := workflow.Event{
				RunID:      "run-1",
				WorkflowID: "review",
				Revision:   2,
				Kind:       workflow.EventTransition,
				From: mo.Some(workflow.StageRef{
					ID:      "plan",
					Summary: "Plan work",
				}),
				To: mo.Some(workflow.StageRef{
					ID:      "done",
					Summary: "Finish work",
				}),
				Ground:            mo.None[string](),
				Basis:             mo.Some("Plan complete"),
				Reason:            mo.None[string](),
				SuccessorID:       mo.None[string](),
				SuccessorWorkflow: mo.None[string](),
				SuccessorStage:    mo.None[workflow.StageRef](),
				CreatedAt:         ts,
			}
			callEvent := testToolHistoryEvent(
				1,
				execution.ToolCall,
				"workflow_transition",
				"tc-ok",
				"",
				"",
				mo.None[bool](),
				ts,
			)
			cardEvent := testWorkflowHistoryEvent(2, &wfEvent)
			resEvent := testToolHistoryEvent(
				3,
				execution.ToolResult,
				"workflow_transition",
				"tc-ok",
				"",
				"ok",
				mo.Some(false),
				ts,
			)

			// Act by applying the events in the case's order, plus a workflow_list call and a failed transition.
			if tc.afterCard {
				h.Apply(&cardEvent)
				h.Apply(&callEvent)
				h.Apply(&resEvent)
			} else {
				h.Apply(&callEvent)
				h.Apply(&cardEvent)
				h.Apply(&resEvent)
			}
			listCall := testToolHistoryEvent(
				4,
				execution.ToolCall,
				"workflow_list",
				"tc-list",
				"",
				"",
				mo.None[bool](),
				ts,
			)
			listRes := testToolHistoryEvent(
				5,
				execution.ToolResult,
				"workflow_list",
				"tc-list",
				"",
				`{"workflows":[]}`,
				mo.Some(false),
				ts,
			)
			errCall := testToolHistoryEvent(
				6,
				execution.ToolCall,
				"workflow_transition",
				"tc-err",
				"",
				"",
				mo.None[bool](),
				ts,
			)
			errRes := testToolHistoryEvent(
				7,
				execution.ToolResult,
				"workflow_transition",
				"tc-err",
				"",
				"transition unavailable on current route",
				mo.Some(true),
				ts,
			)
			h.Apply(&listCall)
			h.Apply(&listRes)
			h.Apply(&errCall)
			h.Apply(&errRes)

			// Assert the workflow card appears, the successful raw tool row is suppressed, and list + error stay visible.
			got := renderTestHistory(t, &h, 100, false)
			require.Contains(t, got, "workflow_transition · review")
			require.Contains(t, got, "From: plan · Plan work")
			require.Contains(t, got, "To: done · Finish work")
			require.NotContains(t, got, "✓  workflow_transition")
			require.Contains(t, got, "◆  workflow_list")
			require.Contains(t, got, "×  workflow_transition failed")
			require.Contains(t, got, "transition unavailable on current route")
		})
	}
}

// TestHistoryWorkflowReadRendering keeps workflow read cards actionable without exposing run mechanics.
func TestHistoryWorkflowReadRendering(t *testing.T) {
	t.Parallel()
	const runID = "opaque-run-1234"
	const revision = "913571"
	// Arrange pending, succeeded and failed read operations with known canonical identity.
	var h history
	at := time.UnixMilli(1)
	inspect := testToolHistoryEvent(1, execution.ToolCall, "workflow_inspect", "inspect", "", "", mo.None[bool](), at)
	inspect.Facts.ToolArgs = map[string]any{"run_id": runID}
	find := testToolHistoryEvent(2, execution.ToolResult, "workflow_find", "find", "",
		`{"runs":[{"run_id":"`+runID+`","workflow_id":"review","stage_id":"plan","cwd":"/repo"}]}`, mo.Some(false), at)
	list := testToolHistoryEvent(3, execution.ToolResult, "workflow_list", "list", "",
		`{"error":"definitions unavailable"}`, mo.Some(true), at)
	// Act by rendering the three calls, first with inspect still pending.
	h.Apply(&inspect)
	h.Apply(&find)
	h.Apply(&list)
	pending := renderTestHistory(t, &h, 80, false)
	// Assert compact headings distinguish pending, found, and failed states.
	require.Contains(t, pending, "◆  workflow_inspect · pending")
	require.Contains(t, pending, "◆  workflow_find · 1 matching run")
	require.Contains(t, pending, "◆  workflow_list · failed")
	require.NotContains(t, pending, runID)

	// Act by settling inspect, then rendering at two widths with and without details.
	settled := testToolHistoryEvent(
		4,
		execution.ToolResult,
		"workflow_inspect",
		"inspect",
		"",
		"raw envelope",
		mo.Some(false),
		at,
	)
	settled.Facts.ToolOutput = mo.Some(
		`{"run_id":"` + runID + `","workflow_id":"review","revision":` + revision +
			`,"stage":{"id":"plan","goal":"Plan work"}}`,
	)
	h.Apply(&settled)
	folded := renderTestHistory(t, &h, 75, false)
	expanded := renderTestHistory(t, &h, 110, true)
	// Assert review's meaningful fields and error are shown without run ID, revision or the raw envelope.
	require.Contains(t, folded, "◆  workflow_inspect · review")
	require.Contains(t, expanded, "Stage: plan · Plan work")
	require.Contains(t, expanded, "definitions unavailable")
	for _, frame := range []string{folded, expanded} {
		require.NotContains(t, frame, runID)
		require.NotContains(t, frame, revision)
		require.NotContains(t, frame, "raw envelope")
	}

	// Act by rendering distinct inspect replies with malformed JSON and useful fallback prose.
	truncated := testToolHistoryEvent(5, execution.ToolResult, "workflow_inspect", "truncated", "",
		`{"run_id":"`+runID+`","revision":`+revision+`,`, mo.Some(false), at)
	prose := testToolHistoryEvent(6, execution.ToolResult, "workflow_inspect", "prose", "",
		"See the revision notes.", mo.Some(false), at)
	h.Apply(&truncated)
	h.Apply(&prose)
	expanded = renderTestHistory(t, &h, 110, true)

	// Assert only the useful fallback and genuine failure display.
	require.Contains(t, expanded, "See the revision notes.")
	require.Contains(t, expanded, "definitions unavailable")
	require.NotContains(t, expanded, runID)
	require.NotContains(t, expanded, revision)
}
