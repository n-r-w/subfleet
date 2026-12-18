package orchestrator

import (
	"context"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

//go:generate go tool mockgen -destination=interfaces_mock_test.go -package=orchestrator -build_constraint=!integration . Repository,ProjectDirResolver,WriteFaultReader

// Repository persists orchestrator verifiers and reads durable delegated session identities.
type Repository interface {
	LookupBinding(ctx context.Context, verifier string) (BoundOwner, error)
	ReadIdentity(
		ctx context.Context,
		id string,
	) (identity delegation.Identity, accepted bool, version execution.Version, err error)
	CreateOrchestrator(ctx context.Context, data NewOrchestrator) error
	OrchestratorID(ctx context.Context, tokenHash string, parentSessionID mo.Option[string]) (string, error)
}

// BoundOwner includes the ownership facts needed for continuation discovery.
type BoundOwner struct {
	Binding              delegation.ManagedBinding
	HasSessions, HasRuns bool
}

// ProjectDirResolver validates working directories and identifies shared Git repositories.
type ProjectDirResolver interface {
	ResolveWorkingDirectory(path string) (string, error)
	ResolveGitCommonDir(ctx context.Context, cwd string) (mo.Option[string], error)
}

// WriteFaultReader exposes live write-fault snapshots for unaccepted sessions.
type WriteFaultReader interface {
	WriteFault(sessionID string) (delegation.View, bool)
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
