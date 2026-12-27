package orchestrator

import (
	"context"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

//go:generate go tool mockgen -destination=interfaces_mock_test.go -package=orchestrator -build_constraint=!integration . Repository,ProjectDirResolver,Observations

// Repository persists orchestrator verifiers and reads durable delegated session identities.
type Repository interface {
	ReadManagedRoot(ctx context.Context, ownerID string) (projectKey string, excluded bool, err error)
	LookupBinding(ctx context.Context, verifier string) (BoundOwner, error)
	ReadIdentity(
		ctx context.Context,
		id string,
	) (identity delegation.Identity, accepted bool, version execution.Version, err error)
	CreateOrchestrator(ctx context.Context, data NewOrchestrator) error
	VerifyRegistration(ctx context.Context, tokenHash string, parentSessionID mo.Option[string]) (Registration, error)
}

// BoundOwner includes the ownership facts needed for continuation discovery.
type BoundOwner struct {
	// Binding is the authenticated managed root binding.
	Binding delegation.ManagedBinding
	// HasSessions and HasRuns report whether the owner has existing sessions or workflow runs.
	HasSessions, HasRuns bool
}

// ProjectDirResolver validates working directories and identifies shared Git repositories.
type ProjectDirResolver interface {
	ResolveWorkingDirectory(path string) (string, error)
	ResolveGitCommonDir(ctx context.Context, cwd string) (mo.Option[string], error)
}

// Registration reports a verified external owner and any committed archive transition.
type Registration struct {
	// Owner is empty if the credential does not match.
	Owner string
	// RestoredRoot identifies the root only when verification restored it.
	RestoredRoot mo.Option[string]
}

// Observations exposes live fault snapshots and broadcasts committed external activity.
type Observations interface {
	WriteFault(sessionID string) (delegation.View, bool)
	NotifyTasksChanged(taskIDs []string)
}

// NewOrchestrator holds the durable credential verifier and optional workspace origin of an owner.
type NewOrchestrator struct {
	// ParentSessionID binds a delegated orchestrator to its parent session, if any.
	ParentSessionID mo.Option[string]
	// TokenHash stores the SHA-256 hex verifier for the issued bearer token.
	TokenHash string
	// InitializedAt records when the orchestrator credential was created.
	InitializedAt time.Time
	// CWD holds the raw working directory reported for a root orchestrator, if known.
	CWD mo.Option[string]
	// PhysicalCWD holds the resolved physical working directory for a root orchestrator, if known.
	PhysicalCWD mo.Option[string]
	// GitCommonDir holds the resolved Git common directory for a root orchestrator, if known.
	GitCommonDir mo.Option[string]
}
