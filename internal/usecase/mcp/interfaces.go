// Package mcp orchestrates application-layer MCP discovery, delegation, and workflow scenarios.
package mcp

import (
	"context"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=mcp -build_constraint=!integration

// CallOwner identifies a verified registration and, only for a managed root,
// the binding whose epoch must still be current when the effect commits.
type CallOwner struct {
	Owner string
	Epoch mo.Option[int64]
}

// Invocation contains the request coordinates, not credentials or transcript bodies.
type Invocation struct {
	Tool     string
	LocalIDs []string
	Any      bool
	Timeout  time.Duration
}

// CallJournal reserves verified calls before tool work. The actual
// effect is linked by its originating transaction, not by the reply.
type CallJournal interface {
	BeginCall(context.Context, CallOwner, string, Invocation) (delegation.Origin, error)
	FinishCall(context.Context, string, WaitResult, error) error
}

// CallSignals publishes committed verified call observations.
type CallSignals interface{ CallCommitted(string) }

// Catalog exposes caller-scoped configuration snapshots, tool access, and available subagents.
type Catalog interface {
	WorkflowCatalog() config.WorkflowCatalog
	ToolAccess(actor delegation.Identity) ToolAccess
	InitCatalog(ctx context.Context, actor delegation.Identity) (CatalogSnapshot, error)
	ListSubagents(ctx context.Context, actor delegation.Identity) ([]Subagent, error)
}

// Orchestrators identifies callers, issues orchestrator credentials, and verifies credentials.
type Orchestrators interface {
	VerifyBinding(ctx context.Context, proof string) (VerifiedBinding, error)
	Identify(ctx context.Context, sessionID mo.Option[string]) (delegation.Identity, error)
	IdentifyForDiscovery(ctx context.Context, sessionID mo.Option[string]) (delegation.Identity, error)
	Initialize(ctx context.Context, sessionID, cwd mo.Option[string]) (string, delegation.Identity, error)
	VerifyOrchestrator(ctx context.Context, creds delegation.Credentials) (delegation.Identity, error)
}

// VerifiedBinding carries the authenticated handle and its discovery signal.
type VerifiedBinding struct {
	Binding              delegation.ManagedBinding
	HasSessions, HasRuns bool
	ToolsListed          func([]string)
}

// SessionCall identifies the owner and the verified invocation, if journaled.
type SessionCall struct {
	Owner string
	ID    mo.Option[string]
}

// Sessions orders managed output, controls owner-scoped subagents and reports current residency.
type Sessions interface {
	FlushManagedOutput(ctx context.Context, binding delegation.ManagedBinding) error
	Start(ctx context.Context, call SessionCall, actor delegation.Identity, req StartRequest) (string, error)
	Send(ctx context.Context, call SessionCall, localID, message string) error
	Stop(ctx context.Context, owner, localID string) (execution.Outcome, error)
	Resident(sessionID string) bool
}

// Status reads owner-scoped session state and observes settled turns.
type Status interface {
	Status(ctx context.Context, owner, localID string) ([]delegation.View, error)
	Wait(
		ctx context.Context,
		owner string,
		req WaitRequest,
		onProgress func(context.Context, WaitProgress),
	) (WaitResult, error)
}

// Workflows authorizes and updates workflow runs and reports identity failures.
type Workflows interface {
	Activate(ctx context.Context, caller WorkflowCaller, req Activation) (workflow.Run, error)
	Find(ctx context.Context, actor delegation.Identity, cwd string) ([]Candidate, error)
	Inspect(ctx context.Context, actor delegation.Identity, runID string) (workflow.Run, error)
	Transition(ctx context.Context, caller WorkflowCaller, req Move) (WorkflowTransition, error)
	Exit(ctx context.Context, caller WorkflowCaller, run Selection, reason string) (workflow.Run, error)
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

// WorkflowCaller carries the authorized identity and an observation for last-activity accounting only.
type WorkflowCaller struct {
	CallID   mo.Option[string]
	Identity delegation.Identity
	Resident bool
}

// WorkflowTransition also reports whether the destination was visited for the first time.
type WorkflowTransition struct {
	Run        workflow.Run
	FirstVisit bool
}

// Activation selects either a fresh task or one specific run to replace against one catalog snapshot.
// For a fresh task, CWD requests external directory resolution (including an omitted path as Some("")).
// None uses the verified managed or delegated workspace in WorkflowCaller.Identity.Origin.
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
	Results  []delegation.View
}
