// Package orchestrator manages caller identity verification and orchestrator credential issuance.
package orchestrator

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/mcp"
	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/usecase/hook"
)

// Service verifies caller identities and issues durable orchestrator credentials.
type Service struct {
	repo    Repository
	dirs    ProjectDirResolver
	faults  WriteFaultReader
	catalog Catalog
	now     func() time.Time
}

var (
	_ mcp.OrchestratorUsecase = (*Service)(nil)
	_ hook.Orchestrators      = (*Service)(nil)
)

// New constructs the orchestrator authentication and initialization service.
func New(
	repo Repository,
	dirs ProjectDirResolver,
	faults WriteFaultReader,
	catalog Catalog,
	now func() time.Time,
) *Service {
	return &Service{
		repo:    repo,
		dirs:    dirs,
		faults:  faults,
		catalog: catalog,
		now:     now,
	}
}

// Initialize issues a credential only after its verifier has been committed and embeds permitted catalogs.
func (s *Service) Initialize(
	ctx context.Context,
	sessionID mo.Option[string],
	cwd mo.Option[string],
) (mcp.Initialization, error) {
	actor, err := s.Identify(ctx, sessionID)
	if err != nil {
		return mcp.Initialization{}, err
	}
	token, err := s.createOrchestrator(ctx, actor, cwd)
	if err != nil {
		return mcp.Initialization{}, err
	}
	access := s.catalog.DiscoveryToolAccess(actor)
	var subagents []mcp.Subagent
	if access.Subagents {
		var discovered []Subagent
		discovered, err = s.catalog.DiscoverSubagents(ctx, actor)
		if err != nil {
			return mcp.Initialization{}, err
		}
		subagents = make([]mcp.Subagent, 0, len(discovered))
		for _, agent := range discovered {
			subagents = append(subagents, mcp.Subagent{
				Name:        agent.Name,
				Description: agent.Description,
			})
		}
	}
	var workflows []workflow.Definition
	if access.Workflows {
		workflows = s.catalog.WorkflowCatalog().List(actor.Agent)
	}
	return mcp.Initialization{
		Token:     token,
		Subagents: subagents,
		Workflows: workflows,
	}, nil
}

// InitializeForStartup issues a credential during startup hooks, including starting delegated sessions.
func (s *Service) InitializeForStartup(
	ctx context.Context,
	sessionID mo.Option[string],
	cwd mo.Option[string],
) (hook.Initialization, error) {
	actor, err := s.IdentifyForDiscovery(ctx, sessionID)
	if err != nil {
		return hook.Initialization{}, err
	}
	token, err := s.createOrchestrator(ctx, actor, cwd)
	if err != nil {
		return hook.Initialization{}, err
	}
	return hook.Initialization{
		Token: token,
		Actor: actor,
	}, nil
}

// createOrchestrator commits a fresh bearer verifier and optional root workspace origin for the resolved actor.
func (s *Service) createOrchestrator(
	ctx context.Context,
	actor state.Identity,
	cwd mo.Option[string],
) (string, error) {
	token := newBearer()
	record := NewOrchestrator{
		ParentSessionID: actor.SessionID,
		TokenHash:       tokenVerifier(token),
		InitializedAt:   s.now(),
		CWD:             mo.None[string](),
		PhysicalCWD:     mo.None[string](),
		GitCommonDir:    mo.None[string](),
	}
	if actor.SessionID.IsNone() {
		if rawCWD, ok := cwd.Get(); ok {
			if err := s.resolveOrchestratorOrigin(ctx, rawCWD, &record); err != nil {
				return "", err
			}
		}
	}
	if err := s.repo.CreateOrchestrator(ctx, record); err != nil {
		return "", fmt.Errorf("initialize orchestrator: %w", err)
	}
	return token, nil
}

// resolveOrchestratorOrigin populates physical_cwd and git_common_dir best-effort without failing initialization.
func (s *Service) resolveOrchestratorOrigin(ctx context.Context, rawCWD string, record *NewOrchestrator) error {
	physical, err := s.dirs.ResolveWorkingDirectory(rawCWD)
	if err != nil {
		slog.WarnContext(ctx, "Working directory not recorded for orchestrator", "cwd", rawCWD, "error", err)
		return nil
	}
	record.CWD = mo.Some(rawCWD)
	record.PhysicalCWD = mo.Some(physical)
	gitCommonDir, gitErr := s.dirs.ResolveGitCommonDir(ctx, physical)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if gitErr != nil {
		slog.WarnContext(ctx, "Git project not recorded for orchestrator", "cwd", physical, "error", gitErr)
	} else {
		record.GitCommonDir = gitCommonDir
	}
	return nil
}
