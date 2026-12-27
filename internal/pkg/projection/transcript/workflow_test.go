//go:build !integration

package transcript

import (
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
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
		1, 1, execution.ToolCall, "workflow_transition", "tc-1", "", "", nil, mo.None[bool](),
	)
	call.Facts.ToolServer = mo.Some("subfleet")
	p.Apply(call)
	foreign := makeToolEvent(2, 1, execution.ToolCall, "workflow_transition", "foreign", "", "", nil, mo.None[bool]())
	foreign.Facts.ToolServer = mo.Some("other")
	p.Apply(foreign)

	// Act by applying EventWorkflow(EventTransition).
	res := p.Apply(makeWorkflowEvent(3, 1, workflow.EventTransition))

	// Assert only the canonical Subfleet call is hidden and the workflow card is appended.
	require.Len(t, res.Patches, 2)
	require.Equal(t, PatchUpdate, res.Patches[0].Op)
	require.Equal(t, 0, res.Patches[0].Entry.Index)
	require.Equal(t, Tool, res.Patches[0].Entry.Kind)
	require.True(t, res.Patches[0].Entry.Hidden)

	require.Equal(t, PatchAppend, res.Patches[1].Op)
	require.Equal(t, 2, res.Patches[1].Entry.Index)
	require.False(t, p.Entries()[1].Hidden)
	require.Equal(t, Workflow, res.Patches[1].Entry.Kind)
	require.Equal(t, StatusInfo, res.Patches[1].Entry.Status)
	require.False(t, res.Patches[1].Entry.Hidden)
}

// TestVerifiedDelegationReplacementMakesObservationVisible restores a native call when its journal evidence is removed.
func TestVerifiedDelegationReplacementMakesObservationVisible(t *testing.T) {
	t.Parallel()
	// Arrange a successful native send and one journaled send for the same prompt and target.
	var p Projector
	p.Apply(makeToolEvent(1, 1, execution.ToolResult, delegation.Send, "native-send", "", "{}",
		map[string]any{"session_id": "sf-2"}, mo.Some(false)))
	action := delegation.Action{
		ID:              "",
		Owner:           "",
		Tool:            delegation.Send,
		CallerSessionID: mo.None[string](),
		CallerAttempt:   mo.None[int64](),
		CallerPrompt:    mo.Some(int64(1)),
		Invoked:         0,
		InvokedAt:       time.Time{},
		Effect:          mo.None[int64](),
		Returned:        mo.None[int64](),
		ReturnedAt:      mo.None[time.Time](),
		TargetID:        mo.None[string](),
		TargetLocalID:   mo.Some("sf-2"),
		TargetAttempt:   mo.None[int64](),
		TargetPrompt:    mo.None[int64](),
		TargetSeq:       mo.None[int64](),
		TargetCursor:    mo.None[int64](),
		Targets:         nil,
		Timeout:         0,
		TimedOut:        mo.None[bool](),
		Canceled:        false,
		Diagnostic:      mo.None[string](),
	}
	hidden := p.SetVerifiedActions([]delegation.Action{action})
	require.Len(t, hidden, 1)
	require.True(t, hidden[0].Entry.Hidden)

	// Act by replacing the verified action set with an empty one.
	visible := p.SetVerifiedActions(nil)

	// Assert the same call is made visible again without appending a duplicate row.
	require.Len(t, visible, 1)
	require.Equal(t, PatchUpdate, visible[0].Op)
	require.Equal(t, hidden[0].Entry.Index, visible[0].Entry.Index)
	require.False(t, visible[0].Entry.Hidden)
	require.Len(t, p.Entries(), 1)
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
		2, 1, execution.ToolResult, "workflow_exit", "orphan-id", "", "ok",
		map[string]any{"orchestrator_token": "sfo_drop_me", "reason": "done"},
		mo.Some(false),
	)
	orphan.Facts.ToolServer = mo.Some("subfleet")
	res := p.Apply(orphan)

	// Assert a single PatchAppend with final Hidden=true and orchestrator_token stripped.
	require.Len(t, res.Patches, 1)
	require.Equal(t, PatchAppend, res.Patches[0].Op)
	require.Equal(t, 1, res.Patches[0].Entry.Index)
	require.Equal(t, Tool, res.Patches[0].Entry.Kind)
	require.True(t, res.Patches[0].Entry.Hidden)
	require.Equal(t, []ToolArgument{{Key: "reason", Value: "done"}}, res.Patches[0].Entry.ToolArgs)
}

// TestWorkflowArgumentSnapshots verifies omission, replacement, and display-only filtering at a stable index.
func TestWorkflowArgumentSnapshots(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"omitted", "empty", "smaller"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Arrange a pending invocation and its final argument snapshot.
			var p Projector
			original := map[string]any{
				"run_id":             "opaque",
				"revision":           9,
				"orchestrator_token": "secret",
				"to":                 "old",
				"ground":             "obsolete",
			}
			call := makeToolEvent(
				1,
				1,
				execution.ToolCall,
				"workflow_transition",
				"tc",
				"",
				"",
				original,
				mo.None[bool](),
			)
			call.Facts.ToolServer = mo.Some("subfleet")
			start := p.Apply(call).Patches[0].Entry
			var input map[string]any
			var want []ToolArgument
			switch name {
			case "omitted":
				want = []ToolArgument{{Key: "ground", Value: "obsolete"}, {Key: "to", Value: "old"}}
			case "empty":
				input = map[string]any{}
			case "smaller":
				input = map[string]any{"to": "new"}
				want = []ToolArgument{{Key: "to", Value: "new"}}
			}
			const failure = "run opaque at revision 9 rejected"
			// Act by settling the pending tool without changing its identity.
			result := p.Apply(
				makeToolEvent(
					2,
					1,
					execution.ToolResult,
					"workflow_transition",
					"tc",
					"",
					failure,
					input,
					mo.Some(true),
				),
			)
			// Assert display-only omissions leave raw arguments and the full failure unchanged.
			require.Equal(
				t,
				[]ToolArgument{{Key: "ground", Value: "obsolete"}, {Key: "to", Value: "old"}},
				start.ToolArgs,
			)
			require.Len(t, result.Patches, 1)
			end := result.Patches[0].Entry
			require.Equal(t, start.Index, end.Index)
			require.Equal(t, want, end.ToolArgs)
			require.Equal(t, failure, end.Result)
			require.Len(t, original, 5)
		})
	}
}

// TestWorkflowLateFailureReassigns verifies a tentative match is revoked and reassigned in the same patch batch.
func TestWorkflowLateFailureReassigns(t *testing.T) {
	t.Parallel()
	// Arrange a committed effect followed by two compatible native observations.
	var p Projector
	p.Apply(makeWorkflowEvent(1, 1, workflow.EventTransition))
	for i, id := range []string{"first", "second"} {
		call := makeToolEvent(int64(i)+2, 1, execution.ToolCall, "workflow_transition", id, "", "",
			map[string]any{"run_id": "run-1", "to": "done", "revision": 1}, mo.None[bool]())
		call.Facts.ToolServer = mo.Some("subfleet")
		p.Apply(call)
	}
	require.True(t, p.Entries()[1].Hidden)
	require.False(t, p.Entries()[2].Hidden)

	// Act by settling the originally matched call as failed while the other is still pending.
	failed := p.Apply(makeToolEvent(4, 1, execution.ToolResult, "", "first", "", "stale revision", nil, mo.Some(true)))
	// Assert both updates share the original stable indices and only the other call is hidden.
	require.Len(t, failed.Patches, 2)
	require.Equal(t, PatchUpdate, failed.Patches[0].Op)
	require.Equal(t, 2, failed.Patches[0].Entry.Index)
	require.True(t, failed.Patches[0].Entry.Hidden)
	require.Equal(t, 1, failed.Patches[1].Entry.Index)
	require.False(t, failed.Patches[1].Entry.Hidden)
	require.Equal(t, "stale revision", failed.Patches[1].Entry.Result)

	// Act by settling the remaining matched call successfully.
	settled := p.Apply(makeToolEvent(5, 1, execution.ToolResult, "", "second", "", "ok", nil, mo.Some(false)))
	// Assert no extra entry is appended and the result preserves its matched visibility.
	require.Len(t, settled.Patches, 1)
	require.Equal(t, 2, settled.Patches[0].Entry.Index)
	require.True(t, settled.Patches[0].Entry.Hidden)
}

// TestWorkflowReadLateIdentity verifies a normalized result reclassifies an unknown call in place.
func TestWorkflowReadLateIdentity(t *testing.T) {
	t.Parallel()
	// Arrange a call with arguments but no canonical server and a result with identity but no arguments.
	var p Projector
	call := makeToolEvent(1, 1, execution.ToolCall, "read", "read", "", "",
		map[string]any{"cwd": "/repo"}, mo.None[bool]())
	result := makeToolEvent(
		2,
		1,
		execution.ToolResult,
		"workflow_find",
		"read",
		"",
		"raw envelope",
		nil,
		mo.Some(false),
	)
	result.Facts.ToolServer = mo.Some("subfleet")
	result.Facts.ToolOutput = mo.Some(`{"runs":[]}`)
	// Act by applying the call and settling it with the late identity.
	first := p.Apply(call)
	out := p.Apply(result)
	// Assert the normalized payload is used and the argument and index survive reclassification.
	require.Equal(t, Tool, first.Patches[0].Entry.Kind)
	require.Len(t, out.Patches, 1)
	patch := out.Patches[0]
	require.Equal(t, PatchUpdate, patch.Op)
	require.Equal(t, first.Patches[0].Entry.Index, patch.Entry.Index)
	require.Equal(t, Workflow, patch.Entry.Kind)
	require.Equal(t, StatusInfo, patch.Entry.Status)
	read := patch.Entry.WorkflowCall.MustGet()
	require.Equal(t, subfleetmcp.Succeeded, read.State)
	require.NotNil(t, read.Runs)
	require.Empty(t, read.Runs)
	require.Equal(t, "/repo", read.CWD)
}
