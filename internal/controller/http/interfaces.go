package http

import (
	"context"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet-go/internal/domain/catalog"
	"github.com/n-r-w/subfleet-go/internal/domain/driver"
)

// CatalogUsecase provides operator views of configured backends and roles.
type CatalogUsecase interface {
	CheckBackends(ctx context.Context) map[string]catalog.Availability
	ListAgents(ctx context.Context, requested mo.Option[string]) (AgentCatalog, error)
}

// AgentCatalog is the catalog visible under an optional caller filter.
type AgentCatalog struct {
	Caller mo.Option[string]
	Agents []Agent
}

// Agent describes a configured role and the outcome of checking its backend.
type Agent struct {
	Name         string
	Description  string
	Backend      string
	Driver       driver.Kind
	Model        string
	Tags         []string
	Availability catalog.Availability
}
