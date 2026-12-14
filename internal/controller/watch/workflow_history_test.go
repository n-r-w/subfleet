//go:build !integration

package watch

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
)

func testWorkflowHistoryEvent(seq int64, ev *operator.WorkflowEvent) operator.HistoryEvent {
	return operator.HistoryEvent{
		SessionId:    "sf-1",
		Seq:          seq,
		PromptNumber: 1,
		Kind:         operator.Workflow,
		CreatedAt:    ev.CreatedAt,
		Payload: operator.HistoryPayload{
			Args:             nil,
			BackendSessionId: nil,
			Detail:           nil,
			Failure:          nil,
			HandlerId:        nil,
			InstalledVersion: nil,
			IsError:          nil,
			Kind:             nil,
			Outcome:          nil,
			PaneScreen:       nil,
			Prompt:           nil,
			Response:         nil,
			Subject:          nil,
			Text:             nil,
			Tool:             nil,
			ToolId:           nil,
			Workflow:         ev,
		},
	}
}

func testToolHistoryEvent(
	seq int64,
	kind operator.HistoryOutputKind,
	tool, toolID, subject, text string,
	isError *bool,
	at time.Time,
) operator.HistoryEvent {
	return operator.HistoryEvent{
		SessionId:    "sf-1",
		Seq:          seq,
		PromptNumber: 1,
		Kind:         operator.Output,
		CreatedAt:    at,
		Payload: operator.HistoryPayload{
			Args:             nil,
			BackendSessionId: nil,
			Detail:           nil,
			Failure:          nil,
			HandlerId:        nil,
			InstalledVersion: nil,
			IsError:          isError,
			Kind:             &kind,
			Outcome:          nil,
			PaneScreen:       nil,
			Prompt:           nil,
			Response:         nil,
			Subject:          new(subject),
			Text:             new(text),
			Tool:             new(tool),
			ToolId:           new(toolID),
			Workflow:         nil,
		},
	}
}

// TestHistoryWorkflowEventRendering checks collapsed and expanded cards for every workflow lifecycle kind.
func TestHistoryWorkflowEventRendering(t *testing.T) {
	t.Parallel()

	// Arrange one session history containing initial_workflow, activate, transition, replace, and exit events.
	var h history
	ts := time.Date(2026, 12, 14, 15, 4, 5, 0, time.UTC)
	events := []operator.WorkflowEvent{
		{
			RunId:      "run-init",
			WorkflowId: "subagent-analysis",
			Revision:   1,
			Kind:       operator.InitialWorkflow,
			From:       nil,
			To: &operator.WorkflowStage{
				Id:      "discover",
				Summary: "Gather relevant code",
			},
			Ground:              nil,
			Basis:               nil,
			Reason:              nil,
			SuccessorId:         nil,
			SuccessorWorkflowId: nil,
			SuccessorStage:      nil,
			CreatedAt:           ts,
		},
		{
			RunId:      "run-init",
			WorkflowId: "subagent-analysis",
			Revision:   2,
			Kind:       operator.Transition,
			From: &operator.WorkflowStage{
				Id:      "synthesize",
				Summary: "Synthesize findings and check gaps",
			},
			To: &operator.WorkflowStage{
				Id:      "deliver",
				Summary: "Deliver the verified analysis",
			},
			Ground:              new("verified"),
			Basis:               new("All evidence cross-checked against source files"),
			Reason:              nil,
			SuccessorId:         nil,
			SuccessorWorkflowId: nil,
			SuccessorStage:      nil,
			CreatedAt:           ts.Add(time.Minute),
		},
		{
			RunId:      "run-init",
			WorkflowId: "subagent-analysis",
			Revision:   3,
			Kind:       operator.Replace,
			From: &operator.WorkflowStage{
				Id:      "deliver",
				Summary: "Deliver the verified analysis",
			},
			To:                  nil,
			Ground:              nil,
			Basis:               nil,
			Reason:              nil,
			SuccessorId:         new("run-fix"),
			SuccessorWorkflowId: new("bugfix"),
			SuccessorStage: &operator.WorkflowStage{
				Id:      "reproduce",
				Summary: "Reproduce the bug",
			},
			CreatedAt: ts.Add(2 * time.Minute),
		},
		{
			RunId:      "run-fix",
			WorkflowId: "bugfix",
			Revision:   1,
			Kind:       operator.Activate,
			From:       nil,
			To: &operator.WorkflowStage{
				Id:      "reproduce",
				Summary: "Reproduce the bug",
			},
			Ground:              nil,
			Basis:               nil,
			Reason:              nil,
			SuccessorId:         nil,
			SuccessorWorkflowId: nil,
			SuccessorStage:      nil,
			CreatedAt:           ts.Add(2 * time.Minute),
		},
		{
			RunId:      "run-fix",
			WorkflowId: "bugfix",
			Revision:   2,
			Kind:       operator.Exit,
			From: &operator.WorkflowStage{
				Id:      "reproduce",
				Summary: "Reproduce the bug",
			},
			To:                  nil,
			Ground:              nil,
			Basis:               nil,
			Reason:              new("Fix verified and tests green"),
			SuccessorId:         nil,
			SuccessorWorkflowId: nil,
			SuccessorStage:      nil,
			CreatedAt:           ts.Add(3 * time.Minute),
		},
	}
	for i := range events {
		ev := testWorkflowHistoryEvent(int64(i+1), &events[i])
		h.apply(&ev)
	}

	// Act by formatting the transcript in collapsed mode first.
	theme := testWatchTheme(t)
	h.format(100, 40, false, theme)
	collapsed := visibleHistory(h.rows)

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
	h.width = 0
	h.format(100, 40, true, theme)
	expanded := visibleHistory(h.rows)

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
			wfEvent := operator.WorkflowEvent{
				RunId:      "run-1",
				WorkflowId: "review",
				Revision:   2,
				Kind:       operator.Transition,
				From: &operator.WorkflowStage{
					Id:      "plan",
					Summary: "Plan work",
				},
				To: &operator.WorkflowStage{
					Id:      "done",
					Summary: "Finish work",
				},
				Ground:              nil,
				Basis:               new("Plan complete"),
				Reason:              nil,
				SuccessorId:         nil,
				SuccessorWorkflowId: nil,
				SuccessorStage:      nil,
				CreatedAt:           ts,
			}
			callEvent := testToolHistoryEvent(1, operator.ToolCall, tc.tool, "tc-ok", tc.subject, "", nil, ts)
			cardEvent := testWorkflowHistoryEvent(2, &wfEvent)
			resEvent := testToolHistoryEvent(3, operator.ToolResult, tc.tool, "tc-ok", "", "ok", new(false), ts)

			// Act by applying the events in the case's order, plus a workflow_list call and a failed transition.
			if tc.afterCard {
				h.apply(&cardEvent)
				h.apply(&callEvent)
				h.apply(&resEvent)
			} else {
				h.apply(&callEvent)
				h.apply(&cardEvent)
				h.apply(&resEvent)
			}
			listCall := testToolHistoryEvent(
				4,
				operator.ToolCall,
				"mcp_subfleet_workflow_list",
				"tc-list",
				"",
				"",
				nil,
				ts,
			)
			listRes := testToolHistoryEvent(
				5,
				operator.ToolResult,
				"mcp_subfleet_workflow_list",
				"tc-list",
				"",
				"",
				new(false),
				ts,
			)
			errCall := testToolHistoryEvent(6, operator.ToolCall, tc.tool, "tc-err", tc.subject, "", nil, ts)
			errRes := testToolHistoryEvent(
				7,
				operator.ToolResult,
				tc.tool,
				"tc-err",
				"",
				"transition unavailable on current route",
				new(true),
				ts,
			)
			h.apply(&listCall)
			h.apply(&listRes)
			h.apply(&errCall)
			h.apply(&errRes)

			// Assert the workflow card appears, the successful raw tool row is suppressed, and list + error stay visible.
			h.format(100, 40, false, testWatchTheme(t))
			got := visibleHistory(h.rows)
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
