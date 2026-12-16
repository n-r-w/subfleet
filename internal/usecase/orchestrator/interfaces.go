package orchestrator

import (
	"context"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/config"
	state "github.com/n-r-w/subfleet/internal/domain/session"
)

//go:generate go tool mockgen -destination=interfaces_mock_test.go -package=orchestrator -build_constraint=!integration . Repository,ProjectDirResolver,WriteFaultReader,Catalog

// ToolAccess reports which discovery tool families the caller may use.
type ToolAccess struct {
	Subagents bool
	Workflows bool
}

// Subagent describes an available role permitted for the caller.
type Subagent struct {
	Name        string
	Description string
}

// Catalog exposes caller-scoped discovery permissions, subagents, and workflow definitions.
type Catalog interface {
	WorkflowCatalog() config.WorkflowCatalog
	DiscoveryToolAccess(actor state.Identity) ToolAccess
	DiscoverSubagents(ctx context.Context, actor state.Identity) ([]Subagent, error)
}

// Repository persists orchestrator verifiers and reads durable delegated session identities.
type Repository interface {
	ReadIdentity(ctx context.Context, id string) (state.Identity, bool, error)
	CreateOrchestrator(ctx context.Context, data NewOrchestrator) error
	OrchestratorID(ctx context.Context, tokenHash string, parentSessionID mo.Option[string]) (string, error)
}

// ProjectDirResolver validates working directories and identifies shared Git repositories.
type ProjectDirResolver interface {
	ResolveWorkingDirectory(path string) (string, error)
	ResolveGitCommonDir(ctx context.Context, cwd string) (mo.Option[string], error)
}

// WriteFaultReader exposes live write-fault snapshots for unaccepted sessions.
type WriteFaultReader interface {
	WriteFault(sessionID string) (state.View, bool)
}

// NewOrchestrator holds the durable credential verifier and optional workspace origin of an owner.
type NewOrchestrator struct {
	ParentSessionID mo.Option[string]
	TokenHash       string
	InitializedAt   time.Time
	CWD             mo.Option[string]
	PhysicalCWD     mo.Option[string]
	GitCommonDir    mo.Option[string]
}
