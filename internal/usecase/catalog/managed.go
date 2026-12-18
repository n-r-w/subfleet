package catalog

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/n-r-w/subfleet/internal/domain/config"
)

// ManagedChoices returns configured names and the revision to use for selection.
func (s *Service) ManagedChoices() (names []string, revision string) {
	current := s.active.Load()
	return slices.Sorted(maps.Keys(current.cfg.ManagedOrchestrators)), current.revision
}

// ManagedSelection contains immutable root settings from one reviewed publication.
type ManagedSelection struct {
	Choice         config.ManagedOrchestrator
	Backend        config.Backend
	ServerSettings []byte
	Permissions    config.Permissions
	MaxDepth       uint64
}

// SelectManaged selects a root without looking up a delegated role or consuming depth.
func (s *Service) SelectManaged(name, revision string) (ManagedSelection, error) {
	current := s.active.Load()
	if current.revision != revision {
		return ManagedSelection{}, errors.New("catalog changed; review the managed configuration again")
	}
	cfg := current.cfg
	choice, ok := cfg.ManagedOrchestrators[name]
	if !ok {
		return ManagedSelection{}, fmt.Errorf("managed configuration %q is not configured", name)
	}
	backend := cfg.Backends[choice.Backend]
	return ManagedSelection{
		Choice:         choice,
		Backend:        backend,
		ServerSettings: cfg.ServerDriverSettings[backend.Driver],
		Permissions:    cfg.Orchestrator,
		MaxDepth:       cfg.MaxDepth,
	}, nil
}
