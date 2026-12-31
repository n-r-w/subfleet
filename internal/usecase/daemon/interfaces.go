package daemon

import (
	"context"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
)

// MemoryConfigSync applies the published memory settings and reports a change to the active configuration.
type MemoryConfigSync interface {
	ApplyConfig(cfg config.MemoryConfig) bool
}

// WorkspaceChangeNotifier invalidates Workbench snapshots that depend on the active configuration.
type WorkspaceChangeNotifier interface {
	NotifyWorkspaceChanged()
}

// QuotaConfigSync reconciles discovered subscription candidates after a published reload.
type QuotaConfigSync interface {
	// ApplyConfig reconciles quota candidates against the published configuration after reload.
	ApplyConfig(cfg config.Config)
}

// AutoArchiveConfigSync updates the background auto-archive threshold after startup and reload publications.
type AutoArchiveConfigSync interface {
	// ApplyAutoArchiveConfig updates the inactivity window in days; zero disables background archiving.
	ApplyAutoArchiveConfig(days int)
}

//go:generate go tool mockgen -destination=interfaces_mock_test.go -package=daemon -build_constraint=!integration github.com/n-r-w/subfleet/internal/usecase/daemon CatalogLifecycle,SessionLifecycle,ManagedAgentManager,MemoryConfigSync,WorkspaceChangeNotifier,QuotaConfigSync,AutoArchiveConfigSync

// ConfigLoader reads and validates the same complete configuration as startup.
type ConfigLoader func() (config.Config, error)

// CatalogLifecycle publishes the prepared configuration to new reads and launches.
type CatalogLifecycle interface {
	Publish(config.Config)
}

// SessionLifecycle orders launch selection, retained definitions and graceful shutdown.
type SessionLifecycle interface {
	// ReconcileOrchestrators reconciles durable per-orchestrator catalog and default state before catalog publication.
	ReconcileOrchestrators(context.Context, config.Config) error
	SweepManagedAgents(context.Context, driver.Kind, func(context.Context, []driver.AgentReference) error) error
	BeginShutdown()
	Close(context.Context) error
}

// ManagedDefinitions groups opaque materialized driver definitions by namespace.
type ManagedDefinitions struct {
	// Agents holds materialized definitions keyed by delegated role name.
	Agents map[string]string
	// Orchestrators holds materialized definitions keyed by managed orchestrator profile name.
	Orchestrators map[string]string
}

// ManagedAgentManager maintains driver-specific definitions without exposing their format.
type ManagedAgentManager interface {
	// Materialize writes required definition files for cfg and returns opaque definitions grouped by namespace.
	Materialize(context.Context, config.Config) (ManagedDefinitions, error)
	// Prune removes unreferenced daemon-installed definition files not retained by cfg or retained launches.
	Prune(context.Context, config.Config, []driver.AgentReference) error
}
