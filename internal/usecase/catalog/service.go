// Package catalog applies the configured caller policy.
package catalog

import (
	"fmt"
	"maps"

	"github.com/n-r-w/subfleet-go/internal/controller/mcp"
	"github.com/n-r-w/subfleet-go/internal/domain/config"
)

// Service resolves caller labels using the active startup policy.
type Service struct {
	callers config.Callers
}

// Service provides initial caller resolution to the MCP controller.
var _ mcp.CatalogUsecase = (*Service)(nil)

// New takes an independent copy of the caller policy.
func New(callers config.Callers) *Service {
	callers.Names = maps.Clone(callers.Names)
	return &Service{callers: callers}
}

// ResolveInitialCaller selects a known caller or applies the configured fallback.
func (s *Service) ResolveInitialCaller(requested string) (string, error) {
	if requested == "" {
		return s.callers.Default, nil
	}
	if _, ok := s.callers.Names[requested]; ok {
		return requested, nil
	}
	if s.callers.Strict {
		return "", fmt.Errorf("unknown caller %q", requested)
	}
	return s.callers.Default, nil
}
