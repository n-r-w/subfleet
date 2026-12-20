package mcp

import (
	"context"
	"errors"

	"github.com/samber/mo"

	mcpcontroller "github.com/n-r-w/subfleet/internal/controller/mcp"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// ListWorkflows returns permitted workflows from one enabled catalog snapshot.
func (s *Service) ListWorkflows(
	ctx context.Context,
	sessionID mo.Option[string],
) ([]workflow.Definition, error) {
	catalog, err := s.requireWorkflowCatalog()
	if err != nil {
		return nil, err
	}
	actor, err := s.workflowCaller(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	return catalog.List(actor.Agent), nil
}

// ActivateWorkflow starts or replaces a workflow run against one enabled catalog snapshot.
func (s *Service) ActivateWorkflow(
	ctx context.Context,
	creds mcpcontroller.Caller,
	req mcpcontroller.Activation,
) (_ workflow.Run, err error) {
	catalog, err := s.requireWorkflowCatalog()
	if err != nil {
		return workflow.Run{}, err
	}
	actor, err := s.workflowAuthorizedCaller(ctx, creds)
	if err != nil {
		return workflow.Run{}, err
	}
	call, err := s.beginCall(ctx, &actor, creds.Binding, invocation(activateCall))
	if err != nil {
		return workflow.Run{}, err
	}
	defer func() { s.finishCall(ctx, call, mo.None[WaitResult](), err) }()
	replace := mo.None[Selection]()
	if selected, ok := req.Replace.Get(); ok {
		replace = mo.Some(Selection(selected))
	}
	external := actor.SessionID.IsNone() && creds.Binding.IsNone()
	return s.workflows.Activate(ctx, s.workflowWriter(actor, call.ID), Activation{
		Catalog:     catalog,
		WorkflowID:  req.WorkflowID,
		CWD:         mo.TupleToOption(req.CWD.OrEmpty(), external),
		Description: req.Description,
		Replace:     replace,
	})
}

// FindWorkflows returns unfinished workflow runs accessible to the authorized caller.
func (s *Service) FindWorkflows(
	ctx context.Context,
	creds mcpcontroller.Caller,
	cwd string,
) ([]mcpcontroller.Candidate, error) {
	if checkErr := s.requireContinuation(creds.Binding); checkErr != nil {
		return nil, checkErr
	}
	actor, err := s.workflowAuthorizedCaller(ctx, creds)
	if err != nil {
		return nil, err
	}
	candidates, err := s.workflows.Find(ctx, actor, cwd)
	if err != nil {
		return nil, err
	}
	out := make([]mcpcontroller.Candidate, 0, len(candidates))
	for _, candidate := range candidates {
		out = append(out, mcpcontroller.Candidate(candidate))
	}
	return out, nil
}

// InspectWorkflow returns the current state and guidance for one authorized workflow run.
func (s *Service) InspectWorkflow(
	ctx context.Context,
	creds mcpcontroller.Caller,
	runID string,
) (workflow.Run, error) {
	if checkErr := s.requireContinuation(creds.Binding); checkErr != nil {
		return workflow.Run{}, checkErr
	}
	actor, err := s.workflowAuthorizedCaller(ctx, creds)
	if err != nil {
		return workflow.Run{}, err
	}
	return s.workflows.Inspect(ctx, actor, runID)
}

// TransitionWorkflow moves an authorized workflow run to a permitted destination stage.
func (s *Service) TransitionWorkflow(
	ctx context.Context,
	creds mcpcontroller.Caller,
	req mcpcontroller.Move,
) (_ workflow.Run, _ bool, err error) {
	if checkErr := s.requireContinuation(creds.Binding); checkErr != nil {
		return workflow.Run{}, false, checkErr
	}
	actor, err := s.workflowAuthorizedCaller(ctx, creds)
	if err != nil {
		return workflow.Run{}, false, err
	}
	call, err := s.beginCall(ctx, &actor, creds.Binding, invocation(transitionCall))
	if err != nil {
		return workflow.Run{}, false, err
	}
	defer func() { s.finishCall(ctx, call, mo.None[WaitResult](), err) }()
	transition, err := s.workflows.Transition(ctx, s.workflowWriter(actor, call.ID), Move{
		Run:    Selection(req.Run),
		To:     req.To,
		Basis:  req.Basis,
		Ground: req.Ground,
	})
	if err != nil {
		return workflow.Run{}, false, err
	}
	return transition.Run, transition.FirstVisit, nil
}

// ExitWorkflow ends an authorized workflow run at the observed revision.
func (s *Service) ExitWorkflow(
	ctx context.Context,
	creds mcpcontroller.Caller,
	run mcpcontroller.Selection,
	reason string,
) (_ workflow.Run, err error) {
	if checkErr := s.requireContinuation(creds.Binding); checkErr != nil {
		return workflow.Run{}, checkErr
	}
	actor, err := s.workflowAuthorizedCaller(ctx, creds)
	if err != nil {
		return workflow.Run{}, err
	}
	call, err := s.beginCall(ctx, &actor, creds.Binding, invocation(exitCall))
	if err != nil {
		return workflow.Run{}, err
	}
	defer func() { s.finishCall(ctx, call, mo.None[WaitResult](), err) }()
	return s.workflows.Exit(ctx, s.workflowWriter(actor, call.ID), Selection(run), reason)
}

// workflowWriter observes residency only to preserve last-activity accounting.
func (s *Service) workflowWriter(actor delegation.Identity, callID mo.Option[string]) WorkflowCaller {
	id, delegated := actor.SessionID.Get()
	return WorkflowCaller{
		Identity: actor,
		CallID:   callID,
		Resident: delegated && s.sessions.Resident(id),
	}
}

// requireContinuation preserves existing catalog gating for external and delegated clients.
// A managed caller can always act on its own saved graph.
func (s *Service) requireContinuation(binding mo.Option[delegation.ManagedBinding]) error {
	if binding.IsSome() {
		return nil
	}
	_, err := s.requireWorkflowCatalog()
	return err
}

// requireWorkflowCatalog loads one active workflow catalog snapshot and fails when workflows are disabled.
func (s *Service) requireWorkflowCatalog() (config.WorkflowCatalog, error) {
	catalog := s.catalog.WorkflowCatalog()
	if !catalog.Enabled() {
		return config.WorkflowCatalog{}, workflow.ErrWorkflowsUnavailable
	}
	return catalog, nil
}

// workflowCaller identifies the caller and reports non-rejection storage failures via workflow diagnostics.
func (s *Service) workflowCaller(
	ctx context.Context,
	sessionID mo.Option[string],
) (delegation.Identity, error) {
	actor, err := s.orchestrators.Identify(ctx, sessionID)
	if err != nil {
		if _, refused := errors.AsType[delegation.RejectionError](err); !refused {
			return delegation.Identity{}, s.workflows.ReportIdentityFailure(ctx, err)
		}
	}
	return actor, err
}

// workflowAuthorizedCaller resolves a delegated caller by bound session or a standalone caller by orchestrator token.
func (s *Service) workflowAuthorizedCaller(
	ctx context.Context,
	creds mcpcontroller.Caller,
) (delegation.Identity, error) {
	if creds.Credentials.SessionID.IsSome() {
		return s.workflowCaller(ctx, creds.Credentials.SessionID)
	}
	actor, err := s.verifyOwner(ctx, creds)
	if err != nil {
		if _, refused := errors.AsType[delegation.RejectionError](err); !refused {
			return delegation.Identity{}, s.workflows.ReportIdentityFailure(ctx, err)
		}
	}
	return actor, err
}
