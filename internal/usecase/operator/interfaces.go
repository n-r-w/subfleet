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
	// Origin records the initiator and workspace where the workflow run started.
	Origin delegation.Origin
	// RunID, WorkflowID, StageID, and Status identify the run and its current stage/state.
	RunID, WorkflowID, StageID, Status string
	// StageSummary and Description hold optional operator-facing text.
	StageSummary, Description mo.Option[string]
	// OrchestratorID, Agent, and SessionID identify the run's owner and delegated session, if any.
	OrchestratorID, Agent, SessionID mo.Option[string]
	// SuccessorID points to the replacement run if this run was superseded.
	SuccessorID mo.Option[string]
	// Revision is the run's optimistic concurrency version.
	Revision int64
	// CreatedAt and UpdatedAt record creation and last modification timestamps.
	CreatedAt, UpdatedAt time.Time
	// Events holds the committed workflow transition history for the run.
	Events []workflow.Event
}

// WorkflowDiagnostics supplies recent runtime failures independently of durable queries.
type WorkflowDiagnostics interface {
	RecentFailures() []WorkflowFailure
}

// WorkflowFailure is an operational error with the context known at failure time.
type WorkflowFailure struct {
	// Origin records the initiator and workspace known when the failure occurred.
	Origin delegation.Origin
	// SessionID and RunID identify the affected session and workflow run, if known.
	SessionID, RunID mo.Option[string]
	// OccurredAt records when the failure was captured.
	OccurredAt time.Time
	// Operation names the workflow action that failed.
	Operation string
	// Cause is the underlying operational error.
	Cause error
}

// SessionSource exposes live state independently of the lifetime of a particular actor.
type SessionSource interface {
	// InspectLiveFaults snapshots transient write faults by session ID.
	InspectLiveFaults() map[string]delegation.View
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
	// Scope restricts returned sessions by root directory, Git common dir, and initiator.
	Scope Scope
	// Faults holds active live write faults keyed by session ID so faulted sessions stay included.
	Faults map[string]delegation.View
	// InactiveSince sets the lower bound for including inactive sessions when filtering by project.
	InactiveSince time.Time
	// InactiveLimit caps the number of inactive sessions returned when positive.
	InactiveLimit int
}

// LaunchReader derives original backend selections without I/O.
type LaunchReader func(driver.SavedLaunch) (driver.LaunchSelection, error)

// SessionRecord contains the committed fields selected for the Operator list.
type SessionRecord struct {
	// View holds the committed delegation summary and execution state.
	View delegation.View
	// Owner, Initiator, Backend, Driver, CWD, and PhysicalCWD identify session ownership and location.
	Owner, Initiator, Backend, Driver, CWD, PhysicalCWD string
	// BackendID, HandlerID, and InstalledVersion identify the backend conversation and runtime.
	BackendID, HandlerID, InstalledVersion string
	// PromptNumber counts turns issued in the session.
	PromptNumber int64
	// CreatedAt and UpdatedAt record session creation and last update times.
	CreatedAt, UpdatedAt time.Time
	// LastTurnAt records the timestamp of the most recent turn, if any.
	LastTurnAt mo.Option[time.Time]
	// Launch holds the raw saved launch snapshot for optional selector inspection.
	Launch driver.SavedLaunch
}

// EventQuery selects a single bounded page after the last delivered event.
type EventQuery struct {
	// ID is the target session identifier.
	ID string
	// After is the exclusive lower sequence bound.
	After int64
	// Upper is the inclusive upper sequence bound.
	Upper int64
	// Limit caps the number of events returned in one page.
	Limit int
}
