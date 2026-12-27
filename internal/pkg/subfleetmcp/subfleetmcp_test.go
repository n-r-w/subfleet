//go:build !integration

package subfleetmcp

import (
	"encoding/json/jsontext"
	"slices"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/client"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// TestClassification verifies exact canonical tool and server matching.
func TestClassification(t *testing.T) {
	t.Parallel()
	// Arrange representative tools from each recognized class and look-alikes.
	for _, server := range []string{client.SubfleetServerKey, "", "foreign", "Subfleet"} {
		own := server == client.SubfleetServerKey
		// Act by checking the server itself, before testing tool names.
		isSubfleet := IsSubfleet(server)
		// Assert exact server identity.
		require.Equal(t, own, isSubfleet)
		for _, op := range []string{"workflow_activate", "workflow_transition", "workflow_exit"} {
			want := ""
			if own {
				want = op
			}
			require.Equal(t, want, WorkflowMutationOp(server, op))
		}
		for _, op := range []string{"workflow_inspect", "workflow_find", "workflow_list"} {
			want := WorkflowCallOp("")
			if own {
				want = WorkflowCallOp(op)
			}
			require.Equal(t, want, WorkflowReadOp(server, op))
		}
		for _, op := range []string{delegation.Start, delegation.Send, delegation.Wait} {
			require.Equal(t, own, IsVerifiedDelegation(server, op))
		}
		for _, op := range []string{
			"mcp__subfleet__workflow_exit", "workflow_delete", "Workflow_find", "init", "subagent_status", "",
		} {
			require.Empty(t, WorkflowMutationOp(server, op))
			require.Empty(t, WorkflowReadOp(server, op))
			require.False(t, IsVerifiedDelegation(server, op))
		}
	}
}

// TestMemoryClassification verifies exact tool and server attribution.
func TestMemoryClassification(t *testing.T) {
	t.Parallel()

	// Arrange exact tool names and lookalikes.
	for _, name := range []string{"memory_recall", "memory_get", "memory_scan", "memory_sessions", "memory_sketch"} {
		// Act and assert that only the canonical server and name match.
		require.Equal(t, name, MemoryOp("subfleet", name))
		require.Empty(t, MemoryOp("other", name))
		require.Empty(t, MemoryOp("", name))
		require.Empty(t, MemoryOp("subfleet", name+"_extra"))
	}
}

// TestParseWorkflowCall verifies inspect context, actual stage shape, and state-specific fallback.
func TestParseWorkflowCall(t *testing.T) {
	t.Parallel()
	// Arrange authored inspect arguments and a real-shaped exited inspect payload.
	args := map[string]any{"run_id": "old", "cwd": "/tmp/project"}
	payload := `{"run_id":"r","workflow_id":"wf","stage":{"id":"done","goal":"Finish work"},` +
		`"revision":3,"status":"exited","reason":"finished","successor_id":"next"}`
	// Act on each invocation state.
	pending := ParseWorkflowCall(Inspect, Pending, args, payload)
	result := ParseWorkflowCall(Inspect, Succeeded, args, payload)
	failed := ParseWorkflowCall(Inspect, Failed, args, `{"error":"revision conflict"}`)
	rawFailure := ParseWorkflowCall(Inspect, Failed, nil, "raw error")
	rawSuccess := ParseWorkflowCall(Inspect, Succeeded, nil, `See "revision" notes.`)
	truncated := ParseWorkflowCall(Inspect, Succeeded, nil, `{"run_id":"opaque","revision":23,`)
	unrecognized := ParseWorkflowCall(Find, Succeeded, nil, `{"metadata":{"revision":23}}`)
	nonCoordinate := ParseWorkflowCall(Inspect, Succeeded, nil, `{"message":"revision"}`)
	// Assert argument fallback, structured results, and non-overlapping diagnostics.
	require.Equal(t, Inspect, pending.Op)
	require.Equal(t, Pending, pending.State)
	require.Equal(t, "old", pending.RunID)
	require.Equal(t, "/tmp/project", pending.CWD)
	require.Empty(t, pending.StageSummary)
	require.Equal(t, "r", result.RunID)
	require.Equal(t, "wf", result.WorkflowID)
	require.Equal(t, "done", result.StageID)
	require.Equal(t, "Finish work", result.StageSummary)
	require.Equal(t, mo.Some(int64(3)), result.Revision)
	require.Equal(t, "exited", result.RunStatus)
	require.Equal(t, "finished", result.Reason)
	require.Equal(t, "next", result.SuccessorID)
	require.Empty(t, result.RawResult)
	require.Empty(t, result.ErrorText)
	require.Equal(t, "revision conflict", failed.ErrorText)
	require.Empty(t, failed.RawResult)
	require.Equal(t, "old", failed.RunID)
	require.Equal(t, "raw error", rawFailure.ErrorText)
	require.Equal(t, `See "revision" notes.`, rawSuccess.RawResult)
	require.Empty(t, truncated.RawResult)
	require.Empty(t, unrecognized.RawResult)
	require.JSONEq(t, `{"message":"revision"}`, nonCoordinate.RawResult)
}

// TestParseWorkflowCollections distinguishes omitted collections, empty lists and invalid payloads.
func TestParseWorkflowCollections(t *testing.T) {
	t.Parallel()
	// Arrange empty, absent, valid, and malformed collection payloads.
	for _, op := range []WorkflowCallOp{Find, List} {
		key := "runs"
		if op == List {
			key = "workflows"
		}
		// Act on the alternate payload shapes.
		empty := ParseWorkflowCall(op, Succeeded, nil, `{"`+key+`":[]}`)
		absent := ParseWorkflowCall(op, Succeeded, nil, `{}`)
		malformed := ParseWorkflowCall(op, Succeeded, nil, `{"`+key+`":{}}`)
		// Assert absent lists stay nil and invalid shapes retain their raw evidence.
		if op == Find {
			require.NotNil(t, empty.Runs)
			require.Empty(t, empty.Runs)
		} else {
			require.NotNil(t, empty.Workflows)
			require.Empty(t, empty.Workflows)
		}
		require.Empty(t, empty.RawResult)
		require.Nil(t, absent.Runs)
		require.Nil(t, absent.Workflows)
		require.Equal(t, `{}`, absent.RawResult)
		require.NotEmpty(t, malformed.RawResult)
	}
	// Act on populated lists.
	runs := ParseWorkflowCall(
		Find,
		Succeeded,
		nil,
		`{"runs":[{"run_id":"r","workflow_id":"wf","stage_id":"s","cwd":"/repo",`+
			`"description":"job","updated_at":"2024-01-01T00:00:00Z"}]}`,
	)
	defs := ParseWorkflowCall(List, Succeeded, nil, `{"workflows":[{"id":"wf","description":"job"}]}`)
	// Assert meaningful fields survive parsing.
	require.Equal(
		t,
		[]WorkflowCallRun{
			{
				RunID:       "r",
				WorkflowID:  "wf",
				StageID:     "s",
				CWD:         "/repo",
				Description: "job",
				UpdatedAt:   "2024-01-01T00:00:00Z",
			},
		},
		runs.Runs,
	)
	require.Equal(t, []WorkflowCallDefinition{{ID: "wf", Description: "job"}}, defs.Workflows)

	// Arrange entries without stable identity in otherwise nonempty collections.
	badRuns := `{"runs":[{"run_id":"opaque","stage_id":"s"},{"run_id":"valid","workflow_id":"wf"}]}`
	badDefs := `{"workflows":[{"description":"no identity"}]}`

	// Act by interpreting both partial payloads.
	unidentifiedRuns := ParseWorkflowCall(Find, Succeeded, nil, badRuns)
	unidentifiedDefs := ParseWorkflowCall(List, Succeeded, nil, badDefs)

	// Assert neither list creates partial display rows, and raw fallback hides only opaque coordinates.
	require.Nil(t, unidentifiedRuns.Runs)
	require.Empty(t, unidentifiedRuns.RawResult)
	require.Nil(t, unidentifiedDefs.Workflows)
	require.JSONEq(t, badDefs, unidentifiedDefs.RawResult)
}

// TestInvocationFieldsKeepsOnlyExactCoordinates verifies evidence shared by raw and projected replay.
func TestInvocationFieldsKeepsOnlyExactCoordinates(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		value any
		want  mo.Option[int64]
	}{
		{name: "preserved integer", value: jsontext.Value("9007199254740993"), want: mo.Some(int64(9007199254740993))},
		{name: "malformed integer", value: jsontext.Value("3.5"), want: mo.None[int64]()},
		{name: "native int64", value: int64(3), want: mo.Some(int64(3))},
		{name: "integral float", value: float64(3), want: mo.Some(int64(3))},
		{name: "fractional float", value: 3.5, want: mo.None[int64]()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a recorded workflow transition with a known run and stage.
			args := map[string]any{"run_id": "run", "to": "review", "revision": tc.value}

			// Act by reading the correlation facts for the record.
			facts := InvocationFields("workflow_transition", args, "")

			// Assert identity survives, but invalid numeric evidence cannot match a different revision.
			require.Equal(t, "run", facts.RunID)
			require.Equal(t, "review", facts.StageID)
			require.Equal(t, tc.want, facts.Revision)
		})
	}

	// Arrange a typed wait list with duplicates and an ambiguous list with a blank member.
	complete := map[string]any{"session_ids": []string{"sf-2", " sf-1 ", "sf-2"}}
	incomplete := map[string]any{"session_ids": []any{"sf-2", ""}}

	// Act through the same invocation decoder used in replay.
	wait := InvocationFields(delegation.Wait, complete, "")
	ambiguous := InvocationFields(delegation.Wait, incomplete, "")

	// Assert that only the complete normalized target set can be used as evidence.
	require.Equal(t, "sf-1\x00sf-2", wait.TargetID)
	require.Empty(t, ambiguous.TargetID)
}

// TestMatchInvocations recomputes stable one-to-one matches as pending observations settle.
func TestMatchInvocations(t *testing.T) {
	t.Parallel()
	// Arrange an exact success, a pending fallback, and an incompatible call.
	invocations := []InvocationFact{
		{Index: 1, Op: "workflow_transition", State: Pending, Fields: MatchFields{}},
		{Index: 2, Op: "workflow_transition", State: Succeeded, Fields: MatchFields{
			RunID:      "r",
			StageID:    "next",
			Revision:   mo.Some(int64(2)),
			WorkflowID: "wf",
			TargetID:   "",
		}},
		{Index: 3, Op: "workflow_transition", State: Succeeded, Fields: MatchFields{
			RunID:      "other",
			StageID:    "",
			Revision:   mo.None[int64](),
			WorkflowID: "",
			TargetID:   "",
		}},
	}
	counterparts := []CounterpartFact{{Op: string(workflow.EventTransition), Fields: MatchFields{
		RunID:      "r",
		StageID:    "next",
		Revision:   mo.Some(int64(3)),
		WorkflowID: "wf",
		TargetID:   "",
	}}}
	// Act on an exact success before and after reversing observation order.
	matched := MatchInvocations(invocations, counterparts)
	slices.Reverse(invocations)
	reversed := MatchInvocations(invocations, counterparts)
	// Assert the same invocation is selected in either order.
	require.Equal(t, map[int]bool{2: true}, matched)
	require.Equal(t, matched, reversed)
	// Act after the tentative success is invalidated by a later failure.
	invocations[1].State = Failed
	rematched := MatchInvocations(invocations, counterparts)
	// Assert the failed observation releases the effect to the eligible call.
	require.Equal(t, map[int]bool{1: true}, rematched)
}

// TestMatchInvocationDiscriminators rejects every explicit field conflict and prefers exact evidence.
func TestMatchInvocationDiscriminators(t *testing.T) {
	t.Parallel()
	// Arrange an exact pending delegation and a success backed only by operation identity.
	invocations := []InvocationFact{
		{Index: 1, Op: delegation.Send, State: Succeeded, Fields: MatchFields{}},
		{Index: 2, Op: delegation.Send, State: Pending, Fields: MatchFields{
			RunID:      "",
			StageID:    "",
			Revision:   mo.None[int64](),
			WorkflowID: "",
			TargetID:   "target",
		}},
	}
	counterparts := []CounterpartFact{
		{Op: delegation.Send, Fields: invocations[1].Fields},
		{Op: delegation.Wait, Fields: MatchFields{}},
	}
	// Act with both orderings of the committed evidence.
	matched := MatchInvocations(invocations, counterparts)
	slices.Reverse(counterparts)
	reversed := MatchInvocations(invocations, counterparts)
	// Assert exact evidence wins regardless of input order.
	require.Equal(t, map[int]bool{2: true}, matched)
	require.Equal(t, matched, reversed)
	// Arrange conflicting lifecycle identifiers independently.
	fields := MatchFields{
		RunID:      "r",
		StageID:    "to",
		Revision:   mo.Some(int64(1)),
		WorkflowID: "wf",
		TargetID:   "target",
	}
	event := CounterpartFact{
		Op:     string(workflow.EventExit),
		Fields: fields,
	}
	event.Fields.Revision = mo.Some(int64(2))
	for _, change := range []func(*MatchFields){
		func(f *MatchFields) { f.RunID = "other" },
		func(f *MatchFields) { f.StageID = "other" },
		func(f *MatchFields) { f.Revision = mo.Some(int64(2)) },
		func(f *MatchFields) { f.WorkflowID = "other" },
		func(f *MatchFields) { f.TargetID = "other" },
	} {
		changed := fields
		change(&changed)
		// Act on the call with one changed discriminator.
		matches := MatchInvocations(
			[]InvocationFact{{Index: 1, Op: "workflow_exit", State: Succeeded, Fields: changed}},
			[]CounterpartFact{event},
		)
		// Assert explicit mismatches do not consume the counterpart.
		require.Empty(t, matches)
	}
	// Arrange operation-only candidates with different finality.
	activate := []InvocationFact{
		{Index: 1, Op: "workflow_activate", State: Pending, Fields: MatchFields{}},
		{Index: 2, Op: "workflow_activate", State: Succeeded, Fields: MatchFields{}},
	}
	// Act on candidates for a replacement effect.
	matched = MatchInvocations(activate, []CounterpartFact{{Op: string(workflow.EventReplace), Fields: MatchFields{}}})
	// Assert replacements map to activation and ties prefer settled calls.
	require.Equal(t, map[int]bool{2: true}, matched)
}

// TestMatchInvocationPermutations checks that identical operations consume each effect at most once.
func TestMatchInvocationPermutations(t *testing.T) {
	t.Parallel()
	// Arrange two committed transitions and three invocations, including a success with no arguments.
	first := MatchFields{
		RunID:      "first",
		StageID:    "",
		Revision:   mo.None[int64](),
		WorkflowID: "",
		TargetID:   "",
	}
	second := MatchFields{
		RunID:      "second",
		StageID:    "",
		Revision:   mo.None[int64](),
		WorkflowID: "",
		TargetID:   "",
	}
	calls := []InvocationFact{
		{Index: 9, Op: "workflow_transition", State: Succeeded, Fields: MatchFields{}},
		{Index: 2, Op: "workflow_transition", State: Succeeded, Fields: first},
		{Index: 3, Op: "workflow_transition", State: Pending, Fields: second},
	}
	effects := []CounterpartFact{
		{Op: string(workflow.EventTransition), Fields: first},
		{Op: string(workflow.EventTransition), Fields: second},
	}

	// Act with both observation orders and both effect orders.
	for range 2 {
		for range 2 {
			matched := MatchInvocations(calls, effects)
			// Assert the two exact observations each consume one effect.
			require.Equal(t, map[int]bool{2: true, 3: true}, matched)
			slices.Reverse(effects)
		}
		slices.Reverse(calls)
	}
}

// TestDisplayToolArgs hides only canonical workflow coordinates and removes nested credentials.
func TestDisplayToolArgs(t *testing.T) {
	t.Parallel()
	// Arrange coordinate-shaped arguments and a nested credential.
	args := map[string]any{
		"run_id":   "run",
		"revision": 4,
		"nested":   map[string]any{"orchestrator_token": "credential"},
	}

	// Act on canonical, unrecognized, and foreign calls.
	mutation := DisplayToolArgs("subfleet", "workflow_transition", args)
	read := DisplayToolArgs("subfleet", "workflow_inspect", args)
	unknown := DisplayToolArgs("subfleet", "workflow_delete", args)
	foreign := DisplayToolArgs("other", "workflow_inspect", args)

	// Assert workflow coordinates are only hidden on the canonical operations.
	require.Equal(t, map[string]any{"nested": map[string]any{}}, mutation)
	require.Equal(t, mutation, read)
	require.Equal(t, map[string]any{"run_id": "run", "revision": 4, "nested": map[string]any{}}, unknown)
	require.Equal(t, unknown, foreign)
}

// TestSanitizeToolArgs strips only credential keys and leaves the input intact.
func TestSanitizeToolArgs(t *testing.T) {
	t.Parallel()
	// Arrange maps and both generic and typed object lists.
	original := map[string]any{
		"orchestrator_token": "root",
		"outer":              []any{map[string]any{"orchestrator_token": "nested", "message": "keep"}, false},
		"typed":              []map[string]any{nil, {"orchestrator_token": "nested", "number": 3}},
		"null_array":         []any(nil),
		"null_objects":       []map[string]any(nil),
	}
	// Act on populated and absent arguments.
	cleaned := sanitizeToolArgs(original)
	absent := sanitizeToolArgs(nil)
	// Assert recursive pruning, input immutability and preserved absence.
	require.Equal(
		t,
		map[string]any{
			"outer":        []any{map[string]any{"message": "keep"}, false},
			"typed":        []map[string]any{nil, {"number": 3}},
			"null_array":   nil,
			"null_objects": nil,
		},
		cleaned,
	)
	require.Equal(t, "root", original["orchestrator_token"])
	require.Equal(t, "nested", original["typed"].([]map[string]any)[1]["orchestrator_token"])
	require.Nil(t, absent)
}
