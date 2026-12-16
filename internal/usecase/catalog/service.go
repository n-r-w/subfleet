// Package catalog applies agent grants and checks backend availability.
package catalog

import (
	"fmt"
	"sync/atomic"

	httpcontroller "github.com/n-r-w/subfleet/internal/controller/http"
	"github.com/n-r-w/subfleet/internal/controller/mcp"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/usecase/daemon"
	"github.com/n-r-w/subfleet/internal/usecase/hook"
	"github.com/n-r-w/subfleet/internal/usecase/orchestrator"
	"github.com/n-r-w/subfleet/internal/usecase/session"
	"github.com/n-r-w/subfleet/internal/usecase/workflow"
)

// Service owns the active validated snapshot and checks availability by driver.
type Service struct {
	active   atomic.Pointer[config.Config]
	checkers map[driver.Kind]AvailabilityChecker
}

// Service supplies the host and Operator views of the catalog.
var (
	_ workflow.Catalog              = (*Service)(nil)
	_ mcp.CatalogUsecase            = (*Service)(nil)
	_ httpcontroller.CatalogUsecase = (*Service)(nil)
	_ session.CatalogPolicy         = (*Service)(nil)
	_ daemon.CatalogLifecycle       = (*Service)(nil)
	_ hook.Catalog                  = (*Service)(nil)
	_ orchestrator.Catalog          = (*Service)(nil)
)

// New takes ownership of the validated configuration snapshot.
func New(cfg config.Config, checkers map[driver.Kind]AvailabilityChecker) *Service {
	s := &Service{
		active:   atomic.Pointer[config.Config]{},
		checkers: checkers,
	}
	s.Publish(cfg)
	return s
}

// Publish replaces the complete immutable snapshot after candidate preparation succeeds.
func (s *Service) Publish(cfg config.Config) {
	s.active.Store(&cfg)
}

// WorkflowCatalog selects a consistent generation for discovery, activation or continuation.
func (s *Service) WorkflowCatalog() config.WorkflowCatalog {
	return s.active.Load().Catalog()
}

// ToolAccess reports which tool families the caller may discover under the active configuration.
func (s *Service) ToolAccess(actor state.Identity) mcp.ToolAccess {
	subagents, workflows := s.toolAccess(actor)
	return mcp.ToolAccess{
		Subagents: subagents,
		Workflows: workflows,
	}
}

// StartupToolAccess reports which tool families a startup or restore hook caller may use.
func (s *Service) StartupToolAccess(actor state.Identity) hook.ToolAccess {
	subagents, workflows := s.toolAccess(actor)
	return hook.ToolAccess{
		Subagents: subagents,
		Workflows: workflows,
	}
}

// DiscoveryToolAccess reports which tool families an initializing orchestrator caller may discover.
func (s *Service) DiscoveryToolAccess(actor state.Identity) orchestrator.ToolAccess {
	subagents, workflows := s.toolAccess(actor)
	return orchestrator.ToolAccess{
		Subagents: subagents,
		Workflows: workflows,
	}
}

// toolAccess evaluates subagent and workflow discovery permissions for actor under the active configuration.
func (s *Service) toolAccess(actor state.Identity) (subagents, workflows bool) {
	cfg := s.active.Load()
	catalog := cfg.Catalog()
	permissions, ok := catalog.PermissionsFor(actor.Agent)
	if !ok {
		return false, false
	}
	return actor.Depth < cfg.MaxDepth && permissions.Agents.Any(), catalog.Enabled() && permissions.Workflows.Any()
}

// grants returns only the current permissions of the acting identity.
func grants(cfg *config.Config, actor state.Identity) (config.Grants, error) {
	permissions, ok := cfg.Catalog().PermissionsFor(actor.Agent)
	if !ok {
		return config.Grants{}, fmt.Errorf("agent %q is no longer configured", actor.Agent)
	}
	return permissions.Agents, nil
}
