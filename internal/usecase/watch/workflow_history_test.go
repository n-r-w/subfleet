//go:build !integration

package watch

import (
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
)

func testWorkflowHistoryEvent(seq int64, ev *WorkflowEvent) HistoryEvent {
	return HistoryEvent{
		SessionID:    "sf-1",
		Seq:          seq,
		PromptNumber: 1,
		Kind:         EventWorkflow,
		CreatedAt:    ev.CreatedAt,
		Payload: HistoryPayload{
			Args:     nil,
			Detail:   mo.None[string](),
			Failure:  mo.None[Failure](),
			IsError:  mo.None[bool](),
			Kind:     mo.None[HistoryOutputKind](),
			Outcome:  mo.None[HistoryOutcome](),
			Prompt:   mo.None[string](),
			Response: mo.None[string](),
			Subject:  mo.None[string](),
			Text:     mo.None[string](),
			Tool:     mo.None[string](),
			ToolID:   mo.None[string](),
			Workflow: mo.Some(*ev),
		},
	}
}

func testToolHistoryEvent(
	seq int64,
	kind HistoryOutputKind,
	tool, toolID, subject, text string,
	isError mo.Option[bool],
	at time.Time,
) HistoryEvent {
	return HistoryEvent{
		SessionID:    "sf-1",
		Seq:          seq,
		PromptNumber: 1,
		Kind:         EventOutput,
		CreatedAt:    at,
		Payload: HistoryPayload{
			Args:     nil,
			Detail:   mo.None[string](),
			Failure:  mo.None[Failure](),
			IsError:  isError,
			Kind:     mo.Some(kind),
			Outcome:  mo.None[HistoryOutcome](),
			Prompt:   mo.None[string](),
			Response: mo.None[string](),
			Subject:  mo.Some(subject),
			Text:     mo.Some(text),
			Tool:     mo.Some(tool),
			ToolID:   mo.Some(toolID),
			Workflow: mo.None[WorkflowEvent](),
		},
	}
}

// TestHistoryWorkflowEventRendering checks collapsed and expanded cards for every workflow lifecycle kind.
func TestHistoryWorkflowEventRendering(t *testing.T) {
	t.Parallel()

	// Arrange one session history containing initial_workflow, activate, transition, replace, and exit events.
	var h history
	ts := time.Date(2026, 12, 14, 15, 4, 5, 0, time.UTC)
	events := []WorkflowEvent{
		{
			RunID:      "run-init",
			WorkflowID: "subagent-analysis",
			Revision:   1,
			Kind:       WorkflowInitial,
			From:       mo.None[WorkflowStage](),
			To: mo.Some(WorkflowStage{
				ID:      "discover",
				Summary: "Gather relevant code",
			}),
			Ground:              mo.None[string](),
			Basis:               mo.None[string](),
			Reason:              mo.None[string](),
			SuccessorID:         mo.None[string](),
			SuccessorWorkflowID: mo.None[string](),
			SuccessorStage:      mo.None[WorkflowStage](),
			CreatedAt:           ts,
		},
		{
			RunID:      "run-init",
			WorkflowID: "subagent-analysis",
			Revision:   2,
			Kind:       WorkflowTransition,
			From: mo.Some(WorkflowStage{
				ID:      "synthesize",
				Summary: "Synthesize findings and check gaps",
			}),
			To: mo.Some(WorkflowStage{
				ID:      "deliver",
				Summary: "Deliver the verified analysis",
			}),
			Ground:              mo.Some("verified"),
			Basis:               mo.Some("All evidence cross-checked against source files"),
			Reason:              mo.None[string](),
			SuccessorID:         mo.None[string](),
			SuccessorWorkflowID: mo.None[string](),
			SuccessorStage:      mo.None[WorkflowStage](),
			CreatedAt:           ts.Add(time.Minute),
		},
		{
			RunID:      "run-init",
			WorkflowID: "subagent-analysis",
			Revision:   3,
			Kind:       WorkflowReplace,
			From: mo.Some(WorkflowStage{
				ID:      "deliver",
				Summary: "Deliver the verified analysis",
			}),
			To:                  mo.None[WorkflowStage](),
			Ground:              mo.None[string](),
			Basis:               mo.None[string](),
			Reason:              mo.None[string](),
			SuccessorID:         mo.Some("run-fix"),
			SuccessorWorkflowID: mo.Some("bugfix"),
			SuccessorStage: mo.Some(WorkflowStage{
				ID:      "reproduce",
				Summary: "Reproduce the bug",
			}),
			CreatedAt: ts.Add(2 * time.Minute),
		},
		{
			RunID:      "run-fix",
			WorkflowID: "bugfix",
			Revision:   1,
			Kind:       WorkflowActivate,
			From:       mo.None[WorkflowStage](),
			To: mo.Some(WorkflowStage{
				ID:      "reproduce",
				Summary: "Reproduce the bug",
			}),
			Ground:              mo.None[string](),
			Basis:               mo.None[string](),
			Reason:              mo.None[string](),
			SuccessorID:         mo.None[string](),
			SuccessorWorkflowID: mo.None[string](),
			SuccessorStage:      mo.None[WorkflowStage](),
			CreatedAt:           ts.Add(2 * time.Minute),
		},
		{
			RunID:      "run-fix",
			WorkflowID: "bugfix",
			Revision:   2,
			Kind:       WorkflowExit,
			From: mo.Some(WorkflowStage{
				ID:      "reproduce",
				Summary: "Reproduce the bug",
			}),
			To:                  mo.None[WorkflowStage](),
			Ground:              mo.None[string](),
			Basis:               mo.None[string](),
			Reason:              mo.Some("Fix verified and tests green"),
			SuccessorID:         mo.None[string](),
			SuccessorWorkflowID: mo.None[string](),
			SuccessorStage:      mo.None[WorkflowStage](),
			CreatedAt:           ts.Add(3 * time.Minute),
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

// TestHistoryWorkflowDeduplication suppresses successful workflow MCP tool rows across backends while keeping errors.
func TestHistoryWorkflowDeduplication(t *testing.T) {
	t.Parallel()

	ts := time.Date(2026, 12, 14, 15, 10, 0, 0, time.UTC)
	cases := []struct {
		name      string
		tool      string
		subject   string
		afterCard bool
	}{
		{
			name:      "antigravity eager",
			tool:      "mcp_subfleet_workflow_transition",
			subject:   "",
			afterCard: false,
		},
		{
			name:      "antigravity legacy lazy",
			tool:      "execute",
			subject:   "MCP Tool workflow_transition",
			afterCard: false,
		},
		{
			name:      "pi direct",
			tool:      "workflow_transition",
			subject:   "",
			afterCard: false,
		},
		{
			name:      "codex prefixed after workflow event",
			tool:      "mcp__subfleet__workflow_transition",
			subject:   "",
			afterCard: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange a turn with a successful transition, a read-only workflow_list call, and a failed transition.
			var h history
			wfEvent := WorkflowEvent{
				RunID:      "run-1",
				WorkflowID: "review",
				Revision:   2,
				Kind:       WorkflowTransition,
				From: mo.Some(WorkflowStage{
					ID:      "plan",
					Summary: "Plan work",
				}),
				To: mo.Some(WorkflowStage{
					ID:      "done",
					Summary: "Finish work",
				}),
				Ground:              mo.None[string](),
				Basis:               mo.Some("Plan complete"),
				Reason:              mo.None[string](),
				SuccessorID:         mo.None[string](),
				SuccessorWorkflowID: mo.None[string](),
				SuccessorStage:      mo.None[WorkflowStage](),
				CreatedAt:           ts,
			}
			callEvent := testToolHistoryEvent(1, OutputToolCall, tc.tool, "tc-ok", tc.subject, "", mo.None[bool](), ts)
			cardEvent := testWorkflowHistoryEvent(2, &wfEvent)
			resEvent := testToolHistoryEvent(3, OutputToolResult, tc.tool, "tc-ok", "", "ok", mo.Some(false), ts)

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
				OutputToolCall,
				"mcp_subfleet_workflow_list",
				"tc-list",
				"",
				"",
				mo.None[bool](),
				ts,
			)
			listRes := testToolHistoryEvent(
				5,
				OutputToolResult,
				"mcp_subfleet_workflow_list",
				"tc-list",
				"",
				"",
				mo.Some(false),
				ts,
			)
			errCall := testToolHistoryEvent(6, OutputToolCall, tc.tool, "tc-err", tc.subject, "", mo.None[bool](), ts)
			errRes := testToolHistoryEvent(
				7,
				OutputToolResult,
				tc.tool,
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
			require.NotContains(t, got, "✓  "+tc.tool)
			require.Contains(t, got, "✓  mcp_subfleet_workflow_list")
			require.Contains(t, got, "×  "+tc.tool+" failed")
			require.Contains(t, got, "transition unavailable on current route")
		})
	}
}
