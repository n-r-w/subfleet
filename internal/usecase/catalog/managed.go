package catalog

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
)

// LaunchOptions keeps definitions and names on one publication.
func (s *Service) LaunchOptions() workbench.LaunchOptions {
	p := s.active.Load()
	return workbench.LaunchOptions{
		Names:    slices.Sorted(maps.Keys(p.cfg.ManagedOrchestrators)),
		Revision: p.revision,
		Workflows: lo.Map(
			p.cfg.Catalog().List(config.Orchestrator),
			func(d workflow.Definition, _ int) string { return d.ID },
		),
	}
}

// ManagedDefinition checks current grants independently of the frozen launch.
func (s *Service) ManagedDefinition(id, revision string) (workflow.Definition, error) {
	p := s.active.Load()
	if p.revision != revision {
		return workflow.Definition{}, errors.New("workflow catalog changed")
	}
	def, ok := p.cfg.Catalog().Lookup(config.Orchestrator, id)
	if !ok {
		return workflow.Definition{}, workflow.ErrWorkflowForbidden
	}
	return def, nil
}

// ManagedLaunch pins the selected settings, not the top-level grants.
func (s *Service) ManagedLaunch(
	name, revision, initial string,
) (uc.ManagedSettings, mo.Option[workflow.Definition], error) {
	p := s.active.Load()
	selection, err := p.selectManaged(name, revision)
	if err != nil {
		return uc.ManagedSettings{}, mo.None[workflow.Definition](), errors.New(
			"managed selection changed; review the configuration",
		)
	}
	def, allowed := p.cfg.Catalog().Lookup(config.Orchestrator, initial)
	if initial != "" && !allowed {
		return uc.ManagedSettings{}, mo.None[workflow.Definition](), workflow.ErrWorkflowForbidden
	}
	return uc.ManagedSettings{
		Choice:         selection.Choice,
		Backend:        selection.Backend,
		ServerSettings: selection.ServerSettings,
		IdleTTLSeconds: p.cfg.IdleTTLSeconds,
	}, mo.TupleToOption(def, allowed), nil
}

// ManagedChoices returns configured names and the revision to use for selection.
func (s *Service) ManagedChoices() (names []string, revision string) {
	options := s.LaunchOptions()
	return options.Names, options.Revision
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
	return s.active.Load().selectManaged(name, revision)
}

func (current *publication) selectManaged(name, revision string) (ManagedSelection, error) {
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
