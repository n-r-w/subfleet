// Package tmux owns terminal-backed sessions and their resources.
package tmux

import (
	"context"
	"fmt"

	"github.com/n-r-w/subfleet/internal/domain/catalog"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/compat"
	"github.com/n-r-w/subfleet/internal/infra/driver/manageddef"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	discovery "github.com/n-r-w/subfleet/internal/usecase/catalog"
	"github.com/n-r-w/subfleet/internal/usecase/daemon"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
	quotauc "github.com/n-r-w/subfleet/internal/usecase/quota"
)

// Service owns terminal installations and selects their native profiles.
type Service struct {
	profiles  map[driver.ProfileKind]ProfileRegistration
	installed *manageddef.ManagedDefinitionStore // Only the serialized configuration lifecycle changes this set.
}

// Service implements discovery, execution, recovery, and managed-agent lifecycle contracts.
var (
	_ discovery.AvailabilityChecker = (*Service)(nil)
	_ executionuc.Driver            = (*Service)(nil)
	_ executionuc.RetainedDriver    = (*Service)(nil)
	_ daemon.ManagedAgentManager    = (*Service)(nil)
	_ quotauc.Collector             = (*Service)(nil)
)

// Shared tmux executable, environment key, and fallback diagnostic label.
const (
	executable          = "tmux"     // executable is the tmux client used for all terminal operations.
	pathEnv             = "PATH"     // pathEnv records the effective executable search path for a launch.
	defaultProfileLabel = "terminal" // defaultProfileLabel names an unregistered or empty profile in diagnostics.
)

// ProtectedPaths collects protected roots from the active, validated installations.
func (s *Service) ProtectedPaths(cfg config.Config) []string {
	var roots []string
	for _, backend := range cfg.Backends {
		if backend.Driver != driver.TmuxSession {
			continue
		}
		reg, ok := s.profiles[backend.Profile]
		if !ok {
			continue
		}
		prof, ok := reg.Compatibility.Default()
		if !ok {
			continue
		}
		provider, ok := prof.(ProtectedPathsProfile)
		if !ok {
			continue
		}
		settings, _ := decodeProfileBackendSettings(backend.Settings)
		roots = append(roots, provider.ProtectedRoots(settings, backend.Env, backend.ExtraArgs)...)
	}
	return roots
}

// New constructs the adapter without accessing any tmux server.
func New(profiles map[driver.ProfileKind]ProfileRegistration) *Service {
	return &Service{
		profiles:  profiles,
		installed: manageddef.NewManagedDefinitionStore(),
	}
}

// CheckAvailability locates tmux without opening a socket and probes the profile CLI.
func (s *Service) CheckAvailability(ctx context.Context, backend config.Backend) catalog.Availability {
	reg, ok := s.profiles[backend.Profile]
	if !ok {
		return catalog.Availability{
			Failure:   fmt.Errorf("unknown terminal profile %q", backend.Profile),
			Version:   "",
			HandlerID: "",
			Warning:   "",
		}
	}
	env := terminalEnv(reg.DefaultEnv, backend.Env)
	if _, err := proc.LookPath(executable, env); err != nil {
		return catalog.Availability{
			Failure:   err,
			Version:   "",
			HandlerID: "",
			Warning:   "",
		}
	}
	backend.Env = env
	return compat.ProbeVersion(ctx, backend, reg.Compatibility)
}

// profileLabel returns the display label for a registered profile or a safe fallback for persisted records.
func (s *Service) profileLabel(kind driver.ProfileKind) string {
	if reg, ok := s.profiles[kind]; ok && reg.Label != "" {
		return reg.Label
	}
	if kind != "" {
		return string(kind)
	}
	return defaultProfileLabel
}
