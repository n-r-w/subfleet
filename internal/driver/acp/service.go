package acp

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"

	"github.com/n-r-w/subfleet/internal/domain/catalog"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/driver/common"
	usecasecatalog "github.com/n-r-w/subfleet/internal/usecase/catalog"
	"github.com/n-r-w/subfleet/internal/usecase/daemon"
	"github.com/n-r-w/subfleet/internal/usecase/operator"
	"github.com/n-r-w/subfleet/internal/usecase/session"
)

// managedDefinitionPrefix isolates ACP managed agent definition files from tmux files.
const managedDefinitionPrefix = "subfleet-acp-"

// Service owns ACP probing, session launching, saved selection decoding, and managed-agent lifecycle.
type Service struct {
	logsDir   string
	profiles  map[driver.ProfileKind]ProfileRegistration
	installed *common.ManagedDefinitionStore
	timeouts  timeouts
}

var (
	_ usecasecatalog.AvailabilityChecker = (*Service)(nil)
	_ session.Driver                     = (*Service)(nil)
	_ daemon.ManagedAgentManager         = (*Service)(nil)
)

// New constructs an ACP driver service with the given diagnostic log directory and profile registry.
func New(logsDir string, profiles map[driver.ProfileKind]ProfileRegistration) *Service {
	return &Service{
		logsDir:   logsDir,
		profiles:  maps.Clone(profiles),
		installed: common.NewManagedDefinitionStore(),
		timeouts:  defaultTimeouts(),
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
func (s *Service) SavedSelections(saved operator.SavedLaunch) (operator.LaunchSelection, error) {
	var snapshot LaunchSnapshot
	if err := json.Unmarshal(saved.Snapshot, &snapshot); err != nil {
		return operator.LaunchSelection{}, fmt.Errorf("decode ACP launch snapshot: %w", err)
	}
	reg, err := s.lookupProfile(snapshot.Profile)
	if err != nil {
		return operator.LaunchSelection{}, err
	}
	return reg.Profile.SavedSelections(snapshot), nil
}

// SweepStaleLogs removes leftover diagnostic files in logsDir from previous daemon runs.
func (s *Service) SweepStaleLogs(ctx context.Context) error {
	if s.logsDir == "" {
		return nil
	}
	entries, err := os.ReadDir(s.logsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read ACP log directory %q: %w", s.logsDir, err)
	}
	var errs []error
	for _, entry := range entries {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if entry.IsDir() {
			continue
		}
		path := filepath.Join(s.logsDir, entry.Name())
		if removeErr := os.Remove(path); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			errs = append(errs, removeErr)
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
