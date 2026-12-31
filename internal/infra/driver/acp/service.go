package acp

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/n-r-w/subfleet/internal/domain/catalog"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/manageddef"
	usecasecatalog "github.com/n-r-w/subfleet/internal/usecase/catalog"
	"github.com/n-r-w/subfleet/internal/usecase/daemon"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
	quotauc "github.com/n-r-w/subfleet/internal/usecase/quota"
	textgenuc "github.com/n-r-w/subfleet/internal/usecase/textgen"
)

// managedDefinitionPrefix isolates ACP managed agent definition files from tmux files.
const managedDefinitionPrefix = "subfleet-acp-"

// Service owns ACP probing, session launching, saved selection decoding, and managed-agent lifecycle.
type Service struct {
	profiles  map[driver.ProfileKind]ProfileRegistration
	installed *manageddef.ManagedDefinitionStore
	thinking  *thinkingCache
	// timeouts bounds ACP handshake, session, and cancel RPC waits.
	timeouts timeouts
	// clientVersion is the Subfleet build version reported during ACP initialize.
	clientVersion string
}

var (
	_ usecasecatalog.AvailabilityChecker = (*Service)(nil)
	_ executionuc.Driver                 = (*Service)(nil)
	_ executionuc.ManagedDriver          = (*Service)(nil)
	_ executionuc.CatalogProber          = (*Service)(nil)
	_ executionuc.WaitLimitedDriver      = (*Service)(nil)
	_ daemon.ManagedAgentManager         = (*Service)(nil)
	_ quotauc.Collector                  = (*Service)(nil)
	_ textgenuc.Generator                = (*Service)(nil)
	_ textgenuc.EligibilityChecker       = (*Service)(nil)
)

// ProtectedPaths collects protected roots from the active, validated installations.
func (s *Service) ProtectedPaths(cfg policy.Config) []string {
	var roots []string
	for _, backend := range cfg.Backends {
		if backend.Driver != driver.ACP {
			continue
		}
		provider, ok := s.profiles[backend.Profile].Profile.(ProtectedPathsProfile)
		if !ok {
			continue
		}

		roots = append(roots, provider.ProtectedRoots(backend.Settings, backend.Env, backend.ExtraArgs)...)
	}
	return roots
}

// New constructs an ACP driver service with the given profile registry and client version.
func New(profiles map[driver.ProfileKind]ProfileRegistration, clientVersion string) *Service {
	return &Service{
		profiles:      maps.Clone(profiles),
		installed:     manageddef.NewManagedDefinitionStore(),
		thinking:      newThinkingCache(nil),
		timeouts:      defaultTimeouts(),
		clientVersion: clientVersion,
	}
}

// CheckAvailability probes one configured ACP backend through its registered profile.
func (s *Service) CheckAvailability(ctx context.Context, backend policy.Backend) catalog.Availability {
	reg, err := s.lookupProfile(backend.Profile)
	if err != nil {
		return catalog.Availability{
			Version:   "",
			HandlerID: "",
			Failure:   err,
			Warning:   "",
		}
	}
	env := mergeProfileEnv(reg.DefaultEnv, backend.Env)
	return reg.Profile.CheckAvailability(ctx, backend.Bin, env)
}

// SavedSelections extracts original backend selections from a saved ACP launch snapshot without I/O.
func (s *Service) SavedSelections(saved driver.SavedLaunch) (driver.LaunchSelection, error) {
	var snapshot LaunchSnapshot
	if err := json.Unmarshal(saved.Snapshot, &snapshot); err != nil {
		return driver.LaunchSelection{}, fmt.Errorf("decode ACP launch snapshot: %w", err)
	}
	reg, err := s.lookupProfile(snapshot.Profile)
	if err != nil {
		return driver.LaunchSelection{}, err
	}
	return reg.Profile.SavedSelections(snapshot), nil
}

// SweepStaleArtifacts invokes startup cleanup hooks on registered profiles that implement StartupCleaner.
func (s *Service) SweepStaleArtifacts(ctx context.Context) error {
	var errs []error
	for _, kind := range slices.Sorted(maps.Keys(s.profiles)) {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		reg := s.profiles[kind]
		cleaner, ok := reg.Profile.(StartupCleaner)
		if !ok {
			continue
		}
		if err := cleaner.CleanupStale(ctx); err != nil {
			errs = append(errs, fmt.Errorf("ACP profile %q startup cleanup: %w", kind, err))
		}
	}
	return errors.Join(errs...)
}

// lookupProfile returns the registered profile or an explicit unknown-profile error.
func (s *Service) lookupProfile(kind driver.ProfileKind) (ProfileRegistration, error) {
	reg, ok := s.profiles[kind]
	if !ok || reg.Profile == nil {
		return ProfileRegistration{}, fmt.Errorf("unknown ACP profile %q", kind)
	}
	return reg, nil
}

// mergeProfileEnv layers backend.Env over profile default environment variables.
func mergeProfileEnv(defaults, overrides map[string]string) map[string]string {
	if len(defaults) == 0 && len(overrides) == 0 {
		return nil
	}
	merged := make(map[string]string, len(defaults)+len(overrides))
	maps.Copy(merged, defaults)
	maps.Copy(merged, overrides)
	return merged
}
