package mcp

import (
	"context"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=mcp -build_constraint=integration

// CatalogUsecase selects the available launch targets for a verified agent.
type CatalogUsecase interface {
	WorkflowCatalog() config.WorkflowCatalog
	ToolAccess(actor session.Identity) ToolAccess
	ListSubagents(ctx context.Context, actor session.Identity) ([]Subagent, error)
}

// ToolAccess reports which MCP tool families a caller may discover.
type ToolAccess struct {
	Subagents bool
	Workflows bool
}

// Credentials identifies the owner and the agent acting for it.
type Credentials struct {
	SessionID mo.Option[string]
	Token     string
}

// DelegationUsecase identifies callers and runs owner-scoped operations.
type DelegationUsecase interface {
	Identify(context.Context, mo.Option[string]) (session.Identity, error)
	IdentifyForDiscovery(context.Context, mo.Option[string]) (session.Identity, error)
	Initialize(ctx context.Context, sessionID, cwd mo.Option[string]) (Initialization, error)
	InitializeForStartup(ctx context.Context, sessionID, cwd mo.Option[string]) (Initialization, error)
	VerifyOrchestrator(ctx context.Context, credentials Credentials) (session.Identity, error)
	Start(ctx context.Context, request StartRequest) (string, error)
	Send(ctx context.Context, credentials Credentials, localID, message string) error
	Stop(ctx context.Context, credentials Credentials, localID string) (session.Outcome, error)
	Status(ctx context.Context, credentials Credentials, localID string) ([]session.View, error)
	Wait(ctx context.Context, request WaitRequest, onProgress func(context.Context, WaitProgress)) (WaitResult, error)
}

// WorkflowUsecase authorizes work for a verified executor.
type WorkflowUsecase interface {
	Activate(context.Context, session.Identity, Activation) (workflow.Run, error)
	Find(context.Context, session.Identity, string) ([]Candidate, error)
	Inspect(context.Context, session.Identity, string) (workflow.Run, error)
	Transition(context.Context, session.Identity, Move) (workflow.Run, bool, error)
	Exit(context.Context, session.Identity, Selection, string) (workflow.Run, error)
	ReportIdentityFailure(context.Context, error) error
}

// Activation selects either a fresh task or one specific run to replace.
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
	Credentials Credentials
	Agent       string
	CWD         string
	Description string
	Prompt      string
}

// WaitRequest selects an owned batch and its observation deadline.
type WaitRequest struct {
	Credentials Credentials
	LocalIDs    []string
	Any         bool
	Timeout     time.Duration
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

// Initialization is the credential an agent uses to address its orchestrator.
type Initialization struct {
	Token string
	Actor session.Identity
}

// Subagent describes an available role permitted by the acting agent.
type Subagent struct {
	Name        string
	Description string
}
