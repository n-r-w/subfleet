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

// Sessions identifies hook callers, initializes startup orchestrators, and lists child sessions.
type Sessions interface {
	IdentifyForDiscovery(context.Context, mo.Option[string]) (session.Identity, error)
	InitializeForStartup(context.Context, mo.Option[string], mo.Option[string]) (mcp.Initialization, error)
	VerifyOrchestrator(context.Context, mcp.Credentials) (session.Identity, error)
	Status(context.Context, mcp.Credentials, string) ([]session.View, error)
}

// Workflows locates and inspects active runs owned by a caller.
type Workflows interface {
	Find(context.Context, session.Identity, string) ([]mcp.Candidate, error)
	Inspect(context.Context, session.Identity, string) (workflow.Run, error)
}
