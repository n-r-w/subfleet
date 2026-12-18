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

func makeWorkflowEvent(seq, prompt int64, kind workflow.EventKind) execution.HistoryEvent {
	ts := time.Date(2026, 12, 15, 13, 0, 0, 0, time.UTC)
	f := emptyFacts()
	f.Workflow = mo.Some(workflow.Event{
		RunID:      "run-1",
		WorkflowID: "review",
		Revision:   2,
		Kind:       kind,
		From: mo.Some(workflow.StageRef{
			ID:      "plan",
			Summary: "Plan",
		}),
		To: mo.Some(workflow.StageRef{
			ID:      "done",
			Summary: "Done",
		}),
		Ground:            mo.None[string](),
		Basis:             mo.Some("done"),
		Reason:            mo.None[string](),
		SuccessorID:       mo.None[string](),
		SuccessorWorkflow: mo.None[string](),
		SuccessorStage:    mo.None[workflow.StageRef](),
		CreatedAt:         ts,
	})
	return makeEvent(seq, prompt, execution.WorkflowEvent, ts, f)
}

// TestWorkflowMultiPatchSuppressesToolAndAppendsCard checks EventWorkflow emits PatchUpdate + PatchAppend.
func TestWorkflowMultiPatchSuppressesToolAndAppendsCard(t *testing.T) {
	t.Parallel()

	// Arrange a workflow_transition tool call followed by the matching EventWorkflow.
	var p Projector
	call := makeToolEvent(
		1, 1, execution.ToolCall, "mcp_subfleet_workflow_transition", "tc-1", "", "", nil, mo.None[bool](),
	)
	p.Apply(call)
	reflowBefore := p.ReflowRevision()

	// Act by applying EventWorkflow(EventTransition).
	res := p.Apply(makeWorkflowEvent(2, 1, workflow.EventTransition))

	// Assert two patches: update index 0 with Hidden=true, then append index 1 as Workflow.
	require.Len(t, res.Patches, 2)
	require.Equal(t, PatchUpdate, res.Patches[0].Op)
	require.Equal(t, 0, res.Patches[0].Entry.Index)
	require.Equal(t, Tool, res.Patches[0].Entry.Kind)
	require.True(t, res.Patches[0].Entry.Hidden)

	require.Equal(t, PatchAppend, res.Patches[1].Op)
	require.Equal(t, 1, res.Patches[1].Entry.Index)
	require.Equal(t, Workflow, res.Patches[1].Entry.Kind)
	require.Equal(t, StatusInfo, res.Patches[1].Entry.Status)
	require.False(t, res.Patches[1].Entry.Hidden)
	require.Greater(t, p.ReflowRevision(), reflowBefore)
}

// TestOrphanWorkflowToolResultEmitsSingleHiddenPatch checks a suppressed orphan tool emits one hidden patch.
func TestOrphanWorkflowToolResultEmitsSingleHiddenPatch(t *testing.T) {
	t.Parallel()

	// Arrange an unmatched workflow_exit card already present in turn 1.
	var p Projector
	wfRes := p.Apply(makeWorkflowEvent(1, 1, workflow.EventExit))
	require.Len(t, wfRes.Patches, 1)
	require.Equal(t, StatusSuccess, wfRes.Patches[0].Entry.Status)

	// Act by applying an orphan OutputToolResult for workflow_exit with no prior ToolCall.
	orphan := makeToolEvent(
		2, 1, execution.ToolResult, "mcp_subfleet_workflow_exit", "orphan-id", "", "ok",
		map[string]any{"orchestrator_token": "sfo_drop_me", "reason": "done"},
		mo.Some(false),
	)
	res := p.Apply(orphan)

	// Assert a single PatchAppend with final Hidden=true and orchestrator_token stripped.
	require.Len(t, res.Patches, 1)
	require.Equal(t, PatchAppend, res.Patches[0].Op)
	require.Equal(t, 1, res.Patches[0].Entry.Index)
	require.Equal(t, Tool, res.Patches[0].Entry.Kind)
	require.True(t, res.Patches[0].Entry.Hidden)
	require.Equal(t, []ToolArgument{{Key: "reason", Value: "done"}}, res.Patches[0].Entry.ToolArgs)
}
