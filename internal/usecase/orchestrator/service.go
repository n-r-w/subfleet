// Package orchestrator manages caller identity verification and orchestrator credential issuance.
package orchestrator

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
	"github.com/n-r-w/subfleet/internal/usecase/hook"
	mcpuc "github.com/n-r-w/subfleet/internal/usecase/mcp"
)

// Service verifies caller identities and issues durable orchestrator credentials.
type Service struct {
	repo   Repository
	dirs   ProjectDirResolver
	faults WriteFaultReader
	now    func() time.Time
	// mu guards listings.
	mu sync.Mutex
	// listings maps active attempt verifier keys to their live bridge discovery state.
	listings map[string]bridgeListing
}

var (
	_ executionuc.BindingIssuer = (*Service)(nil)
	_ mcpuc.Orchestrators       = (*Service)(nil)
	_ hook.Orchestrators        = (*Service)(nil)
)

// New constructs the orchestrator authentication and initialization service.
func New(
	repo Repository,
	dirs ProjectDirResolver,
	faults WriteFaultReader,
	now func() time.Time,
) *Service {
	return &Service{
		repo:     repo,
		dirs:     dirs,
		faults:   faults,
		now:      now,
		mu:       sync.Mutex{},
		listings: make(map[string]bridgeListing),
	}
}

// Initialize issues a credential only after its verifier has been committed.
func (s *Service) Initialize(
	ctx context.Context,
	sessionID mo.Option[string],
	cwd mo.Option[string],
) (string, delegation.Identity, error) {
	actor, err := s.Identify(ctx, sessionID)
	if err != nil {
		return "", delegation.Identity{}, err
	}
	token, err := s.createOrchestrator(ctx, actor, cwd)
	if err != nil {
		return "", delegation.Identity{}, err
	}
	return token, actor, nil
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
	actor delegation.Identity,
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
