package session

import (
	"context"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/config"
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

// SessionRepository owns durable orchestrator identity and ordered turn state.
//
//nolint:revive // SessionRepository is the architecture's named storage port.
type SessionRepository interface {
	CreateOrchestrator(ctx context.Context, data NewOrchestrator) error
	OrchestratorID(ctx context.Context, tokenHash string, actor state.Identity) (string, error)
	HasAcceptedSession(ctx context.Context, agent string) (bool, error)
	ReadIdentity(ctx context.Context, proof string) (state.Identity, bool, error)
	CreateSession(ctx context.Context, data NewSession) (state.View, error)
	CommitTurn(ctx context.Context, update TurnUpdate, following ...TurnUpdate) error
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

// CatalogPolicy checks registrations and selects launches against the active configuration.
type CatalogPolicy interface {
	Admits(reg state.Registration) bool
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

// Driver prepares and launches an initial or saved conversation.
type Driver interface {
	PrepareLaunch(ctx context.Context, settings LaunchSettings, physicalCWD string) (PreparedLaunch, error)
	PrepareResume(ctx context.Context, saved PreparedLaunch, physicalCWD string) (PreparedLaunch, error)
	ValidateSaved(saved PreparedLaunch) error
	Launch(
		ctx context.Context,
		prepared PreparedLaunch,
		req LaunchRequest,
		events chan<- DriverEvent,
	) (AgentHandle, error)
}

// RetainedDriver recovers only a persisted resource, without launching or sending input.
type RetainedDriver interface {
	Recover(ctx context.Context, request RecoveryRequest, events chan<- DriverEvent) (RecoveredHandle, error)
	ReleaseResource(ctx context.Context, resource RetainedResource) error
}

// RecoveryOperation is the observation the session manager authorizes for a retained resource.
type RecoveryOperation uint8

// Recovery operations distinguish ownership checks from observation of a conversation.
const (
	InspectRetained  RecoveryOperation = iota // InspectRetained checks resource ownership for cleanup only.
	ReattachSettled                           // ReattachSettled attaches without observing a finished turn.
	ObserveAccepted                           // ObserveAccepted resumes observation of an accepted turn.
	DrainInterrupted                          // DrainInterrupted reads terminal evidence without repeating input.
)

// RetainedResource carries the saved driver data needed to identify the original resource.
type RetainedResource struct {
	Launch  PreparedLaunch
	Runtime string
}

// RecoveryRequest carries the authorized operation and the native evidence needed to perform it.
type RecoveryRequest struct {
	Resource   RetainedResource
	Operation  RecoveryOperation
	Epoch      uint64
	BackendID  string
	Checkpoint string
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

// RecoveredHandle identifies a verified resource even when startup can only release it.
type RecoveredHandle struct {
	Handle           AgentHandle
	Activate         func(context.Context) // Activate starts local observations only after successful startup.
	Observations     []DriverEvent         // Observations are the read-only drain of an interrupted turn.
	LossProgress     []state.Progress      // LossProgress precedes the disposition without advancing the cursor.
	InspectionFailed bool                  // InspectionFailed distinguishes an I/O failure from missing identity.
	Gone             bool
	PaneScreen       string
	Exited           bool
}

// AgentHandle submits input, drains explicit interruption and releases its owned process.
type AgentHandle interface {
	ConfirmResume(ctx context.Context, req LaunchRequest) error
	Submit(ctx context.Context, input Input, followUp bool) error
	Interrupt(ctx context.Context) ([]DriverEvent, error)
	Close() error
}

// AttachableHandle exposes a verified live terminal target while the handle owns it.
type AttachableHandle interface {
	AttachHint() state.AttachHint
}

// LaunchSettings contains the authorized role and installation settings.
type LaunchSettings struct {
	Initiator      string
	Agent          string
	Depth          uint64
	IdleTTLSeconds int
	Role           config.Agent
	Backend        config.Backend
	ServerSettings []byte
	ManagedAgent   string
}

// PreparedLaunch identifies the selected executable and its immutable driver configuration.
type PreparedLaunch struct {
	Driver           driver.Kind
	HandlerID        string
	InstalledVersion string
	Snapshot         []byte
	ManagedAgent     string
}

// LaunchRequest carries the bound physical workspace, durable session identity and event generation.
type LaunchRequest struct {
	ID          string
	PhysicalCWD string
	Agent       string
	Depth       uint64
	Epoch       uint64
	BackendID   string
	Observation string
}

// SavedLaunch restores immutable launch data and the latest committed turn number.
type SavedLaunch struct {
	GitCommonDir   mo.Option[string]
	SessionToken   string
	Request        LaunchRequest
	Prepared       PreparedLaunch
	Backend        string
	Initiator      string
	Model          string
	Thinking       string
	IdleTTLSeconds int
	PromptNumber   int64
	CleanupBlocked bool
}

// NewSession is the immutable information reserved before launching a backend.
type NewSession struct {
	Assignment   mo.Option[workflow.Run]
	SessionToken string
	Owner        string
	CWD          string
	PhysicalCWD  string
	GitCommonDir mo.Option[string]
	Description  string
	Settings     LaunchSettings
	Prepared     PreparedLaunch
	CreatedAt    time.Time
}

// TurnUpdate commits one ordered event, the resulting view, and any terminal result together.
type TurnUpdate struct {
	FailedAssignment  mo.Option[string]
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
	Actor         state.Identity
	TokenHash     string
	InitializedAt time.Time
}
