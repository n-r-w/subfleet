// Package catalog applies caller policy and checks backend availability.
package catalog

import (
	"fmt"
	"maps"
	"sync/atomic"

	httpcontroller "github.com/n-r-w/subfleet-go/internal/controller/http"
	"github.com/n-r-w/subfleet-go/internal/controller/mcp"
	"github.com/n-r-w/subfleet-go/internal/domain/config"
	"github.com/n-r-w/subfleet-go/internal/domain/driver"
	"github.com/n-r-w/subfleet-go/internal/usecase/daemon"
	"github.com/n-r-w/subfleet-go/internal/usecase/operator"
	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

// Service owns the active validated snapshot and checks availability by driver.
type Service struct {
	active   atomic.Pointer[config.Config]
	checkers map[driver.Kind]AvailabilityChecker
}

// Service supplies the host and Operator views of the catalog.
var (
	_ mcp.CatalogUsecase            = (*Service)(nil)
	_ httpcontroller.CatalogUsecase = (*Service)(nil)
	_ session.CatalogPolicy         = (*Service)(nil)
	_ operator.CallerPolicy         = (*Service)(nil)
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
	cfg.Callers.Policies = maps.Clone(cfg.Callers.Policies)
	s.active.Store(&cfg)
}

// ResolveInitialCaller selects a known caller or applies the configured fallback.
func (s *Service) ResolveInitialCaller(requested string) (string, error) {
	return resolveInitialCaller(s.active.Load().Callers, requested)
}

// resolveInitialCaller uses only the supplied snapshot's caller policy.
func resolveInitialCaller(callers config.Callers, requested string) (string, error) {
	if requested == "" {
		return callers.Default, nil
	}
	if _, ok := callers.Policies[requested]; ok {
		return requested, nil
	}
	if callers.Strict {
		return "", fmt.Errorf("unknown caller %q", requested)
	}
	return callers.Default, nil
}
