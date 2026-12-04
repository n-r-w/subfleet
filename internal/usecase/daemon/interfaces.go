package daemon

import (
	"context"

	"github.com/n-r-w/subfleet-go/internal/domain/config"
	"github.com/n-r-w/subfleet-go/internal/domain/driver"
)

//go:generate go tool mockgen -destination=interfaces_mock_test.go -package=daemon -build_constraint=!integration github.com/n-r-w/subfleet-go/internal/usecase/daemon CatalogLifecycle,OperatorLifecycle,SessionLifecycle,ManagedAgentManager

// ConfigLoader reads and validates the same complete configuration as startup.
type ConfigLoader func() (config.Config, error)

// CatalogLifecycle publishes the prepared configuration to new reads and launches.
type CatalogLifecycle interface {
	Publish(config.Config)
}

// OperatorLifecycle fences live readers around the catalog publication.
type OperatorLifecycle interface {
	PolicyChanged(publish func())
}

// SessionLifecycle orders launch selection, retained definitions and graceful shutdown.
type SessionLifecycle interface {
	SweepManagedAgents(context.Context, driver.Kind, func(context.Context, []driver.AgentReference) error) error
	BeginShutdown()
	Close(context.Context) error
}

// ManagedAgentManager maintains driver-specific definitions without exposing their format.
type ManagedAgentManager interface {
	Materialize(context.Context, config.Config) (map[string]string, error)
	Prune(context.Context, config.Config, []driver.AgentReference) error
}
