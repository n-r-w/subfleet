package session

import (
	"context"
	"time"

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
	CommitTurn(ctx context.Context, update TurnUpdate) error
	ReadSessions(ctx context.Context, owner, localID string) ([]state.View, error)
}

// CatalogPolicy selects one immutable authorized launch from active configuration.
type CatalogPolicy interface {
	SelectLaunch(caller, agent string, depth uint64) (LaunchSettings, error)
}

// Driver prepares and launches an initial conversation.
type Driver interface {
	PrepareLaunch(ctx context.Context, settings LaunchSettings, cwd string) (PreparedLaunch, error)
	Launch(
		ctx context.Context,
		prepared PreparedLaunch,
		req LaunchRequest,
		events chan<- DriverEvent,
	) (AgentHandle, error)
}

// AgentHandle submits the initial prompt and releases its owned process.
type AgentHandle interface {
	Submit(ctx context.Context, prompt string) error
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

// PreparedLaunch identifies the selected executable and its immutable driver configuration.
type PreparedLaunch struct {
	Driver           driver.Kind
	HandlerID        string
	InstalledVersion string
	Snapshot         []byte
}

// LaunchRequest identifies durable session identity and event generation.
type LaunchRequest struct {
	ID    string
	CWD   string
	Agent string
	Depth uint64
	Epoch uint64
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
	View       state.View
	Event      state.EventKind
	BackendID  string
	Prompt     string
	Progress   state.Progress
	ExitDetail string
	At         time.Time
	StartedAt  time.Time
}

// NewOrchestrator contains only the data that may be persisted for an initialization.
type NewOrchestrator struct {
	TokenHash     string
	InitializedAt time.Time
}
