// Package subfleetmcp interprets canonical Subfleet tool observations for display.
package subfleetmcp

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/pkg/toolresult"
)

// WorkflowCallOp names a read-only Subfleet workflow operation.
type WorkflowCallOp string

// Canonical read-only workflow tools.
const (
	Inspect WorkflowCallOp = "workflow_inspect"
	Find    WorkflowCallOp = "workflow_find"
	List    WorkflowCallOp = "workflow_list"
)

// WorkflowCallState identifies the lifecycle of the observed invocation.
type WorkflowCallState string

// Invocation states used for presentation and correlation.
const (
	Pending   WorkflowCallState = "pending"
	Succeeded WorkflowCallState = "succeeded"
	Failed    WorkflowCallState = "failed"
)

// WorkflowCallRun is a candidate returned by workflow_find.
type WorkflowCallRun struct {
	// RunID identifies the candidate run.
	RunID string
	// WorkflowID identifies its workflow definition.
	WorkflowID string
	// StageID identifies the current stage.
	StageID string
	// CWD is the run's working directory.
	CWD string
	// Description is the run's authored description, if provided.
	Description string
	// UpdatedAt is the timestamp from the MCP result.
	UpdatedAt string
}

// WorkflowCallDefinition is a workflow available to the caller.
type WorkflowCallDefinition struct {
	// ID identifies the workflow definition.
	ID string
	// Description is the authored workflow description, if provided.
	Description string
}

// WorkflowCall holds display facts for a read-only workflow invocation.
type WorkflowCall struct {
	// Op identifies the read-only tool.
	Op WorkflowCallOp
	// State identifies the invocation's lifecycle state.
	State WorkflowCallState
	// RunID identifies the selected workflow run, if known.
	RunID string
	// WorkflowID identifies its workflow definition.
	WorkflowID string
	// StageID identifies the run's current or final stage.
	StageID string
	// StageSummary holds the current stage's authored goal.
	StageSummary string
	// Revision is the reported run revision, if any.
	Revision mo.Option[int64]
	// RunStatus is the run lifecycle state rather than the tool invocation state.
	RunStatus string
	// Reason explains why the run ended.
	Reason string
	// SuccessorID identifies a replacement run.
	SuccessorID string
	// CWD is the directory selected for the invocation or reported in its result.
	CWD string
	// Runs is nil unless the result contains a run list, which may be empty.
	Runs []WorkflowCallRun
	// Workflows is nil unless the result contains a definition list, which may be empty.
	Workflows []WorkflowCallDefinition
	// ErrorText is the clean failure text or the raw diagnostic when no error field is present.
	ErrorText string
	// RawResult holds displayable successful output that could not be decoded in the expected shape.
	RawResult string
}

// ParseWorkflowCall extracts display facts from the normalized result of a canonical read operation.
func ParseWorkflowCall(
	op WorkflowCallOp,
	state WorkflowCallState,
	args map[string]any,
	payloadText string,
) WorkflowCall {
	const runIDKey, cwdKey = "run_id", "cwd"
	runID, _ := args[runIDKey].(string)
	cwd, _ := args[cwdKey].(string)
	call := WorkflowCall{
		Op:           op,
		State:        state,
		RunID:        runID,
		WorkflowID:   "",
		StageID:      "",
		StageSummary: "",
		Revision:     mo.None[int64](),
		RunStatus:    "",
		Reason:       "",
		SuccessorID:  "",
		CWD:          cwd,
		Runs:         nil,
		Workflows:    nil,
		ErrorText:    "",
		RawResult:    "",
	}
	switch state {
	case Pending:
		// Pending rows have request context but no settled result.
	case Failed:
		call.ErrorText = cmp.Or(ToolErrorMessage(payloadText), payloadText)
	case Succeeded:
		if !call.readResult([]byte(payloadText)) && !hasWorkflowCoordinates(payloadText) {
			call.RawResult = payloadText
		}
	}
	return call
}

// readResult applies a complete operation-specific shape or leaves the argument-derived facts intact.
func (c *WorkflowCall) readResult(payload []byte) bool {
	switch c.Op {
	case Inspect:
		var result inspectResult
		if err := json.Unmarshal(payload, &result); err != nil || result.RunID == "" {
			return false
		}
		c.RunID, c.WorkflowID, c.RunStatus = result.RunID, result.WorkflowID, result.Status
		c.StageID, c.StageSummary = result.Stage.ID, result.Stage.Goal
		c.Revision = mo.PointerToOption(result.Revision)
		c.Reason, c.SuccessorID = result.Reason, result.SuccessorID
		c.CWD = cmp.Or(result.CWD, c.CWD)
	case Find:
		var result findResult
		if err := json.Unmarshal(payload, &result); err != nil || result.Runs == nil {
			return false
		}
		runs := make([]WorkflowCallRun, 0, len(result.Runs))
		for _, run := range result.Runs {
			if run.RunID == "" || run.WorkflowID == "" {
				return false
			}
			runs = append(runs, WorkflowCallRun(run))
		}
		c.Runs = runs
	case List:
		var result listResult
		if err := json.Unmarshal(payload, &result); err != nil || result.Workflows == nil {
			return false
		}
		definitions := make([]WorkflowCallDefinition, 0, len(result.Workflows))
		for _, def := range result.Workflows {
			if def.ID == "" {
				return false
			}
			definitions = append(definitions, WorkflowCallDefinition(def))
		}
		c.Workflows = definitions
	default:
		return false
	}
	return true
}

// hasWorkflowCoordinates identifies internal JSON member names even in a truncated result.
func hasWorkflowCoordinates(payload string) bool {
	decoder := jsontext.NewDecoder(strings.NewReader(payload))
	for {
		kind, index := decoder.StackIndex(decoder.StackDepth())
		token, err := decoder.ReadToken()
		if err != nil {
			return false
		}
		if kind == jsontext.KindBeginObject && index%2 == 0 && token.Kind() == jsontext.KindString {
			switch token.String() {
			case workflowRunIDArg, workflowRevisionArg:
				return true
			}
		}
	}
}

// inspectResult reads the subset of workflow_inspect output relevant to operators.
type inspectResult struct {
	// RunID identifies the selected run.
	RunID string `json:"run_id"`
	// WorkflowID identifies the workflow definition.
	WorkflowID string `json:"workflow_id"`
	// Stage holds the current or final stage facts.
	Stage inspectStage `json:"stage"`
	// Revision holds the optimistic concurrency revision.
	Revision *int64 `json:"revision"`
	// Status describes the workflow run's lifecycle state.
	Status string `json:"status"`
	// Reason explains a closed run's disposition.
	Reason string `json:"reason"`
	// SuccessorID links a replaced run to its successor.
	SuccessorID string `json:"successor_id"`
	// CWD identifies the working directory when reported.
	CWD string `json:"cwd"`
}

// inspectStage reads the stage ID and goal without exposing agent instructions.
type inspectStage struct {
	// ID identifies the stage.
	ID string `json:"id"`
	// Goal supplies the display summary of the stage.
	Goal string `json:"goal"`
}

// findResult reads the workflow_find result envelope.
type findResult struct {
	// Runs holds the candidates when the field is present and non-null.
	Runs []foundRun `json:"runs"`
}

// foundRun reads the MCP representation of a candidate run.
type foundRun struct {
	// RunID identifies the candidate run.
	RunID string `json:"run_id"`
	// WorkflowID identifies its workflow definition.
	WorkflowID string `json:"workflow_id"`
	// StageID identifies the run's current stage.
	StageID string `json:"stage_id"`
	// CWD identifies the working directory.
	CWD string `json:"cwd"`
	// Description labels the run.
	Description string `json:"description"`
	// UpdatedAt holds the reported timestamp.
	UpdatedAt string `json:"updated_at"`
}

// listResult reads the workflow_list result envelope.
type listResult struct {
	// Workflows holds the definitions when the field is present and non-null.
	Workflows []listedWorkflow `json:"workflows"`
}

// listedWorkflow reads the display fields of a definition returned by workflow_list.
type listedWorkflow struct {
	// ID identifies the workflow definition.
	ID string `json:"id"`
	// Description holds the authored display label.
	Description string `json:"description"`
}

// ToolErrorMessage reads the error field of a normalized Subfleet result without interpreting raw envelopes.
func ToolErrorMessage(payload string) string {
	return toolresult.ErrorMessage(payload)
}

// DisplayToolResult prefers normalized output and unwraps canonical Subfleet failures.
func DisplayToolResult(server, tool, output, text string, state WorkflowCallState) string {
	if state == Failed && IsSubfleet(server) && tool != "" && output != "" {
		return cmp.Or(ToolErrorMessage(output), output)
	}
	return cmp.Or(output, text)
}

// ContainsToolDiagnostic matches a complete diagnostic on line boundaries, not a partial phrase.
func ContainsToolDiagnostic(text, diagnostic string) bool {
	return strings.Contains("\n"+strings.TrimSpace(text)+"\n", "\n"+strings.TrimSpace(diagnostic)+"\n")
}
