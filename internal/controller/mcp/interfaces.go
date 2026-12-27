package mcp

import (
	"context"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=mcp -build_constraint=integration

// Usecase handles all MCP discovery, delegation, and workflow application scenarios.
type Usecase interface {
	Recall(context.Context, Caller, RecallRequest) (RecallResponse, error)
	Get(context.Context, Caller, GetRequest) (GetResponse, error)
	Scan(context.Context, Caller, ScanRequest) (ScanResponse, error)
	Sessions(context.Context, Caller, SessionsRequest) (SessionsResponse, error)
	Sketch(context.Context, Caller, SketchRequest) (SketchResponse, error)
	VerifyBinding(ctx context.Context, proof string) (ManagedPrincipal, error)
	ToolAccess(
		ctx context.Context,
		sessionID mo.Option[string],
		binding mo.Option[delegation.ManagedBinding],
	) (ToolAccess, error)
	Initialize(ctx context.Context, caller Caller, cwd mo.Option[string]) (Initialization, error)
	ListWorkflowPreviews(ctx context.Context, sessionID mo.Option[string]) ([]workflow.Definition, error)
	GetWorkflowPreview(
		ctx context.Context,
		sessionID mo.Option[string],
		workflowID string,
	) (mo.Option[WorkflowPreview], error)

	ListSubagents(ctx context.Context, creds Caller) ([]Subagent, error)
	StartSubagent(ctx context.Context, creds Caller, req StartRequest) (string, error)
	SendSubagent(ctx context.Context, creds Caller, localID, message string) error
	StopSubagent(ctx context.Context, creds Caller, localID string) (execution.Outcome, error)
	SubagentStatus(ctx context.Context, creds Caller, localID string) ([]delegation.View, error)
	WaitSubagents(
		ctx context.Context,
		creds Caller,
		req WaitRequest,
		onProgress func(context.Context, WaitProgress),
	) (WaitResult, error)

	ListWorkflows(ctx context.Context, sessionID mo.Option[string]) ([]workflow.Definition, error)
	ActivateWorkflow(ctx context.Context, creds Caller, req Activation) (workflow.Run, error)
	FindWorkflows(ctx context.Context, creds Caller, cwd string) ([]Candidate, error)
	InspectWorkflow(ctx context.Context, creds Caller, runID string) (workflow.Run, error)
	TransitionWorkflow(ctx context.Context, creds Caller, req Move) (workflow.Run, bool, error)
	ExitWorkflow(ctx context.Context, creds Caller, run Selection, reason string) (workflow.Run, error)
}

// Caller combines the admitted connection with the tool's optional owner token.
type Caller struct {
	// Credentials carries the session ID and optional orchestrator token.
	Credentials delegation.Credentials
	// Binding carries the verified managed bridge binding when present.
	Binding mo.Option[delegation.ManagedBinding]
	// WaitPolicy is the effective wait policy of the admitted connection.
	WaitPolicy delegation.WaitPolicy
}

// ManagedPrincipal is the immutable principal attached to a verified SDK request.
type ManagedPrincipal struct {
	// Binding identifies the managed owner and epoch verified at admission.
	Binding delegation.ManagedBinding
	// HasSessions reports whether the owner has existing delegated sessions.
	HasSessions bool
	// HasRuns reports whether the owner has existing workflow runs.
	HasRuns bool
	// ToolsListed records the tool names advertised to this managed caller.
	ToolsListed func([]string)
	// WaitPolicy is the effective wait policy for this managed bridge.
	WaitPolicy delegation.WaitPolicy
}

// ToolAccess reports which MCP tool families a caller may discover.
type ToolAccess struct {
	// MemoryScope caps advertised history queries.
	MemoryScope memory.Scope
	// Subagents enables discovery of subagent delegation tools.
	Subagents bool
	// Workflows enables discovery of workflow tools.
	Workflows bool
	// Init enables discovery of the init tool.
	Init bool
	// WaitPolicy holds the configured ceiling for the caller's delegated role.
	WaitPolicy delegation.WaitPolicy
}

// WorkflowPreview carries a permitted workflow definition and whether the caller is delegated.
type WorkflowPreview struct {
	// Definition is the workflow metadata exposed as an MCP prompt preview.
	Definition workflow.Definition
	// Delegated reports whether the preview targets a delegated subagent session.
	Delegated bool
}

// Activation selects either a fresh task or one specific run to replace.
type Activation struct {
	// WorkflowID names the workflow definition to start.
	WorkflowID string
	// CWD specifies the task directory for a new non-delegated run.
	CWD mo.Option[string]
	// Description optionally summarizes the task for discovery output.
	Description mo.Option[string]
	// Replace identifies an active run to replace instead of starting fresh.
	Replace mo.Option[Selection]
}

// Selection names the observed revision for a requested change.
type Selection struct {
	// ID is the target workflow run identifier.
	ID string
	// Revision is the last revision observed by the caller.
	Revision int64
}

// Move requests a directed change on a selected run.
type Move struct {
	// Run selects the target run and its expected revision.
	Run Selection
	// To is the destination stage ID.
	To string
	// Basis explains why the transition is being taken.
	Basis string
	// Ground identifies the chosen transition ground when multiple exist.
	Ground mo.Option[string]
}

// Candidate identifies one unfinished task without disclosing its definition.
type Candidate struct {
	// ID is the workflow run identifier.
	ID string
	// WorkflowID is the workflow definition identifier.
	WorkflowID string
	// StageID is the run's current stage identifier.
	StageID string
	// CWD is the task working directory.
	CWD string
	// Description is the optional task summary.
	Description string
	// UpdatedAt is when the run was last modified.
	UpdatedAt time.Time
}

// StartRequest selects the first task under a verified identity.
type StartRequest struct {
	// Agent names the subagent role to launch.
	Agent string
	// CWD is the absolute directory in which the subagent works.
	CWD string
	// Description summarizes the task for status output.
	Description string
	// Prompt is the initial instruction sent to the subagent.
	Prompt string
}

// WaitRequest selects an owned batch and its observation deadline.
type WaitRequest struct {
	// LocalIDs lists the caller-scoped session IDs to observe.
	LocalIDs []string
	// Timeout is the explicit observation duration, if supplied.
	Timeout mo.Option[time.Duration]
}

// WaitProgress describes committed changes observed in an owned batch.
type WaitProgress struct {
	// Settled is the count of requested sessions that have finished.
	Settled int
	// Total is the total number of requested sessions.
	Total int
}

// WaitResult returns committed results and any live write-fault outcomes.
type WaitResult struct {
	// TimedOut reports whether waiting ended at the deadline before completion.
	TimedOut bool
	// Results holds the observable session views at return time.
	Results []delegation.View
	// InactiveLocalIDs lists inactive targets in request order.
	InactiveLocalIDs []string
}

// Initialization is the credential and embedded catalogs returned to an initializing caller.
type Initialization struct {
	// Token is the orchestrator credential issued for this session.
	Token string
	// Subagents lists the roles currently available to the caller.
	Subagents []Subagent
	// Workflows lists the workflow definitions currently available to the caller.
	Workflows []workflow.Definition
}

// Subagent describes an available role permitted by the acting agent.
type Subagent struct {
	// Name is the role identifier used when starting a subagent.
	Name string
	// Description summarizes what the role does.
	Description string
}
