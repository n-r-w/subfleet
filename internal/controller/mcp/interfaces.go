package mcp

import (
	"context"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=mcp -build_constraint=integration

// Usecase handles all MCP discovery, delegation, and workflow application scenarios.
type Usecase interface {
	VerifyBinding(ctx context.Context, proof string) (ManagedPrincipal, error)
	ToolAccess(ctx context.Context, sessionID mo.Option[string]) (ToolAccess, error)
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
	Credentials delegation.Credentials
	Binding     mo.Option[delegation.ManagedBinding]
}

// ManagedPrincipal is the immutable principal attached to a verified SDK request.
type ManagedPrincipal struct {
	Binding              delegation.ManagedBinding
	HasSessions, HasRuns bool
	ToolsListed          func([]string)
}

// ToolAccess reports which MCP tool families a caller may discover.
type ToolAccess struct {
	Subagents bool
	Workflows bool
	Init      bool
}

// WorkflowPreview carries a permitted workflow definition and whether the caller is delegated.
type WorkflowPreview struct {
	Definition workflow.Definition
	Delegated  bool
}

// Activation selects either a fresh task or one specific run to replace.
type Activation struct {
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

// Initialization is the credential and embedded catalogs returned to an initializing caller.
type Initialization struct {
	Token     string
	Subagents []Subagent
	Workflows []workflow.Definition
}

// Subagent describes an available role permitted by the acting agent.
type Subagent struct {
	Name        string
	Description string
}
