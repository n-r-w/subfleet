// Package hook implements daemon-side startup initialization and compaction recovery for client hooks.
package hook

import (
	"context"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=hook -build_constraint=!integration

// ToolAccess reports which MCP tool families a hook caller may use.
type ToolAccess struct {
	// Subagents reports whether subagent discovery and delegation tools are permitted.
	Subagents bool
	// Workflows reports whether workflow tools are permitted.
	Workflows bool
	// Init reports whether orchestrator initialization is required for the caller.
	Init bool
}

// Subagent describes an available role permitted for the hook caller.
type Subagent struct {
	// Name is the configured subagent role identifier.
	Name string
	// Description summarizes the role for the caller.
	Description string
}

// Initialization holds the orchestrator credential and resolved actor returned at startup.
type Initialization struct {
	// Token is the issued orchestrator credential for subsequent hook and MCP calls.
	Token string
	// Actor is the resolved caller identity bound to the orchestrator.
	Actor delegation.Identity
}

// Candidate identifies one unfinished workflow run owned by a hook caller.
type Candidate struct {
	// ID, WorkflowID, StageID, CWD, and Description identify the active workflow run and its location.
	ID, WorkflowID, StageID, CWD, Description string
	// UpdatedAt records when the workflow run was last updated.
	UpdatedAt time.Time
}

// CatalogSnapshot holds a consistent view of a hook caller's tool access, workflow catalog, and available subagents.
type CatalogSnapshot struct {
	// OrchestratorInstructions holds optional operator-configured orchestrator guidance.
	OrchestratorInstructions string
	// Access reports which MCP tool families the caller may use.
	Access ToolAccess
	// Workflows holds the workflow catalog evaluated from the same snapshot.
	Workflows config.WorkflowCatalog
	// Subagents lists available permitted subagent roles.
	Subagents []Subagent
}

// Catalog supplies permitted subagents and workflows for a resolved caller identity from one configuration snapshot.
type Catalog interface {
	StartupCatalog(ctx context.Context, actor delegation.Identity) (CatalogSnapshot, error)
}

// Orchestrators identifies hook callers and initializes or verifies startup orchestrators.
type Orchestrators interface {
	IdentifyForDiscovery(ctx context.Context, sessionID mo.Option[string]) (delegation.Identity, error)
	InitializeForStartup(ctx context.Context, sessionID, cwd mo.Option[string]) (Initialization, error)
	VerifyOrchestrator(ctx context.Context, credentials delegation.Credentials) (delegation.Identity, error)
}

// SessionStatus reads owner-scoped child session summaries.
type SessionStatus interface {
	Status(ctx context.Context, owner, localID string) ([]delegation.View, error)
}

// Workflows locates and inspects active runs owned by a caller.
type Workflows interface {
	FindActiveRuns(context.Context, delegation.Identity, string) ([]Candidate, error)
	Inspect(context.Context, delegation.Identity, string) (workflow.Run, error)
}
