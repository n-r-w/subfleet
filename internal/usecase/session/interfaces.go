package session

import (
	"context"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/driver"
	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

//go:generate go tool mockgen -destination=repository_mock_test.go -package=session -build_constraint=!integration github.com/n-r-w/subfleet/internal/usecase/session SessionRepository

//go:generate go tool mockgen -destination=selection_mock_test.go -package=session -build_constraint=!integration github.com/n-r-w/subfleet/internal/usecase/session CatalogPolicy,ProjectDirResolver,Driver

//go:generate go tool mockgen -destination=handle_mock_test.go -package=session -build_constraint=!integration github.com/n-r-w/subfleet/internal/usecase/session AgentHandle,AttachableHandle

//go:generate go tool mockgen -destination=publisher_mock_test.go -package=session -build_constraint=!integration . LivePublisher

// LivePublisher receives observations after execution decisions and journal writes.
type LivePublisher interface {
	ExecutionCommitted(id string)
	WorkflowCommitted(id string)
	PublishFault(view state.View)
	SetAttachHint(id string, hint state.AttachHint)
}

// ProjectDirResolver validates working directories and identifies shared Git repositories.
type ProjectDirResolver interface {
	ResolveWorkingDirectory(path string) (string, error)
	ResolveGitCommonDir(ctx context.Context, cwd string) (mo.Option[string], error)
}

// SessionRepository owns durable session reservations and ordered turn state.
//
//nolint:revive // SessionRepository is the architecture's named storage port.
type SessionRepository interface {
	CreateSession(ctx context.Context, data NewSession) (state.View, error)
	CommitTurn(ctx context.Context, update TurnUpdate, following ...TurnUpdate) (lastSeq int64, err error)
	AppendWorkflowEvent(ctx context.Context, sessionID string, event workflow.Event, recordActivity bool) error
	ReadSessions(ctx context.Context, owner, localID string) ([]state.View, error)
	ReadLaunch(ctx context.Context, id string) (SavedLaunch, string, error)
	ReadRecovery(ctx context.Context) ([]RecoveryRecord, error)
	ReadSavedAgentReferences(ctx context.Context, kind driver.Kind) ([]driver.AgentReference, error)
}

// WorkflowSupport supplies task guidance and records failures of bound starts.
type WorkflowSupport interface {
	ReportWorkflowFailure(
		ctx context.Context,
		operation string,
		origin state.Origin,
		sessionID mo.Option[string],
		runID string,
		cause error,
	)
	Guidance(context.Context, string, state.Origin, mo.Option[workflow.Run]) (string, error)
}

// CatalogPolicy selects launches against the active configuration.
type CatalogPolicy interface {
	SelectLaunch(actor state.Identity, agent string) (LaunchSettings, mo.Option[workflow.Definition], error)
}

// RecoveryRecord combines the last committed turn with the facts needed for startup disposition.
type RecoveryRecord struct {
	PendingRunID mo.Option[string]
	View         state.View
	Saved        SavedLaunch
	Runtime      string
	Pending      state.EventKind
	Interrupted  bool
	StartedAt    time.Time
	IdleSince    time.Time
	LaunchError  error
}
