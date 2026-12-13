package operator

import (
	"context"
	"time"

	"github.com/samber/mo"

	state "github.com/n-r-w/subfleet/internal/domain/session"
)

//go:generate go tool mockgen -destination=interfaces_mock_test.go -package=operator -build_constraint=!integration github.com/n-r-w/subfleet/internal/usecase/operator SessionSource,SessionQueryRepository,ProjectDirResolver

// RunQueryRepository selects committed progress without reading private run content.
type RunQueryRepository interface {
	ListOperatorRuns(ctx context.Context, scope Scope, closedSince time.Time) ([]RunRecord, error)
}

// RunRecord pairs saved progress with the original workspace and ownership.
type RunRecord struct {
	Origin                                    state.Origin
	RunID, WorkflowID, StageID, Status, Agent string
	SessionID, SuccessorID                    mo.Option[string]
	Revision                                  int64
	CreatedAt, UpdatedAt                      time.Time
}

// WorkflowDiagnostics supplies recent runtime failures independently of durable queries.
type WorkflowDiagnostics interface {
	RecentFailures() []WorkflowFailure
}

// WorkflowFailure is an operational error with the context known at failure time.
type WorkflowFailure struct {
	Origin             state.Origin
	SessionID, RunID   mo.Option[string]
	OccurredAt         time.Time
	Operation, Message string
}

// SessionSource exposes live state independently of the lifetime of a particular actor.
type SessionSource interface {
	InspectLiveSessions() (map[string]state.View, map[string]state.AttachHint)
	SubscribeHistory(id string) (<-chan struct{}, func())
}

// SessionQueryRepository serves filtered committed data without retaining readers between calls.
type SessionQueryRepository interface {
	ListOperatorSessions(context.Context, ListQuery) ([]SessionRecord, error)
	FindHistoryBoundary(context.Context, string, Scope) (mo.Option[int64], error)
	ReadEventPage(context.Context, EventQuery) ([]state.HistoryEvent, error)
}

// ProjectDirResolver resolves operator input to a physical directory.
type ProjectDirResolver interface {
	ResolveWorkingDirectory(path string) (string, error)
}

// Scope limits durable data by a physical root, a Git common directory, and the initiating agent.
type Scope struct {
	Root         mo.Option[string]
	GitCommonDir mo.Option[string]
	Initiator    mo.Option[string]
}

// ListQuery selects all matching sessions or limits the inactive subset for project inspection.
type ListQuery struct {
	Scope         Scope
	InactiveSince time.Time
	InactiveLimit int
}

// LaunchReader derives original backend selections without I/O.
type LaunchReader func(SavedLaunch) (LaunchSelection, error)

// SavedLaunch contains the opaque driver snapshot and whether the role used a generated definition.
type SavedLaunch struct {
	Snapshot        []byte
	HasManagedAgent bool
}

// LaunchSelection holds the original named backend agent and explicit model, empty if not known.
type LaunchSelection struct {
	BackendAgent string
	Model        string
}

// SessionRecord contains the committed fields selected for the Operator list.
type SessionRecord struct {
	View                                                state.View
	Owner, Initiator, Backend, Driver, CWD, PhysicalCWD string
	BackendID, HandlerID, InstalledVersion              string
	PromptNumber                                        int64
	CreatedAt, UpdatedAt                                time.Time
	LastTurnAt                                          mo.Option[time.Time]
	Launch                                              SavedLaunch
}

// EventQuery selects a single bounded page after the last delivered event.
type EventQuery struct {
	ID    string
	After int64
	Upper int64
	Limit int
}
