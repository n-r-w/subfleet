package catalog

import (
	"errors"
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
	choice, ok := p.cfg.ManagedOrchestrators[name]
	if p.revision != revision || !ok {
		return uc.ManagedSettings{}, mo.None[workflow.Definition](), errors.New(
			"managed selection changed; review the configuration",
		)
	}
	def, allowed := p.cfg.Catalog().Lookup(config.Orchestrator, initial)
	if initial != "" && !allowed {
		return uc.ManagedSettings{}, mo.None[workflow.Definition](), workflow.ErrWorkflowForbidden
	}
	backend := p.cfg.Backends[choice.Backend]
	return uc.ManagedSettings{
		Choice:         choice,
		Backend:        backend,
		ServerSettings: p.cfg.ServerDriverSettings[backend.Driver],
		IdleTTLSeconds: p.cfg.IdleTTLSeconds,
		ManagedAgent:   p.cfg.ManagedOrchestratorAgents[name],
	}, mo.TupleToOption(def, allowed), nil
}
