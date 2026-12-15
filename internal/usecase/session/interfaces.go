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
	CommitTurn(ctx context.Context, update TurnUpdate, following ...TurnUpdate) error
	AppendWorkflowEvent(ctx context.Context, sessionID string, event workflow.Event) error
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

// LaunchRejectionReason describes why the catalog cannot select a launch.
type LaunchRejectionReason uint8

// Launch policy reasons the session use case can distinguish from internal errors.
const (
	LaunchRoleUnavailable LaunchRejectionReason = iota + 1
	LaunchDepthExceeded
)

// WithCause associates a launch decision with its original diagnostic.
func (reason LaunchRejectionReason) WithCause(cause error) error {
	return launchRejectionError{
		reason: reason,
		cause:  cause,
	}
}

// launchRejectionError carries an operator diagnostic and a separate launch decision.
type launchRejectionError struct {
	reason LaunchRejectionReason
	cause  error
}

// Error returns the original catalog error.
func (e launchRejectionError) Error() string { return e.cause.Error() }

// Unwrap preserves the catalog error chain.
func (e launchRejectionError) Unwrap() error { return e.cause }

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
