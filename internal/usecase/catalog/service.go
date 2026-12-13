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

// Admits checks a named registration against the current catalog at negotiation.
func (s *Service) Admits(reg state.Registration) bool {
	if reg.Delegated && reg.Name == config.Wildcard {
		return true
	}
	role := s.active.Load().Agents[reg.Name]
	return role.Type.Eligible(reg.Delegated)
}

// WorkflowCatalog selects a consistent generation for discovery, activation or continuation.
func (s *Service) WorkflowCatalog() config.WorkflowCatalog {
	cfg := s.active.Load()
	return config.WorkflowCatalog{
		Definitions: cfg.Workflows,
		Agents:      cfg.Agents,
	}
}

// grants returns only the current permissions of the acting identity.
func grants(cfg *config.Config, actor state.Identity) (config.Grants, error) {
	role := cfg.Agents[actor.Agent]
	if !role.Type.Eligible(actor.SessionID.IsSome()) {
		return config.Grants{}, fmt.Errorf("agent %q no longer supports this registration", actor.Agent)
	}
	return role.Agents, nil
}
