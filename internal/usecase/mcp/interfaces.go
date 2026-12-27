// Package mcp orchestrates application-layer MCP discovery, delegation, and workflow scenarios.
package mcp

import (
	"context"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// Memory reads session history under a verified caller's access grant.
type Memory interface {
	Recall(context.Context, CallerContext, RecallRequest) (RecallResponse, error)
	Get(context.Context, CallerContext, GetRequest) (GetResponse, error)
	Scan(context.Context, CallerContext, ScanRequest) (ScanResponse, error)
	Sessions(context.Context, CallerContext, SessionsRequest) (SessionsResponse, error)
	Sketch(context.Context, CallerContext, SketchRequest) (SketchResponse, error)
}

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=mcp -build_constraint=!integration

// CallOwner identifies a verified registration and, only for a managed root,
// the binding whose epoch must still be current when the effect commits.
type CallOwner struct {
	// Owner is the verified orchestrator ID owning the call.
	Owner string
	// Epoch holds the managed binding epoch when the caller is a managed root.
	Epoch mo.Option[int64]
}

// Invocation contains the request coordinates, not credentials or transcript bodies.
type Invocation struct {
	// Tool names the invoked MCP tool.
	Tool string
	// LocalIDs lists the caller-local session IDs targeted by the call.
	LocalIDs []string
	// Timeout is the effective wait duration, if applicable.
	Timeout time.Duration
}

// CallCompletion captures the mutually exclusive terminal disposition of a journaled call.
type CallCompletion struct {
	// Wait holds the result of a successful wait, including local timeouts.
	Wait mo.Option[WaitResult]
	// Canceled reports that the operation ended with bare cancellation caused by the caller.
	Canceled bool
	// Diagnostic preserves the error of a failed call.
	Diagnostic string
}

// CallJournal reserves verified calls before tool work. The actual
// effect is linked by its originating transaction, not by the reply.
type CallJournal interface {
	BeginCall(context.Context, CallOwner, string, Invocation) (delegation.Origin, error)
	FinishCall(context.Context, string, CallCompletion) error
}

// CallSignals publishes committed verified call observations.
type CallSignals interface{ CallCommitted(string) }

// Catalog exposes caller-scoped configuration snapshots, tool access, and available subagents.
type Catalog interface {
	WorkflowCatalog() config.WorkflowCatalog
	ToolAccess(actor delegation.Identity) ToolAccess
	MemoryAccess(actor delegation.Identity) memory.Scope
	WaitPolicy(actor delegation.Identity) delegation.WaitPolicy
	InitCatalog(ctx context.Context, actor delegation.Identity) (CatalogSnapshot, error)
	ListSubagents(ctx context.Context, actor delegation.Identity) ([]Subagent, error)
}

// Orchestrators identifies callers, issues orchestrator credentials, and verifies credentials.
type Orchestrators interface {
	VerifyBinding(ctx context.Context, proof string) (VerifiedBinding, error)
	Identify(ctx context.Context, sessionID mo.Option[string]) (delegation.Identity, error)
	IdentifyForDiscovery(ctx context.Context, sessionID mo.Option[string]) (delegation.Identity, error)
	ResolveManagedRoot(ctx context.Context, ownerID string) (string, bool, error)
	Initialize(ctx context.Context, sessionID, cwd mo.Option[string]) (string, delegation.Identity, error)
	VerifyOrchestrator(ctx context.Context, creds delegation.Credentials) (delegation.Identity, error)
}

// VerifiedBinding carries the authenticated handle and its discovery signal.
type VerifiedBinding struct {
	// Binding is the authenticated managed root binding.
	Binding delegation.ManagedBinding
	// HasSessions reports whether the managed root has existing child sessions.
	HasSessions bool
	// HasRuns reports whether the managed root has existing workflow runs.
	HasRuns bool
	// ToolsListed records the tool names exposed during MCP tools/list discovery.
	ToolsListed func([]string)
	// MaxWait is the optional effective ceiling of the live bridge.
	MaxWait mo.Option[time.Duration]
}

// SessionCall identifies the owner and the verified invocation, if journaled.
type SessionCall struct {
	// Owner is the verified orchestrator ID owning the call.
	Owner string
	// ID holds the journaled call ID when the invocation was recorded.
	ID mo.Option[string]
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
	// MemoryScope caps available history queries.
	MemoryScope memory.Scope
	// Subagents reports whether subagent tools are visible to the caller.
	Subagents bool
	// Workflows reports whether workflow tools are visible to the caller.
	Workflows bool
	// Init reports whether the init tool is visible to the caller.
	Init bool
	// WaitPolicy holds the configured ceiling for the caller's delegated role.
	WaitPolicy delegation.WaitPolicy
}

// Subagent describes an available role permitted by the acting agent.
type Subagent struct {
	// Name is the configured subagent role identifier.
	Name string
	// Description summarizes the role for the caller.
	Description string
}

// CatalogSnapshot holds tool access, workflow definitions, and available subagents from one config snapshot.
type CatalogSnapshot struct {
	// Access reports which MCP tool families the caller may discover.
	Access ToolAccess
	// Workflows is the workflow catalog evaluated from the snapshot.
	Workflows config.WorkflowCatalog
	// Subagents lists available permitted subagent roles.
	Subagents []Subagent
}

// WorkflowCaller carries the authorized identity and an observation for last-activity accounting only.
type WorkflowCaller struct {
	// CallID holds the journaled call ID when the mutation was recorded.
	CallID mo.Option[string]
	// Identity is the authorized actor performing the workflow operation.
	Identity delegation.Identity
	// Resident reports whether a delegated caller currently has an active in-memory session.
	Resident bool
}

// WorkflowTransition also reports whether the destination was visited for the first time.
type WorkflowTransition struct {
	// Run is the updated workflow run after the transition.
	Run workflow.Run
	// FirstVisit reports whether the destination stage had not been visited before.
	FirstVisit bool
}

// Activation selects either a fresh task or one specific run to replace against one catalog snapshot.
// For a fresh task, CWD requests external directory resolution (including an omitted path as Some("")).
// None uses the verified managed or delegated workspace in WorkflowCaller.Identity.Origin.
type Activation struct {
	// Catalog is the enabled workflow catalog snapshot used for validation.
	Catalog config.WorkflowCatalog
	// WorkflowID identifies the workflow definition to activate.
	WorkflowID string
	// CWD holds the requested working directory for external activation, or None for managed/delegated origins.
	CWD mo.Option[string]
	// Description holds an optional short description of the workflow task.
	Description mo.Option[string]
	// Replace optionally selects an existing run to supersede atomically.
	Replace mo.Option[Selection]
}

// Selection names the observed revision for a requested change.
type Selection struct {
	// ID identifies the target workflow run.
	ID string
	// Revision is the caller-observed optimistic concurrency revision.
	Revision int64
}

// Move requests a directed change on a selected run.
type Move struct {
	// Run selects the target workflow run and its expected revision.
	Run Selection
	// To names the destination stage ID.
	To string
	// Basis explains the evidence or reasoning for the transition.
	Basis string
	// Ground optionally names the selected transition ground ID.
	Ground mo.Option[string]
}

// Candidate identifies one unfinished task without disclosing its definition.
type Candidate struct {
	// ID, WorkflowID, StageID, CWD, and Description identify the unfinished run and its location.
	ID, WorkflowID, StageID, CWD, Description string
	// UpdatedAt records when the run was last updated.
	UpdatedAt time.Time
}

// StartRequest selects the first task under a verified identity.
type StartRequest struct {
	// Agent names the configured subagent role to launch.
	Agent string
	// CWD is the working directory for the new session.
	CWD string
	// Description is a short task summary for operator views.
	Description string
	// Prompt is the initial instruction sent to the subagent.
	Prompt string
}

// WaitRequest selects an owned batch and its observation deadline.
type WaitRequest struct {
	// LocalIDs lists the caller-local session IDs to observe.
	LocalIDs []string
	// Timeout bounds how long to wait for settlement.
	Timeout time.Duration
}

// WaitProgress describes committed changes observed in an owned batch.
type WaitProgress struct {
	// Settled is the count of observed sessions that have settled.
	Settled int
	// Total is the total count of sessions in the waited batch.
	Total int
}

// WaitResult returns committed results and any live write-fault outcomes.
type WaitResult struct {
	// TimedOut reports whether the observation deadline expired before completion.
	TimedOut bool
	// Results contains the observed status views for the waited sessions.
	Results []delegation.View
	// InactiveLocalIDs lists inactive targets in request order.
	InactiveLocalIDs []string
}
