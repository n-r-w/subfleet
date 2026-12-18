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
	Name         string
	Description  string
	Backend      string
	Driver       driver.Kind
	Model        string
	Tags         []string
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
	OrchestratorInstructions string
	OrchestratorToken        string
	Subagents                []HookSubagent
	Workflows                []HookWorkflow
}

// HookSubagent describes one launchable subagent role for a client hook.
type HookSubagent struct {
	Name        string
	Description string
}

// HookWorkflow describes one permitted workflow definition for a client hook.
type HookWorkflow struct {
	ID          string
	Description string
}

// HookRestoreResult holds live workflow, child session state, and permitted catalogs restored after compaction.
type HookRestoreResult struct {
	OrchestratorInstructions string
	OrchestratorToken        string
	Workflows                []HookWorkflow
	Subagents                []HookSubagent
	WorkflowRun              mo.Option[workflow.Run]
	Sessions                 []HookSubagentStatus
}

// HookSubagentStatus summarizes one live or suspended child session owned by an orchestrator.
type HookSubagentStatus struct {
	SessionID   string
	Agent       string
	Status      string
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
	RunID, WorkflowID, StageID, Status            string
	StageSummary, Description                     mo.Option[string]
	Initiator, CWD, PhysicalCWD                   string
	OrchestratorID, Agent, SessionID, SuccessorID mo.Option[string]
	GitCommonDir                                  mo.Option[string]
	Revision                                      int64
	CreatedAt, UpdatedAt                          time.Time
	Events                                        []workflow.Event
}

// WorkflowError includes only known ownership and the complete operational failure.
type WorkflowError struct {
	OccurredAt                               time.Time
	Operation, Message                       string
	Initiator, PhysicalCWD, SessionID, RunID mo.Option[string]
}

// SessionSelection is the optional project and initiator scope of an inspection.
type SessionSelection struct {
	Initiator    mo.Option[string]
	Project      mo.Option[string]
	GitCommonDir mo.Option[string]
}

// SessionListing contains the sessions matching the supplied filters.
type SessionListing struct {
	Initiator mo.Option[string]
	Sessions  []SessionSummary
}

// SessionSummary contains the fields needed to present an inspected session in the Operator list.
type SessionSummary struct {
	View                                                delegation.View
	Owner, Initiator, Backend, Driver, CWD, PhysicalCWD string
	BackendID, HandlerID, InstalledVersion              string
	PromptNumber                                        int64
	CreatedAt, UpdatedAt                                time.Time
	LastTurnAt                                          mo.Option[time.Time]
	BackendAgent, Model, Thinking                       mo.Option[string]
	WriteFault                                          mo.Option[execution.FailureError]
	AttachHint                                          execution.AttachHint
}

// HistoryRequest identifies a session by its global ID and opens an exclusive replay cursor.
type HistoryRequest struct {
	Selection SessionSelection
	ID        string
	After     int64
	Live      bool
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
