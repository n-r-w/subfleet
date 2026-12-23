package subfleetmcp

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"slices"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// InvocationFields extracts correlation evidence from canonical tool arguments and normalized output.
func InvocationFields(op string, args map[string]any, payload string) MatchFields {
	const runID, to, revision, workflowID = "run_id", "to", "revision", "workflow_id"
	run, _ := args[runID].(string)
	stage, _ := args[to].(string)
	definition, _ := args[workflowID].(string)
	return MatchFields{
		RunID:      run,
		StageID:    stage,
		Revision:   matchRevision(args[revision]),
		WorkflowID: definition,
		TargetID:   invocationTarget(op, args, payload),
	}
}

// invocationTarget selects only the caller-local target identity associated with the operation.
func invocationTarget(op string, args map[string]any, payload string) string {
	const sessionID, targetID, localID, sessionIDs = "session_id", "target_id", "local_id", "session_ids"
	switch op {
	case delegation.Start:
		if payload == "" {
			return ""
		}
		var result struct {
			// SessionID is the caller-local ID returned by a successful start.
			SessionID string `json:"session_id"`
		}
		if json.Unmarshal([]byte(payload), &result) == nil {
			return result.SessionID
		}
	case delegation.Send, delegation.Stop:
		target, _ := args[sessionID].(string)
		local, _ := args[localID].(string)
		alternate, _ := args[targetID].(string)
		return cmp.Or(target, local, alternate)
	case delegation.Wait:
		switch values := args[sessionIDs].(type) {
		case []string:
			return targetSet(slices.Clone(values))
		case []any:
			ids := make([]string, 0, len(values))
			for _, value := range values {
				id, _ := value.(string)
				ids = append(ids, id)
			}
			return targetSet(ids)
		}
	}
	return ""
}

// targetSet makes complete wait target sets comparable regardless of input order.
func targetSet(ids []string) string {
	const separator = "\x00"
	for i := range ids {
		ids[i] = strings.TrimSpace(ids[i])
		if ids[i] == "" || strings.Contains(ids[i], separator) {
			return ""
		}
	}
	slices.Sort(ids)
	return strings.Join(slices.Compact(ids), separator)
}

// matchRevision decodes the integer without rounding stored JSON numbers.
func matchRevision(value any) mo.Option[int64] {
	var revision int64
	switch v := value.(type) {
	case jsontext.Value:
		if json.Unmarshal(v, &revision) != nil {
			return mo.None[int64]()
		}
	case int64:
		revision = v
	case int:
		revision = int64(v)
	case float64:
		revision = int64(v)
		if float64(revision) != v {
			return mo.None[int64]()
		}
	default:
		return mo.None[int64]()
	}
	return mo.Some(revision)
}

// WorkflowCounterpart records evidence for the mutation that produced an event.
func WorkflowCounterpart(event workflow.Event) CounterpartFact {
	fields := MatchFields{
		RunID:      event.RunID,
		StageID:    event.To.OrEmpty().ID,
		Revision:   mo.Some(event.Revision),
		WorkflowID: event.WorkflowID,
		TargetID:   "",
	}
	if event.Kind == workflow.EventReplace {
		// The request identifies the old run and the new workflow definition.
		fields.WorkflowID = event.SuccessorWorkflow.OrEmpty()
	}
	return CounterpartFact{
		Op:     string(event.Kind),
		Fields: fields,
	}
}

// DelegationCounterpart records a journaled action and the target when the daemon has resolved it.
func DelegationCounterpart(action *delegation.Action) CounterpartFact {
	target := action.TargetLocalID.OrEmpty()
	switch action.Tool {
	case delegation.Send, delegation.Stop:
		if len(action.Targets) == 1 {
			target = action.Targets[0].LocalID
		}
	case delegation.Wait:
		ids := make([]string, 0, len(action.Targets))
		for i := range action.Targets {
			ids = append(ids, action.Targets[i].LocalID)
		}
		target = targetSet(ids)
	}
	return CounterpartFact{
		Op: action.Tool,
		Fields: MatchFields{
			RunID:      "",
			StageID:    "",
			Revision:   mo.None[int64](),
			WorkflowID: "",
			TargetID:   target,
		},
	}
}
