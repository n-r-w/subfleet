// Package mcp orchestrates application-layer MCP discovery, delegation, and workflow scenarios.
package mcp

import (
	"context"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=mcp -build_constraint=!integration

// Catalog exposes caller-scoped configuration snapshots, tool access, and available subagents.
type Catalog interface {
	WorkflowCatalog() config.WorkflowCatalog
	ToolAccess(actor session.Identity) ToolAccess
	InitCatalog(ctx context.Context, actor session.Identity) (CatalogSnapshot, error)
	ListSubagents(ctx context.Context, actor session.Identity) ([]Subagent, error)
}

// Orchestrators identifies callers, issues orchestrator credentials, and verifies credentials.
type Orchestrators interface {
	Identify(ctx context.Context, sessionID mo.Option[string]) (session.Identity, error)
	IdentifyForDiscovery(ctx context.Context, sessionID mo.Option[string]) (session.Identity, error)
	Initialize(ctx context.Context, sessionID, cwd mo.Option[string]) (string, session.Identity, error)
	VerifyOrchestrator(ctx context.Context, creds session.Credentials) (session.Identity, error)
}

// Sessions controls owner-scoped subagents and records their committed workflow changes.
type Sessions interface {
	Start(ctx context.Context, owner string, actor session.Identity, req StartRequest) (string, error)
	Send(ctx context.Context, owner, localID, message string) error
	Stop(ctx context.Context, owner, localID string) (session.Outcome, error)
	RecordWorkflowEvent(ctx context.Context, sessionID string, event workflow.Event)
}

// Status reads owner-scoped session state and observes settled turns.
type Status interface {
	Status(ctx context.Context, owner, localID string) ([]session.View, error)
	Wait(
		ctx context.Context,
		owner string,
		req WaitRequest,
		onProgress func(context.Context, WaitProgress),
	) (WaitResult, error)
}

// Workflows authorizes and updates workflow runs and reports identity failures.
type Workflows interface {
	Activate(ctx context.Context, actor session.Identity, req Activation) (WorkflowChange, error)
	Find(ctx context.Context, actor session.Identity, cwd string) ([]Candidate, error)
	Inspect(ctx context.Context, actor session.Identity, runID string) (workflow.Run, error)
	Transition(ctx context.Context, actor session.Identity, req Move) (WorkflowTransition, error)
	Exit(ctx context.Context, actor session.Identity, run Selection, reason string) (WorkflowChange, error)
	ReportIdentityFailure(ctx context.Context, cause error) error
}

// ToolAccess reports which MCP tool families a caller may discover.
type ToolAccess struct {
	Subagents bool
	Workflows bool
	Init      bool
}

// Subagent describes an available role permitted by the acting agent.
type Subagent struct {
	Name        string
	Description string
}

// CatalogSnapshot holds tool access, workflow definitions, and available subagents from one config snapshot.
type CatalogSnapshot struct {
	Access    ToolAccess
	Workflows config.WorkflowCatalog
	Subagents []Subagent
}

// WorkflowChange pairs the resulting run with the committed event.
// Replacement returns the successor but journals the previous run's replacement.
type WorkflowChange struct {
	Run   workflow.Run
	Event workflow.Event
}

// WorkflowTransition also reports whether the destination was visited for the first time.
type WorkflowTransition struct {
	Change     WorkflowChange
	FirstVisit bool
}

// Activation selects either a fresh task or one specific run to replace against one catalog snapshot.
type Activation struct {
	Catalog     config.WorkflowCatalog
	WorkflowID  string
	CWD         mo.Option[string]
	Description mo.Option[string]
	Replace     mo.Option[Selection]
}

// Selection names the observed revision for a requested change.
type Selection struct {
	ID       string
	Revision int64
}

// Move requests a directed change on a selected run.
type Move struct {
	Run       Selection
	To, Basis string
	Ground    mo.Option[string]
}

// Candidate identifies one unfinished task without disclosing its definition.
type Candidate struct {
	ID, WorkflowID, StageID, CWD, Description string
	UpdatedAt                                 time.Time
}

// StartRequest selects the first task under a verified identity.
type StartRequest struct {
	Agent       string
	CWD         string
	Description string
	Prompt      string
}

// WaitRequest selects an owned batch and its observation deadline.
type WaitRequest struct {
	LocalIDs []string
	Any      bool
	Timeout  time.Duration
}

// WaitProgress describes committed changes observed in an owned batch.
type WaitProgress struct {
	Settled int
	Total   int
}

// WaitResult returns committed results and any live write-fault outcomes.
type WaitResult struct {
	TimedOut bool
	Results  []session.View
}
