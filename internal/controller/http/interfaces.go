package http

import (
	"context"
	"errors"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/catalog"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// ReloadUsecase applies configuration independently of the connection after admission.
type ReloadUsecase interface {
	Reload(context.Context) (warning, err error)
}

// CatalogUsecase provides operator views of configured backends and roles.
type CatalogUsecase interface {
	CheckBackends(ctx context.Context) map[string]catalog.Availability
	ListAgents(ctx context.Context) []Agent
}

// Agent describes a configured role and the outcome of checking its backend.
type Agent struct {
	// Name is the configured role identifier.
	Name string
	// Description summarizes the role's purpose.
	Description string
	// Backend is the configured backend profile name.
	Backend string
	// Driver identifies the underlying CLI driver implementation.
	Driver driver.Kind
	// Model names the optional model override configured for this role.
	Model string
	// Tags lists operator classification labels attached to the role.
	Tags []string
	// Availability records the latest prerequisite check outcome and warnings.
	Availability catalog.Availability
}

//go:generate go tool mockgen -destination=inspection_mock_test.go -package=http github.com/n-r-w/subfleet/internal/controller/http OperatorUsecase,HistoryStream

// HookUsecase initializes startup credentials and restores post-compaction state for client hooks.
type HookUsecase interface {
	SessionStart(ctx context.Context, sessionID, cwd mo.Option[string]) (HookSessionStartResult, error)
	Restore(ctx context.Context, sessionID mo.Option[string], token string) (HookRestoreResult, error)
}

// HookSessionStartResult holds startup credentials and permitted catalogs for a client hook.
type HookSessionStartResult struct {
	// OrchestratorInstructions carries optional global orchestrator instructions.
	OrchestratorInstructions string
	// OrchestratorToken is the issued bearer token for the caller's session.
	OrchestratorToken string
	// Subagents lists subagent roles the caller is permitted to launch.
	Subagents []HookSubagent
	// Workflows lists workflow definitions the caller is permitted to run.
	Workflows []HookWorkflow
}

// HookSubagent describes one launchable subagent role for a client hook.
type HookSubagent struct {
	// Name is the subagent role identifier.
	Name string
	// Description summarizes what the subagent does.
	Description string
}

// HookWorkflow describes one permitted workflow definition for a client hook.
type HookWorkflow struct {
	// ID is the workflow definition identifier.
	ID string
	// Description summarizes the workflow's purpose.
	Description string
}

// HookRestoreResult holds live workflow, child session state, and permitted catalogs restored after compaction.
type HookRestoreResult struct {
	// OrchestratorInstructions carries optional global orchestrator instructions.
	OrchestratorInstructions string
	// OrchestratorToken is the active bearer token for the caller's session.
	OrchestratorToken string
	// Workflows lists workflow definitions the caller is permitted to run.
	Workflows []HookWorkflow
	// Subagents lists subagent roles the caller is permitted to launch.
	Subagents []HookSubagent
	// WorkflowRun holds the caller's active workflow run, if any.
	WorkflowRun mo.Option[workflow.Run]
	// Sessions lists live or suspended child sessions owned by the caller.
	Sessions []HookSubagentStatus
}

// HookSubagentStatus summarizes one live or suspended child session owned by an orchestrator.
type HookSubagentStatus struct {
	// SessionID identifies the child session.
	SessionID string
	// Agent names the child session's role.
	Agent string
	// Status is the child session's current lifecycle state.
	Status string
	// Description is the task summary assigned to the child session.
	Description string
}

// OperatorUsecase supplies session state, committed history and workflow inspection.
type OperatorUsecase interface {
	ListWorkflowRuns(context.Context, SessionSelection) ([]RunSummary, error)
	WorkflowErrors(context.Context, SessionSelection) ([]WorkflowError, error)
	ListSessions(context.Context, SessionSelection) (SessionListing, error)
	OpenHistory(context.Context, HistoryRequest) (HistoryStream, error)
}

// RunSummary identifies a run and its last committed stage for the local operator.
type RunSummary struct {
	// RunID, WorkflowID, StageID, and Status identify the run and its current committed state.
	RunID, WorkflowID, StageID, Status string
	// StageSummary and Description carry optional human-readable stage and task summaries.
	StageSummary, Description mo.Option[string]
	// Initiator, CWD, and PhysicalCWD identify the originating agent and workspace paths.
	Initiator, CWD, PhysicalCWD string
	// OrchestratorID, Agent, SessionID, and SuccessorID record optional ownership and handoff links.
	OrchestratorID, Agent, SessionID, SuccessorID mo.Option[string]
	// GitCommonDir holds the resolved Git common directory when inside a repository.
	GitCommonDir mo.Option[string]
	// Revision is the monotonic optimistic-concurrency counter for the run.
	Revision int64
	// CreatedAt and UpdatedAt record run creation and last mutation timestamps.
	CreatedAt, UpdatedAt time.Time
	// Events holds the committed workflow mutation history for this run.
	Events []workflow.Event
}

// WorkflowError includes only known ownership and the complete operational failure.
type WorkflowError struct {
	// OccurredAt records when the operational failure happened.
	OccurredAt time.Time
	// Operation and Message identify the failing action and its full diagnostic text.
	Operation, Message string
	// Initiator, PhysicalCWD, SessionID, and RunID hold known ownership context when available.
	Initiator, PhysicalCWD, SessionID, RunID mo.Option[string]
}

// SessionSelection is the optional project and initiator scope of an inspection.
type SessionSelection struct {
	// Initiator filters results to a specific initiating agent name.
	Initiator mo.Option[string]
	// Project filters results to a workspace path.
	Project mo.Option[string]
	// GitCommonDir filters results to sessions sharing a Git common directory.
	GitCommonDir mo.Option[string]
}

// SessionListing contains the sessions matching the supplied filters.
type SessionListing struct {
	// Initiator echoes the resolved initiator filter when applied.
	Initiator mo.Option[string]
	// Sessions lists the matching session summaries.
	Sessions []SessionSummary
}

// SessionSummary contains the fields needed to present an inspected session in the Operator list.
type SessionSummary struct {
	// View holds the core persisted delegation view for the session.
	View delegation.View
	// Owner, Initiator, Backend, Driver, CWD, and PhysicalCWD identify ownership, backend, and workspace.
	Owner, Initiator, Backend, Driver, CWD, PhysicalCWD string
	// BackendID, HandlerID, and InstalledVersion identify the backend session and handler metadata.
	BackendID, HandlerID, InstalledVersion string
	// PromptNumber is the latest turn sequence number for the session.
	PromptNumber int64
	// CreatedAt and UpdatedAt record session creation and last update timestamps.
	CreatedAt, UpdatedAt time.Time
	// LastTurnAt records when the most recent turn occurred, if any.
	LastTurnAt mo.Option[time.Time]
	// BackendAgent, Model, and Thinking record optional backend runtime parameters.
	BackendAgent, Model, Thinking mo.Option[string]
	// WriteFault holds any live persistence write fault independent of View.Failure.
	WriteFault mo.Option[execution.FailureError]
	// AttachHint carries terminal attach coordinates when supported by the backend.
	AttachHint execution.AttachHint
}

// HistoryRequest identifies a session by its global ID and opens an exclusive replay cursor.
type HistoryRequest struct {
	// Selection scopes authorization and lookup by optional project and initiator filters.
	Selection SessionSelection
	// ID is the global session identifier to inspect.
	ID string
	// After is the exclusive event sequence cursor to resume after.
	After int64
	// Live requests SSE tailing past the current snapshot when true.
	Live bool
}

// HistoryStream reads committed events until snapshot EOF or cancellation.
type HistoryStream interface {
	Next(context.Context) (execution.HistoryEvent, error)
	Close()
}

// Inspection errors classify rejected operator requests without discarding the diagnosis.
var (
	ErrInvalidProject = errors.New("invalid project")
	ErrUnknownSession = errors.New("session not found")
	ErrHookForbidden  = errors.New("hook caller not permitted")
)
