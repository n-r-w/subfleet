package operator

import (
	"context"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

//go:generate go tool mockgen -destination=interfaces_mock_test.go -package=operator -build_constraint=!integration github.com/n-r-w/subfleet/internal/usecase/operator SessionSource,SessionQueryRepository,ProjectDirResolver,WorkflowDiagnostics

// RunQueryRepository selects committed progress without reading private run content.
type RunQueryRepository interface {
	ListOperatorRuns(ctx context.Context, scope Scope, closedSince time.Time) ([]RunRecord, error)
}

// RunRecord pairs saved progress with the original workspace and ownership.
type RunRecord struct {
	Origin                             delegation.Origin
	RunID, WorkflowID, StageID, Status string
	StageSummary, Description          mo.Option[string]
	OrchestratorID, Agent, SessionID   mo.Option[string]
	SuccessorID                        mo.Option[string]
	Revision                           int64
	CreatedAt, UpdatedAt               time.Time
	Events                             []workflow.Event
}

// WorkflowDiagnostics supplies recent runtime failures independently of durable queries.
type WorkflowDiagnostics interface {
	RecentFailures() []WorkflowFailure
}

// WorkflowFailure is an operational error with the context known at failure time.
type WorkflowFailure struct {
	Origin           delegation.Origin
	SessionID, RunID mo.Option[string]
	OccurredAt       time.Time
	Operation        string
	Cause            error
}

// SessionSource exposes live state independently of the lifetime of a particular actor.
type SessionSource interface {
	InspectLiveSessions() (map[string]delegation.View, map[string]execution.AttachHint)
	SubscribeHistory(id string) (<-chan struct{}, func())
}

// SessionQueryRepository serves filtered committed data without retaining readers between calls.
type SessionQueryRepository interface {
	ListOperatorSessions(context.Context, ListQuery) ([]SessionRecord, error)
	FindHistoryBoundary(context.Context, string, Scope) (mo.Option[int64], error)
	ReadEventPage(context.Context, EventQuery) ([]execution.HistoryEvent, error)
}

// ProjectDirResolver resolves operator input to a physical directory.
type ProjectDirResolver interface {
	ResolveWorkingDirectory(path string) (string, error)
}

// ListQuery selects all matching sessions or limits the inactive subset for project inspection.
type ListQuery struct {
	Scope         Scope
	Faults        map[string]delegation.View
	InactiveSince time.Time
	InactiveLimit int
}

// LaunchReader derives original backend selections without I/O.
type LaunchReader func(driver.SavedLaunch) (driver.LaunchSelection, error)

// SessionRecord contains the committed fields selected for the Operator list.
type SessionRecord struct {
	View                                                delegation.View
	Owner, Initiator, Backend, Driver, CWD, PhysicalCWD string
	BackendID, HandlerID, InstalledVersion              string
	PromptNumber                                        int64
	CreatedAt, UpdatedAt                                time.Time
	LastTurnAt                                          mo.Option[time.Time]
	Launch                                              driver.SavedLaunch
}

// EventQuery selects a single bounded page after the last delivered event.
type EventQuery struct {
	ID    string
	After int64
	Upper int64
	Limit int
}
