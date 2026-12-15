// Package hook implements daemon-side startup initialization and compaction recovery for client hooks.
package hook

import (
	"context"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/mcp"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

//go:generate go tool mockgen -source=interfaces.go -destination=interfaces_mock_test.go -package=hook -build_constraint=!integration

// Catalog supplies permitted subagents and workflows for a resolved caller identity.
type Catalog interface {
	WorkflowCatalog() config.WorkflowCatalog
	ToolAccess(actor session.Identity) mcp.ToolAccess
	ListSubagents(ctx context.Context, actor session.Identity) ([]mcp.Subagent, error)
}

// Orchestrators identifies hook callers and initializes or verifies startup orchestrators.
type Orchestrators interface {
	IdentifyForDiscovery(ctx context.Context, sessionID mo.Option[string]) (session.Identity, error)
	InitializeForStartup(ctx context.Context, sessionID, cwd mo.Option[string]) (mcp.Initialization, error)
	VerifyOrchestrator(ctx context.Context, credentials mcp.Credentials) (session.Identity, error)
}

// SessionStatus reads owner-scoped child session summaries.
type SessionStatus interface {
	Status(ctx context.Context, owner, localID string) ([]session.View, error)
}

// Workflows locates and inspects active runs owned by a caller.
type Workflows interface {
	Find(context.Context, session.Identity, string) ([]mcp.Candidate, error)
	Inspect(context.Context, session.Identity, string) (workflow.Run, error)
}
