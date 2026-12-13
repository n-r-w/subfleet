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
    "session_token":{"type":"string","description":"Task proof. Required only for delegated calls."},
    "workflow_id":{"type":"string","description":"ID from workflow_list."},
    "start_key":{"type":"string","description":"Unique task key. Reuse only for the same retry."},
    "cwd":{"type":"string","description":"Absolute directory for new main tasks. Repeat exactly on retry."},
    "run_id":{"type":"string","description":"Only for replacement: ID of the run to end."},
    "revision":{"type":"integer","description":"Required only for replacement: observed run revision."}
  }
 }`
	transitionSchema = `{
  "type":"object","additionalProperties":false,"required":["run_id","revision","to","basis"],
  "properties":{
    "session_token":{"type":"string","description":"Task proof. Required only for delegated calls."},
    "run_id":{"type":"string","description":"Run ID from workflow_activate or workflow_find."},
    "revision":{"type":"integer","description":"Last observed run revision."},
    "to":{"type":"string","description":"Destination ID from stage.transitions."},
    "ground":{"type":"string","description":"Choose one of multiple grounds. Omit if none."},
    "basis":{"type":"string","description":"Facts supporting this move."}
  }
 }`
)

// activateInput distinguishes a fresh start or retry from replacement.
type activateInput struct {
	initInput
	WorkflowID string  `json:"workflow_id"`
	StartKey   *string `json:"start_key,omitempty"`
	CWD        *string `json:"cwd,omitempty"`
	RunID      *string `json:"run_id,omitempty"`
	Revision   *int64  `json:"revision,omitempty"`
}

// findInput selects the main task directory or the delegated session.
type findInput struct {
	initInput
	CWD string `json:"cwd,omitempty" jsonschema:"Absolute task directory for main registrations. Omit for delegated work."`
}

// inspectInput identifies one run under the verified owner.
type inspectInput struct {
	initInput
	RunID string `json:"run_id" jsonschema:"Run ID from workflow_activate or workflow_find."`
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
	Revision int64  `json:"revision" jsonschema:"Last observed run revision."`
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
	RunID      string `json:"run_id"`
	WorkflowID string `json:"workflow_id"`
	StageID    string `json:"stage_id"`
	CWD        string `json:"cwd"`
	UpdatedAt  string `json:"updated_at"`
}

// findOutput keeps independent tasks distinct even in the same directory.
type findOutput struct {
	Runs []candidateOutput `json:"runs"`
}

// registerWorkflows installs the fixed workflow group on the shared SDK server.
func (s *Service) registerWorkflows() {
	const (
		list       = "List workflows you can start."
		activate   = "Supply a fresh start_key for new work or run_id and revision for replacement."
		find       = "Find unfinished runs. Choose a run_id explicitly and call workflow_inspect."
		inspect    = "Recover full instructions and allowed moves, or check a closed run."
		transition = "Move to an available stage with a completion basis. Inspect before retrying an uncertain change."
		exit       = "End a run explicitly at any stage, including a final stage."
	)
	addWorkflow(s, toolWorkflowList, list, s.listWorkflows)
	addWorkflow(s, toolActivate, activate, s.activate)
	addWorkflow(s, toolFind, find, s.find)
	addWorkflow(s, toolInspect, inspect, s.inspect)
	addWorkflow(s, toolTransition, transition, s.transition)
	addWorkflow(s, toolExit, exit, s.exit)
}

// addWorkflow checks session proof before each workflow operation.
func addWorkflow[In interface {
	access(context.Context) session.Access
}, Out any](s *Service, name, description string, run func(context.Context, session.Identity, In) (Out, error)) {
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
		ctx, release, err := s.admitTool(ctx, req)
		if err != nil {
			return zero, err
		}
		defer release()
		actor, err := s.delegation.Identify(ctx, in.access(ctx))
		if err != nil {
			if _, refused := errors.AsType[delegationRejectionError](err); !refused {
				return zero, s.workflows.ReportIdentityFailure(ctx, err)
			}
			return zero, err
		}
		return run(ctx, actor, in)
	})
}

// listWorkflows uses the same generation as middleware admission.
func (s *Service) listWorkflows(ctx context.Context, actor session.Identity, _ initInput) (workflowListOutput, error) {
	catalog := ctx.Value(catalogKey{}).(config.WorkflowCatalog)
	defs := catalog.List(actor.Agent, actor.SessionID.IsSome())
	out := make([]definitionOutput, 0, len(defs))
	for i := range defs {
		d := &defs[i]
		out = append(out, definitionOutput{
			ID:          d.ID,
			Description: d.Description,
		})
	}
	return workflowListOutput{Workflows: out}, nil
}

// activate rejects mixed request modes before reading a run.
func (s *Service) activate(ctx context.Context, actor session.Identity, in activateInput) (runOutput, error) {
	const (
		missing = "Supply a workflow_id from workflow_list."
		mode    = "Use a nonblank start_key for new work or run_id and revision for replacement."
	)
	if strings.TrimSpace(in.WorkflowID) == "" {
		return runOutput{}, invalidToolArgumentError(missing)
	}
	input := Activation{
		Catalog:    ctx.Value(catalogKey{}).(config.WorkflowCatalog),
		WorkflowID: in.WorkflowID,
		StartKey:   mo.PointerToOption(in.StartKey),
		CWD:        mo.PointerToOption(in.CWD),
		Replace:    mo.None[Selection](),
	}
	switch {
	case in.RunID != nil && in.Revision != nil && in.StartKey == nil:
		input.Replace = mo.Some(Selection{
			ID:       *in.RunID,
			Revision: *in.Revision,
		})
	case in.RunID != nil || in.Revision != nil || in.StartKey == nil || strings.TrimSpace(*in.StartKey) == "":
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
			RunID:      r.ID,
			WorkflowID: r.WorkflowID,
			StageID:    r.StageID,
			CWD:        r.CWD,
			UpdatedAt:  r.UpdatedAt.Format(time.RFC3339Nano),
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
