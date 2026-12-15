// Package hook implements daemon-side startup initialization and compaction recovery for client hooks.
package hook

import (
	"context"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=hook -build_constraint=!integration

// ToolAccess reports which MCP tool families a hook caller may use.
type ToolAccess struct {
	Subagents bool
	Workflows bool
}

// Subagent describes an available role permitted for the hook caller.
type Subagent struct {
	Name        string
	Description string
}

// Initialization holds the orchestrator credential and resolved actor returned at startup.
type Initialization struct {
	Token string
	Actor session.Identity
}

// Candidate identifies one unfinished workflow run owned by a hook caller.
type Candidate struct {
	ID, WorkflowID, StageID, CWD, Description string
	UpdatedAt                                 time.Time
}

// Catalog supplies permitted subagents and workflows for a resolved caller identity.
type Catalog interface {
	WorkflowCatalog() config.WorkflowCatalog
	StartupToolAccess(actor session.Identity) ToolAccess
	AvailableSubagents(ctx context.Context, actor session.Identity) ([]Subagent, error)
}

// Orchestrators identifies hook callers and initializes or verifies startup orchestrators.
type Orchestrators interface {
	IdentifyForDiscovery(ctx context.Context, sessionID mo.Option[string]) (session.Identity, error)
	InitializeForStartup(ctx context.Context, sessionID, cwd mo.Option[string]) (Initialization, error)
	VerifyOrchestrator(ctx context.Context, credentials session.Credentials) (session.Identity, error)
}

// SessionStatus reads owner-scoped child session summaries.
type SessionStatus interface {
	Status(ctx context.Context, owner, localID string) ([]session.View, error)
}

// Workflows locates and inspects active runs owned by a caller.
type Workflows interface {
	FindActiveRuns(context.Context, session.Identity, string) ([]Candidate, error)
	Inspect(context.Context, session.Identity, string) (workflow.Run, error)
}
