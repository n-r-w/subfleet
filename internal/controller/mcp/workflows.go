package mcp

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/session"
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
const (
	activateSchema = `{
  "type":"object","additionalProperties":false,"required":["workflow_id"],
  "properties":{
    "orchestrator_token":{"type":"string","description":
      "Token returned by init. Required for standalone runs; omit for delegated work."},
    "workflow_id":{"type":"string","description":
      "ID from workflow_list. For replacement, choose a different workflow."},
    "cwd":{"type":"string","description":
      "For a new standalone run use the absolute task directory. Omit otherwise."},
    "description":{"type":"string","description":
      "Optional short description of the task."},
    "run_id":{"type":"string","description":
      "Only for replacement: ID of the run to end, from your task, workflow_activate or workflow_find."},
    "revision":{"type":"integer","description":"Only for replacement: use the latest revision returned for that run."}
  }
 }`
	transitionSchema = `{
  "type":"object","additionalProperties":false,"required":["run_id","revision","to","basis"],
  "properties":{
    "orchestrator_token":{"type":"string","description":
      "Token returned by init. Required for standalone runs; omit for delegated work."},
    "run_id":{"type":"string","description":"Use the run_id from your task, workflow_activate or workflow_find."},
    "revision":{"type":"integer","description":"Use the latest revision returned for this run."},
    "to":{"type":"string","description":"Destination stage ID (to) from stage.transitions."},
    "ground":{"type":"string","description":
      "If the transition has multiple grounds, supply one of their IDs. Otherwise omit."},
    "basis":{"type":"string","description":"Explain what you completed or why you need to go back."}
  }
 }`
)

// workflowTokenInput extracts the optional standalone orchestrator token from workflow tool arguments.
type workflowTokenInput interface {
	workflowToken() string
}

// workflowAuth carries the orchestrator credential required for standalone workflow operations.
type workflowAuth struct {
	//nolint:lll // Struct tag carries the exact MCP parameter description.
	Token string `json:"orchestrator_token,omitempty" jsonschema:"Token returned by init. Required for standalone runs; omit for delegated work."`
}

func (a workflowAuth) workflowToken() string { return a.Token }

// activateInput distinguishes a fresh start from replacement.
type activateInput struct {
	workflowAuth
	WorkflowID  string  `json:"workflow_id"`
	CWD         *string `json:"cwd,omitempty"`
	Description *string `json:"description,omitempty"`
	RunID       *string `json:"run_id,omitempty"`
	Revision    *int64  `json:"revision,omitempty"`
}

// findInput selects the standalone orchestrator (optionally filtered by directory) or the delegated session.
type findInput struct {
	workflowAuth
	//nolint:lll // Struct tag carries the exact MCP parameter description.
	CWD string `json:"cwd,omitempty" jsonschema:"Optional absolute working directory filter for standalone runs. Omit for delegated work."`
}

// inspectInput identifies one run under the verified owner.
type inspectInput struct {
	workflowAuth
	RunID string `json:"run_id" jsonschema:"Use the run_id from your task, workflow_activate or workflow_find."`
}

// transitionInput selects a destination and records the agent's basis.
type transitionInput struct {
	inspectInput
	Revision int64   `json:"revision"`
	To       string  `json:"to"`
	Ground   *string `json:"ground,omitempty"`
	Basis    string  `json:"basis"`
}

// exitInput requests an explicit end at the selected revision.
type exitInput struct {
	inspectInput
	Revision int64  `json:"revision" jsonschema:"Use the latest revision returned for this run."`
	Reason   string `json:"reason"   jsonschema:"Why the workflow is ending."`
}

// definitionOutput describes a permitted workflow.
type definitionOutput struct {
	ID          string `json:"id"`
	Description string `json:"description"`
}

// workflowListOutput lists current choices independently of delegation rights.
type workflowListOutput struct {
	Workflows []definitionOutput `json:"workflows"`
}

// candidateOutput identifies an unfinished task for explicit selection.
type candidateOutput struct {
	RunID       string `json:"run_id"`
	WorkflowID  string `json:"workflow_id"`
	StageID     string `json:"stage_id"`
	CWD         string `json:"cwd"`
	Description string `json:"description,omitempty"`
	UpdatedAt   string `json:"updated_at"`
}

// findOutput keeps independent tasks distinct even in the same directory.
type findOutput struct {
	Runs []candidateOutput `json:"runs"`
}

// registerWorkflows installs the fixed workflow group on the shared SDK server.
func (s *Service) registerWorkflows() {
	const (
		list     = "List workflows you can start."
		activate = "Start a workflow to get a run_id and revision " +
			"(at most one active run per orchestrator or delegated session). " +
			"If the result is lost, check workflow_find before starting again. " +
			"To replace an active run, supply its run_id and revision instead. " +
			"If replacement is uncertain, call workflow_inspect before retrying."
		find       = "Find unfinished runs. Choose a run_id explicitly and call workflow_inspect."
		inspect    = "Get the current revision, full instructions and allowed moves, or check how a run ended."
		transition = "Move to a stage listed in stage.transitions. " +
			"If the result is uncertain, call workflow_inspect before retrying."
		exit = "End a run at any stage, including a final stage. " +
			"If the result is uncertain, call workflow_inspect before retrying."
	)
	addWorkflow(s, toolWorkflowList, list, s.listWorkflows)
	addWorkflow(s, toolActivate, activate, s.activate)
	addWorkflow(s, toolFind, find, s.find)
	addWorkflow(s, toolInspect, inspect, s.inspect)
	addWorkflow(s, toolTransition, transition, s.transition)
	addWorkflow(s, toolExit, exit, s.exit)
}

// addWorkflow verifies the caller before each workflow operation.
func addWorkflow[In, Out any](
	s *Service,
	name, description string,
	run func(context.Context, session.Identity, In) (Out, error),
) {
	//nolint:exhaustruct_v5 // The SDK infers the tool schemas and defaults the optional metadata.
	tool := &mcp.Tool{Name: name, Description: description}
	switch name {
	case toolActivate:
		tool.InputSchema = jsontext.Value(activateSchema)
	case toolTransition:
		tool.InputSchema = jsontext.Value(transitionSchema)
	}
	addTool(s, tool, func(ctx context.Context, req *mcp.CallToolRequest, in In) (Out, error) {
		var zero Out
		if !ctx.Value(catalogKey{}).(config.WorkflowCatalog).Enabled() {
			const unavailable invalidToolArgumentError = "Workflows are unavailable."
			return zero, unavailable
		}
		ctx, release, err := s.admitTool(ctx, req)
		if err != nil {
			return zero, err
		}
		defer release()
		var actor session.Identity
		if auth, ok := any(in).(workflowTokenInput); ok {
			actor, err = s.workflowAuthorizedCaller(ctx, auth.workflowToken())
		} else {
			actor, err = s.workflowCaller(ctx)
		}
		if err != nil {
			return zero, err
		}
		return run(ctx, actor, in)
	})
}

// workflowAuthorizedCaller resolves a delegated caller by bound session or a standalone caller by orchestrator token.
func (s *Service) workflowAuthorizedCaller(ctx context.Context, token string) (session.Identity, error) {
	if boundSession(ctx).IsSome() {
		return s.workflowCaller(ctx)
	}
	actor, err := s.orchestrators.VerifyOrchestrator(ctx, session.Credentials{
		SessionID: mo.None[string](),
		Token:     token,
	})
	if err != nil {
		if _, refused := errors.AsType[delegationRejectionError](err); !refused {
			return session.Identity{}, s.workflows.ReportIdentityFailure(ctx, err)
		}
	}
	return actor, err
}

// workflowCaller records storage failures without attributing them to an unverified caller.
func (s *Service) workflowCaller(ctx context.Context) (session.Identity, error) {
	actor, err := s.orchestrators.Identify(ctx, boundSession(ctx))
	if err != nil {
		if _, refused := errors.AsType[delegationRejectionError](err); !refused {
			return session.Identity{}, s.workflows.ReportIdentityFailure(ctx, err)
		}
	}
	return actor, err
}

// listWorkflows uses the same generation as middleware admission.
func (s *Service) listWorkflows(ctx context.Context, actor session.Identity, _ struct{}) (workflowListOutput, error) {
	catalog := ctx.Value(catalogKey{}).(config.WorkflowCatalog)
	return workflowListOutput{Workflows: listWorkflowOutputs(catalog, actor.Agent)}, nil
}

// listWorkflowOutputs formats permitted workflows for the caller, always non-nil.
func listWorkflowOutputs(catalog config.WorkflowCatalog, agent string) []definitionOutput {
	return toWorkflowOutputs(catalog.List(agent))
}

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

// activate rejects mixed request modes before reading a run.
func (s *Service) activate(ctx context.Context, actor session.Identity, in activateInput) (runOutput, error) {
	const (
		missing = "Supply a workflow_id from workflow_list."
		mode    = "Supply both run_id and revision to replace an active run, or omit both to start a new run."
	)
	if strings.TrimSpace(in.WorkflowID) == "" {
		return runOutput{}, invalidToolArgumentError(missing)
	}
	input := Activation{
		Catalog:     ctx.Value(catalogKey{}).(config.WorkflowCatalog),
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
	run, err := s.workflows.Activate(ctx, actor, input)
	if err != nil {
		return runOutput{}, err
	}
	return describeRun(run, true, true), nil
}

// find returns selectable references without attaching to a task.
func (s *Service) find(ctx context.Context, actor session.Identity, in findInput) (findOutput, error) {
	runs, err := s.workflows.Find(ctx, actor, in.CWD)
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
func (s *Service) inspect(ctx context.Context, actor session.Identity, in inspectInput) (runOutput, error) {
	run, err := s.workflows.Inspect(ctx, actor, in.RunID)
	if err != nil {
		return runOutput{}, err
	}
	return describeRun(run, true, false), nil
}

// transition requests a revision-guarded stage change.
func (s *Service) transition(ctx context.Context, actor session.Identity, in transitionInput) (runOutput, error) {
	run, first, err := s.workflows.Transition(ctx, actor, Move{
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
func (s *Service) exit(ctx context.Context, actor session.Identity, in exitInput) (runOutput, error) {
	run, err := s.workflows.Exit(ctx, actor, Selection{
		ID:       in.RunID,
		Revision: in.Revision,
	}, in.Reason)
	if err != nil {
		return runOutput{}, err
	}
	return describeRun(run, false, false), nil
}
