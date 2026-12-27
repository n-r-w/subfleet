package mcp

import mcpcontroller "github.com/n-r-w/subfleet/internal/controller/mcp"

// Service orchestrates MCP discovery, delegation, and workflow scenarios across leaf use cases.
type Service struct {
	calls         CallJournal
	signals       CallSignals
	catalog       Catalog
	orchestrators Orchestrators
	status        Status
	sessions      Sessions
	workflows     Workflows
	memory        Memory
}

var _ mcpcontroller.Usecase = (*Service)(nil)

// New constructs the MCP application-scenario orchestrator.
func New(
	catalog Catalog,
	orchestrators Orchestrators,
	status Status,
	sessions Sessions,
	workflows Workflows, calls CallJournal, signals CallSignals, memory Memory,
) *Service {
	return &Service{
		calls:         calls,
		signals:       signals,
		catalog:       catalog,
		orchestrators: orchestrators,
		status:        status,
		sessions:      sessions,
		workflows:     workflows,
		memory:        memory,
	}
}
