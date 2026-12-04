package session

import (
	"context"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet-go/internal/domain/config"
	"github.com/n-r-w/subfleet-go/internal/domain/driver"
	state "github.com/n-r-w/subfleet-go/internal/domain/session"
)

//go:generate go tool mockgen -destination=repository_mock_test.go -package=session -build_constraint=!integration github.com/n-r-w/subfleet-go/internal/usecase/session SessionRepository

// ProjectDirResolver validates an authored working directory and returns its physical path.
type ProjectDirResolver interface {
	ResolveWorkingDirectory(path string) (string, error)
}

// SessionRepository owns durable orchestrator identity and ordered turn state.
//
//nolint:revive // SessionRepository is the architecture's named storage port.
type SessionRepository interface {
	CreateOrchestrator(ctx context.Context, data NewOrchestrator) error
	OrchestratorID(ctx context.Context, tokenHash string) (string, error)
	CreateSession(ctx context.Context, data NewSession) (state.View, error)
	CommitTurn(ctx context.Context, update TurnUpdate, following ...TurnUpdate) error
	ReadSessions(ctx context.Context, owner, localID string) ([]state.View, error)
	ReadLaunch(ctx context.Context, id string) (SavedLaunch, error)
}

// CatalogPolicy selects an authorized launch or returns a rejection from the active configuration.
type CatalogPolicy interface {
	SelectLaunch(caller, agent string, depth uint64) (LaunchSettings, error)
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
	return launchRejectionError{reason: reason, cause: cause}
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

// Driver prepares and launches an initial or saved conversation.
type Driver interface {
	PrepareLaunch(ctx context.Context, settings LaunchSettings, directory ProjectDirectory) (PreparedLaunch, error)
	PrepareResume(ctx context.Context, saved PreparedLaunch, cwd string) (PreparedLaunch, error)
	Launch(
		ctx context.Context,
		prepared PreparedLaunch,
		req LaunchRequest,
		events chan<- DriverEvent,
	) (AgentHandle, error)
}

// AgentHandle submits input, drains explicit interruption and releases its owned process.
type AgentHandle interface {
	ConfirmResume(ctx context.Context, req LaunchRequest) error
	Submit(ctx context.Context, prompt string, followUp bool) error
	Interrupt(ctx context.Context) ([]DriverEvent, error)
	Close() error
}

// LaunchSettings contains the authorized role and installation settings.
type LaunchSettings struct {
	Caller         string
	Agent          string
	Depth          uint64
	IdleTTLSeconds int
	Role           config.Agent
	Backend        config.Backend
}

// ProjectDirectory carries the authored path and the physical path verified at initial admission.
type ProjectDirectory struct {
	Authored string
	Physical string
}

// PreparedLaunch identifies the selected executable and its immutable driver configuration.
type PreparedLaunch struct {
	Driver           driver.Kind
	HandlerID        string
	InstalledVersion string
	Snapshot         []byte
	ManagedAgent     string
}

// LaunchRequest identifies durable session identity and event generation.
type LaunchRequest struct {
	ID          string
	CWD         string
	Agent       string
	Depth       uint64
	Epoch       uint64
	BackendID   string
	Observation string
}

// SavedLaunch restores immutable launch data and the latest committed turn number.
type SavedLaunch struct {
	Request        LaunchRequest
	Prepared       PreparedLaunch
	IdleTTLSeconds int
	PromptNumber   int64
}

// NewSession is the immutable information reserved before launching a backend.
type NewSession struct {
	Owner       string
	CWD         string
	PhysicalCWD string
	Description string
	Settings    LaunchSettings
	Prepared    PreparedLaunch
	CreatedAt   time.Time
}

// TurnUpdate commits one ordered event, the resulting view, and any terminal result together.
type TurnUpdate struct {
	View              state.View
	Event             state.EventKind
	BackendID         string
	Prompt            string
	Progress          state.Progress
	Detail            string
	SubmissionFailure mo.Option[state.FailureError]
	Binding           PreparedLaunch
	DriverState       DriverState
	PaneScreen        string
	PromptNumber      int64
	EventPromptNumber int64
	At                time.Time
	StartedAt         time.Time
}

// NewOrchestrator contains only the data that may be persisted for an initialization.
type NewOrchestrator struct {
	TokenHash     string
	InitializedAt time.Time
}
