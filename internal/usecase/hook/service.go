package hook

import (
	"context"
	"errors"
	"fmt"

	"github.com/samber/mo"

	httpcontroller "github.com/n-r-w/subfleet/internal/controller/http"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// Service orchestrates daemon-side responses for client SessionStart and compaction-restore hooks.
type Service struct {
	catalog       Catalog
	orchestrators Orchestrators
	status        SessionStatus
	workflows     Workflows
}

var _ httpcontroller.HookUsecase = (*Service)(nil)

// New binds catalog, orchestrator, status, and workflow use cases for client hook endpoints.
func New(catalog Catalog, orchestrators Orchestrators, status SessionStatus, workflows Workflows) *Service {
	return &Service{
		catalog:       catalog,
		orchestrators: orchestrators,
		status:        status,
		workflows:     workflows,
	}
}

// SessionStart resolves caller permissions (including starting delegated sessions) and initializes an orchestrator.
func (s *Service) SessionStart(
	ctx context.Context,
	sessionID mo.Option[string],
	cwd mo.Option[string],
) (httpcontroller.HookSessionStartResult, error) {
	actor, err := s.orchestrators.IdentifyForDiscovery(ctx, sessionID)
	if err != nil {
		return httpcontroller.HookSessionStartResult{}, fmt.Errorf("%w: %w", httpcontroller.ErrHookForbidden, err)
	}
	snapshot, err := s.catalog.StartupCatalog(ctx, actor)
	if err != nil {
		return httpcontroller.HookSessionStartResult{}, err
	}
	workflows, subagents := permittedCatalogs(snapshot, actor, sessionID.IsPresent())
	needInit := snapshot.Access.Init
	if !needInit && len(workflows) == 0 {
		workflows, subagents = nil, nil
	}
	result := httpcontroller.HookSessionStartResult{
		OrchestratorInstructions: "",
		OrchestratorToken:        "",
		Subagents:                subagents,
		Workflows:                workflows,
	}
	if sessionID.IsAbsent() {
		result.OrchestratorInstructions = snapshot.OrchestratorInstructions
	}
	if needInit {
		initRes, initErr := s.orchestrators.InitializeForStartup(ctx, sessionID, cwd)
		if initErr != nil {
			return httpcontroller.HookSessionStartResult{}, initErr
		}
		result.OrchestratorToken = initRes.Token
	}
	return result, nil
}

// Restore resolves the active workflow run, live/suspended sessions, and permitted catalogs after compaction.
func (s *Service) Restore(
	ctx context.Context,
	sessionID mo.Option[string],
	token string,
) (httpcontroller.HookRestoreResult, error) {
	if sessionID.IsPresent() {
		return s.restoreDelegated(ctx, sessionID, token)
	}
	return s.restoreMain(ctx, token)
}

// restoreDelegated restores a delegated session's catalogs, active workflow, and any verified child sessions.
func (s *Service) restoreDelegated(
	ctx context.Context,
	sessionID mo.Option[string],
	token string,
) (httpcontroller.HookRestoreResult, error) {
	actor, err := s.orchestrators.IdentifyForDiscovery(ctx, sessionID)
	if err != nil {
		return httpcontroller.HookRestoreResult{}, fmt.Errorf("%w: %w", httpcontroller.ErrHookForbidden, err)
	}
	snapshot, err := s.catalog.StartupCatalog(ctx, actor)
	if err != nil {
		return httpcontroller.HookRestoreResult{}, err
	}
	workflows, subagents := permittedCatalogs(snapshot, actor, true)
	res := httpcontroller.HookRestoreResult{
		OrchestratorInstructions: "",
		OrchestratorToken:        "",
		Workflows:                workflows,
		Subagents:                subagents,
		WorkflowRun:              s.findActiveWorkflow(ctx, actor),
		Sessions:                 nil,
	}
	if token != "" {
		creds := delegation.Credentials{
			SessionID: sessionID,
			Token:     token,
		}
		verified, verifyErr := s.orchestrators.VerifyOrchestrator(ctx, creds)
		if verifyErr != nil {
			if _, rejected := errors.AsType[delegation.RejectionError](verifyErr); !rejected {
				return httpcontroller.HookRestoreResult{}, verifyErr
			}
		} else {
			res.OrchestratorToken = token
			res.Sessions = s.activeSubagents(ctx, verified.OrchestratorID.OrEmpty())
		}
	}
	return res, nil
}

// restoreMain restores a verified top-level orchestrator's catalogs, active standalone run, and child sessions.
func (s *Service) restoreMain(ctx context.Context, token string) (httpcontroller.HookRestoreResult, error) {
	if token == "" {
		return httpcontroller.HookRestoreResult{}, nil
	}
	creds := delegation.Credentials{
		SessionID: mo.None[string](),
		Token:     token,
	}
	actor, err := s.orchestrators.VerifyOrchestrator(ctx, creds)
	if err != nil {
		if rejection, ok := errors.AsType[delegation.RejectionError](err); ok &&
			rejection.Reason() == delegation.InvalidOrchestratorToken {
			return httpcontroller.HookRestoreResult{}, nil
		}
		return httpcontroller.HookRestoreResult{}, err
	}
	snapshot, err := s.catalog.StartupCatalog(ctx, actor)
	if err != nil {
		return httpcontroller.HookRestoreResult{}, err
	}
	workflows, subagents := permittedCatalogs(snapshot, actor, false)
	return httpcontroller.HookRestoreResult{
		OrchestratorInstructions: snapshot.OrchestratorInstructions,
		OrchestratorToken:        token,
		Workflows:                workflows,
		Subagents:                subagents,
		WorkflowRun:              s.findActiveWorkflow(ctx, actor),
		Sessions:                 s.activeSubagents(ctx, actor.OrchestratorID.OrEmpty()),
	}, nil
}

// permittedCatalogs resolves permitted workflows and launchable subagent roles from one catalog snapshot.
func permittedCatalogs(
	snapshot CatalogSnapshot,
	actor delegation.Identity,
	delegated bool,
) ([]httpcontroller.HookWorkflow, []httpcontroller.HookSubagent) {
	workflows := permittedWorkflows(snapshot.Workflows, actor, snapshot.Access, delegated)
	if !snapshot.Access.Subagents || len(snapshot.Subagents) == 0 {
		return workflows, nil
	}
	subagents := make([]httpcontroller.HookSubagent, 0, len(snapshot.Subagents))
	for _, a := range snapshot.Subagents {
		subagents = append(subagents, httpcontroller.HookSubagent{
			Name:        a.Name,
			Description: a.Description,
		})
	}
	return workflows, subagents
}

// findActiveWorkflow returns the full active run for actor when one exists.
func (s *Service) findActiveWorkflow(ctx context.Context, actor delegation.Identity) mo.Option[workflow.Run] {
	candidates, err := s.workflows.FindActiveRuns(ctx, actor, "")
	if err != nil || len(candidates) == 0 {
		return mo.None[workflow.Run]()
	}
	run, err := s.workflows.Inspect(ctx, actor, candidates[0].ID)
	if err != nil || run.Status != workflow.Active {
		return mo.None[workflow.Run]()
	}
	return mo.Some(run)
}

// activeSubagents returns active and suspended child sessions owned by owner.
func (s *Service) activeSubagents(ctx context.Context, owner string) []httpcontroller.HookSubagentStatus {
	views, err := s.status.Status(ctx, owner, "")
	if err != nil || len(views) == 0 {
		return nil
	}
	out := make([]httpcontroller.HookSubagentStatus, 0, len(views))
	for i := range views {
		v := &views[i]
		switch v.Status {
		case execution.Starting, execution.Running, execution.Idle, execution.Suspended:
			out = append(out, httpcontroller.HookSubagentStatus{
				SessionID:   v.LocalID,
				Agent:       v.Agent,
				Status:      string(v.Status),
				Description: v.Description,
			})
		case execution.Error:
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// permittedWorkflows lists workflows allowed for actor, omitting initial_workflow for delegated roles.
func permittedWorkflows(
	catalog config.WorkflowCatalog,
	actor delegation.Identity,
	access ToolAccess,
	delegated bool,
) []httpcontroller.HookWorkflow {
	if !access.Workflows {
		return nil
	}
	var initialID string
	if delegated {
		if role, ok := catalog.Agents[actor.Agent]; ok {
			initialID = role.InitialWorkflow.OrEmpty()
		}
	}
	defs := catalog.List(actor.Agent)
	out := make([]httpcontroller.HookWorkflow, 0, len(defs))
	for i := range defs {
		d := &defs[i]
		if delegated && initialID != "" && d.ID == initialID {
			continue
		}
		out = append(out, httpcontroller.HookWorkflow{
			ID:          d.ID,
			Description: d.Description,
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
