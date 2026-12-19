package mcp

import (
	"context"
	"encoding/json/jsontext"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// Workflow operations use explicit selection, never an ambient active run.
const (
	workflowPrefix   = "workflow_"
	toolWorkflowList = workflowPrefix + "list"
	toolActivate     = workflowPrefix + "activate"
	toolFind         = workflowPrefix + "find"
	toolInspect      = workflowPrefix + "inspect"
	toolTransition   = workflowPrefix + "transition"
	toolExit         = workflowPrefix + "exit"
)

// Explicit schemas exclude null for optional pointers without confusing omission with a zero value.
//
//nolint:lll // The schemas include the exact MCP parameter descriptions.
const (
	activateSchema = `{
  "type":"object","additionalProperties":false,"required":["workflow_id"],
  "properties":{
    "orchestrator_token":{"type":"string","description":
      "Orchestrator token from init or session context. Required for non-delegated sessions; omit when running as a delegated subagent."},
    "workflow_id":{"type":"string","description":
      "ID of an available workflow. For replacement, choose a different workflow."},
    "cwd":{"type":"string","description":
      "Existing absolute task directory for a new non-delegated run; omit when replacing or in delegated subagent sessions."},
    "description":{"type":"string","description":
      "Optional short description of the task. When replacing, omit to keep the existing description."},
    "run_id":{"type":"string","description":
      "Only when replacing an active run: ID of the active run to end."},
    "revision":{"type":"integer","description":"Only when replacing an active run: latest revision returned for that run."}
  }
 }`
	transitionSchema = `{
  "type":"object","additionalProperties":false,"required":["run_id","revision","to","basis"],
  "properties":{
    "orchestrator_token":{"type":"string","description":
      "Orchestrator token from init or session context. Required for non-delegated sessions; omit when running as a delegated subagent."},
    "run_id":{"type":"string","description":"ID of the target workflow run (for example, from workflow_activate, workflow_find, or session context)."},
    "revision":{"type":"integer","description":"Use the latest revision returned for this run."},
    "to":{"type":"string","description":"Destination stage ID (to) from stage.transitions."},
    "ground":{"type":"string","description":
      "If the transition has multiple grounds, supply one of their IDs. Otherwise omit."},
    "basis":{"type":"string","description":"Explain what you completed or why you need to go back."}
  }
 }`
)

// workflowAuth carries the orchestrator credential required for non-delegated workflow operations.
type workflowAuth struct {
	// Token is the orchestrator credential for non-delegated sessions.
	//nolint:lll // Struct tag carries the exact MCP parameter description.
	Token string `json:"orchestrator_token,omitempty" jsonschema:"Orchestrator token from init or session context. Required for non-delegated sessions; omit when running as a delegated subagent."`
}

// credentials pairs the optional standalone orchestrator token with the admitted bridge context.
func (a workflowAuth) credentials(ctx context.Context) Caller {
	return caller(ctx, a.Token)
}

// activateInput distinguishes a fresh start from replacement.
type activateInput struct {
	workflowAuth
	// WorkflowID names the workflow definition to activate.
	WorkflowID string `json:"workflow_id"`
	// CWD is the task directory for a new non-delegated run.
	CWD *string `json:"cwd,omitempty"`
	// Description optionally summarizes the task.
	Description *string `json:"description,omitempty"`
	// RunID identifies the active run to replace.
	RunID *string `json:"run_id,omitempty"`
	// Revision is the observed revision of the run being replaced.
	Revision *int64 `json:"revision,omitempty"`
}

// findInput selects the non-delegated orchestrator (optionally filtered by directory) or the delegated session.
type findInput struct {
	workflowAuth
	// CWD optionally filters non-delegated runs to an exact absolute directory.
	//nolint:lll // Struct tag carries the exact MCP parameter description.
	CWD string `json:"cwd,omitempty" jsonschema:"Optional exact absolute directory filter for non-delegated runs. Omit to search all directories or when running as a delegated subagent."`
}

// inspectInput identifies one run under the verified owner.
type inspectInput struct {
	workflowAuth
	// RunID is the target workflow run identifier.
	//nolint:lll // Struct tag carries the exact MCP parameter description.
	RunID string `json:"run_id" jsonschema:"ID of the target workflow run (for example, from workflow_activate, workflow_find, or session context)."`
}

// transitionInput selects a destination and records the agent's basis.
type transitionInput struct {
	inspectInput
	// Revision is the latest observed revision for the run.
	Revision int64 `json:"revision"`
	// To is the destination stage ID.
	To string `json:"to"`
	// Ground optionally selects one ground ID when the transition defines multiple.
	Ground *string `json:"ground,omitempty"`
	// Basis explains why the transition is being taken.
	Basis string `json:"basis"`
}

// exitInput requests an explicit end at the selected revision.
type exitInput struct {
	inspectInput
	// Revision is the latest observed revision for the run.
	Revision int64 `json:"revision" jsonschema:"Use the latest revision returned for this run."`
	// Reason explains why the workflow run is ending.
	Reason string `json:"reason" jsonschema:"Why the workflow is ending."`
}

// definitionOutput describes a permitted workflow.
type definitionOutput struct {
	// ID is the workflow definition identifier.
	ID string `json:"id"`
	// Description summarizes the workflow for discovery output.
	Description string `json:"description"`
}

// workflowListOutput lists current choices independently of delegation rights.
type workflowListOutput struct {
	// Workflows lists the definitions currently available to the caller.
	Workflows []definitionOutput `json:"workflows"`
}

// candidateOutput identifies an unfinished task for explicit selection.
type candidateOutput struct {
	// RunID is the workflow run identifier.
	RunID string `json:"run_id"`
	// WorkflowID is the workflow definition identifier.
	WorkflowID string `json:"workflow_id"`
	// StageID is the run's current stage identifier.
	StageID string `json:"stage_id"`
	// CWD is the task working directory.
	CWD string `json:"cwd"`
	// Description is the optional task summary.
	Description string `json:"description,omitempty"`
	// UpdatedAt is the RFC3339Nano timestamp of the last update.
	UpdatedAt string `json:"updated_at"`
}

// findOutput keeps independent tasks distinct even in the same directory.
type findOutput struct {
	// Runs lists the active workflow runs visible to the caller.
	Runs []candidateOutput `json:"runs"`
}

// registerWorkflows installs the fixed workflow group on the shared SDK server.
func (s *Service) registerWorkflows() {
	const (
		list     = "List workflows you can start."
		activate = "Start a workflow and return its run_id, revision, and initial stage " +
			"(at most one active run per orchestrator or delegated session). " +
			"If a start response is lost, check workflow_find before starting again. " +
			"To replace an active run, supply its run_id and revision instead; " +
			"if replacement is uncertain, call workflow_inspect on the original run_id before retrying."
		find = "List your active workflow runs without revision or instructions; " +
			"pass a returned run_id to workflow_inspect before acting."
		inspect    = "Get the current revision, full instructions, and available transitions, or check how a run ended."
		transition = "Move to a stage listed in stage.transitions. " +
			"If the result is uncertain, call workflow_inspect before retrying."
		exit = "End a run at any stage, including a final stage. " +
			"If the result is uncertain, call workflow_inspect before retrying."
	)
	addWorkflow(s, toolWorkflowList, list, readOnlyAnnotations(), s.listWorkflows)
	addWorkflow(s, toolActivate, activate, writeAnnotations(true, false, false), s.activate)
	addWorkflow(s, toolFind, find, readOnlyAnnotations(), s.find)
	addWorkflow(s, toolInspect, inspect, readOnlyAnnotations(), s.inspect)
	addWorkflow(s, toolTransition, transition, writeAnnotations(false, false, false), s.transition)
	addWorkflow(s, toolExit, exit, writeAnnotations(true, false, false), s.exit)
}

// addWorkflow admits each workflow tool request before delegating to the handler.
func addWorkflow[In, Out any](
	s *Service,
	name, description string,
	annotations *mcp.ToolAnnotations,
	run func(context.Context, In) (Out, error),
) {
	//nolint:exhaustruct_v5 // Registration supplies the input schema; the SDK defaults output and metadata.
	tool := &mcp.Tool{Name: name, Description: description, Annotations: annotations}
	switch name {
	case toolActivate:
		tool.InputSchema = jsontext.Value(activateSchema)
	case toolTransition:
		tool.InputSchema = jsontext.Value(transitionSchema)
	}
	addTool(s, tool, func(ctx context.Context, req *mcp.CallToolRequest, in In) (Out, error) {
		var zero Out
		ctx, release, err := s.admitTool(ctx, req)
		if err != nil {
			return zero, err
		}
		defer release()
		return run(ctx, in)
	})
}

// listWorkflows returns permitted workflows from the active workflow catalog.
func (s *Service) listWorkflows(ctx context.Context, _ struct{}) (workflowListOutput, error) {
	defs, err := s.usecase.ListWorkflows(ctx, boundSession(ctx))
	if err != nil {
		return workflowListOutput{}, err
	}
	return workflowListOutput{Workflows: toWorkflowOutputs(defs)}, nil
}

// toWorkflowOutputs converts workflow definitions into public MCP list entries.
func toWorkflowOutputs(defs []workflow.Definition) []definitionOutput {
	out := make([]definitionOutput, 0, len(defs))
	for i := range defs {
		d := &defs[i]
		out = append(out, definitionOutput{
			ID:          d.ID,
			Description: d.Description,
		})
	}
	return out
}

// activate rejects mixed request modes before invoking workflow activation.
func (s *Service) activate(ctx context.Context, in activateInput) (runOutput, error) {
	const (
		missing = "Supply an available workflow_id."
		mode    = "Supply both run_id and revision to replace an active run, or omit both to start a new run."
	)
	if strings.TrimSpace(in.WorkflowID) == "" {
		return runOutput{}, invalidToolArgumentError(missing)
	}
	input := Activation{
		WorkflowID:  in.WorkflowID,
		CWD:         mo.PointerToOption(in.CWD),
		Description: mo.PointerToOption(in.Description),
		Replace:     mo.None[Selection](),
	}
	switch {
	case in.RunID != nil && in.Revision != nil:
		input.Replace = mo.Some(Selection{
			ID:       *in.RunID,
			Revision: *in.Revision,
		})
	case in.RunID != nil || in.Revision != nil:
		return runOutput{}, invalidToolArgumentError(mode)
	}
	run, err := s.usecase.ActivateWorkflow(ctx, in.credentials(ctx), input)
	if err != nil {
		return runOutput{}, err
	}
	return describeRun(run, true, true), nil
}

// find returns selectable references without attaching to a task.
func (s *Service) find(ctx context.Context, in findInput) (findOutput, error) {
	runs, err := s.usecase.FindWorkflows(ctx, in.credentials(ctx), in.CWD)
	if err != nil {
		return findOutput{}, err
	}
	out := make([]candidateOutput, 0, len(runs))
	for _, r := range runs {
		out = append(out, candidateOutput{
			RunID:       r.ID,
			WorkflowID:  r.WorkflowID,
			StageID:     r.StageID,
			CWD:         r.CWD,
			Description: r.Description,
			UpdatedAt:   r.UpdatedAt.Format(time.RFC3339Nano),
		})
	}
	return findOutput{Runs: out}, nil
}

// inspect returns full guidance for an active run or its disposition.
func (s *Service) inspect(ctx context.Context, in inspectInput) (runOutput, error) {
	run, err := s.usecase.InspectWorkflow(ctx, in.credentials(ctx), in.RunID)
	if err != nil {
		return runOutput{}, err
	}
	return describeRun(run, true, false), nil
}

// transition requests a revision-guarded stage change.
func (s *Service) transition(ctx context.Context, in transitionInput) (runOutput, error) {
	run, first, err := s.usecase.TransitionWorkflow(ctx, in.credentials(ctx), Move{
		Run: Selection{
			ID:       in.RunID,
			Revision: in.Revision,
		},
		To:     in.To,
		Ground: mo.PointerToOption(in.Ground),
		Basis:  in.Basis,
	})
	if err != nil {
		return runOutput{}, err
	}
	return describeRun(run, first, false), nil
}

// exit closes the selected run at the observed revision.
func (s *Service) exit(ctx context.Context, in exitInput) (runOutput, error) {
	run, err := s.usecase.ExitWorkflow(ctx, in.credentials(ctx), Selection{
		ID:       in.RunID,
		Revision: in.Revision,
	}, in.Reason)
	if err != nil {
		return runOutput{}, err
	}
	return describeRun(run, false, false), nil
}
