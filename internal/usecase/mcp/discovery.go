package mcp

import (
	"context"
	"errors"

	"github.com/samber/mo"

	mcpcontroller "github.com/n-r-w/subfleet/internal/controller/mcp"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// ToolAccess resolves discovery permissions for the bound caller session.
func (s *Service) ToolAccess(
	ctx context.Context,
	sessionID mo.Option[string],
	binding mo.Option[delegation.ManagedBinding],
) (mcpcontroller.ToolAccess, error) {
	var actor delegation.Identity
	var err error
	if managed, ok := binding.Get(); ok {
		actor, err = s.managedMemoryActor(ctx, managed)
		if errors.Is(err, memory.ErrTargetNotFound) {
			// A binding without recorded history still retains its non-memory discovery grants.
			actor, err = managedActor(managed), nil
		}
	} else if sessionID.IsSome() {
		actor, err = s.orchestrators.IdentifyForDiscovery(ctx, sessionID)
	} else {
		actor = managedActor(delegation.ManagedBinding{})
		actor.OrchestratorID = mo.None[string]()
	}
	if err != nil {
		return mcpcontroller.ToolAccess{}, err
	}
	return mcpcontroller.ToolAccess(s.catalog.ToolAccess(actor)), nil
}

// Initialize issues an orchestrator credential and embeds permitted catalogs from one configuration snapshot.
func (s *Service) Initialize(
	ctx context.Context,
	caller mcpcontroller.Caller, cwd mo.Option[string],
) (mcpcontroller.Initialization, error) {
	if binding, ok := caller.Binding.Get(); ok {
		return s.initialization(ctx, managedMarker, managedActor(binding))
	}
	token, actor, err := s.orchestrators.Initialize(ctx, caller.Credentials.SessionID, cwd)
	if err != nil {
		return mcpcontroller.Initialization{}, err
	}
	return s.initialization(ctx, token, actor)
}

// initialization loads a single catalog snapshot for actor and assembles the MCP Initialize reply.
func (s *Service) initialization(
	ctx context.Context,
	token string,
	actor delegation.Identity,
) (mcpcontroller.Initialization, error) {
	snapshot, err := s.catalog.InitCatalog(ctx, actor)
	if err != nil {
		return mcpcontroller.Initialization{}, err
	}
	var subagents []mcpcontroller.Subagent
	if snapshot.Access.Subagents {
		subagents = toControllerSubagents(snapshot.Subagents)
	}
	var workflows []workflow.Definition
	if snapshot.Access.Workflows {
		workflows = snapshot.Workflows.List(actor.Agent)
	}
	return mcpcontroller.Initialization{
		Token:     token,
		Subagents: subagents,
		Workflows: workflows,
	}, nil
}

// ListWorkflowPreviews returns permitted workflow definitions for MCP prompts/list without gating on enabled state.
func (s *Service) ListWorkflowPreviews(
	ctx context.Context,
	sessionID mo.Option[string],
) ([]workflow.Definition, error) {
	actor, err := s.workflowCaller(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	return s.catalog.WorkflowCatalog().List(actor.Agent), nil
}

// GetWorkflowPreview looks up one permitted workflow definition for MCP prompts/get without gating on enabled state.
func (s *Service) GetWorkflowPreview(
	ctx context.Context,
	sessionID mo.Option[string],
	workflowID string,
) (mo.Option[mcpcontroller.WorkflowPreview], error) {
	actor, err := s.workflowCaller(ctx, sessionID)
	if err != nil {
		return mo.None[mcpcontroller.WorkflowPreview](), err
	}
	def, ok := s.catalog.WorkflowCatalog().Lookup(actor.Agent, workflowID)
	if !ok {
		return mo.None[mcpcontroller.WorkflowPreview](), nil
	}
	return mo.Some(mcpcontroller.WorkflowPreview{
		Definition: def,
		Delegated:  actor.SessionID.IsSome(),
	}), nil
}

// toControllerSubagents converts usecase-owned subagent summaries into MCP controller summaries.
func toControllerSubagents(agents []Subagent) []mcpcontroller.Subagent {
	out := make([]mcpcontroller.Subagent, 0, len(agents))
	for _, agent := range agents {
		out = append(out, mcpcontroller.Subagent(agent))
	}
	return out
}
