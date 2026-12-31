package catalog

import (
	"errors"
	"maps"
	"slices"

	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
)

// workflowChoices projects permitted orchestrator workflow definitions into IDs and structured options.
func workflowChoices(defs []workflow.Definition) ([]string, []workbench.WorkflowOption) {
	ids := make([]string, len(defs))
	options := make([]workbench.WorkflowOption, len(defs))
	for i := range defs {
		ids[i] = defs[i].ID
		options[i] = workbench.WorkflowOption{
			ID:          defs[i].ID,
			Description: defs[i].Description,
		}
	}
	return ids, options
}

// managedSettingsFor builds resolved ManagedSettings for one configured managed orchestrator from a publication.
func managedSettingsFor(cfg *config.Config, name string, choice config.ManagedOrchestrator) uc.ManagedSettings {
	backend := cfg.Backends[choice.Backend]
	return uc.ManagedSettings{
		Choice:         choice,
		Backend:        backend,
		ServerSettings: cfg.ServerDriverSettings[backend.Driver],
		IdleTTLSeconds: cfg.IdleTTLSeconds,
		ManagedAgent:   cfg.ManagedOrchestratorAgents[name],
		LaunchOverride: mo.None[chat.Selection](),
	}
}

// LaunchOptions keeps definitions and names on one publication.
func (s *Service) LaunchOptions() workbench.LaunchOptions {
	p := s.active.Load()
	workflows, workflowOptions := workflowChoices(p.cfg.Catalog().List(config.Orchestrator))
	return workbench.LaunchOptions{
		Names:           slices.Sorted(maps.Keys(p.cfg.ManagedOrchestrators)),
		Workflows:       workflows,
		WorkflowOptions: workflowOptions,
		Revision:        p.revision,
	}
}

// ManagedLaunchCatalog returns an atomic publication snapshot of permitted workflows and managed orchestrators.
func (s *Service) ManagedLaunchCatalog() uc.ManagedLaunchCatalog {
	p := s.active.Load()
	workflows, workflowOptions := workflowChoices(p.cfg.Catalog().List(config.Orchestrator))
	names := slices.Sorted(maps.Keys(p.cfg.ManagedOrchestrators))
	orchestrators := lo.Map(names, func(name string, _ int) uc.OrchestratorLaunchSpec {
		choice := p.cfg.ManagedOrchestrators[name]
		return uc.OrchestratorLaunchSpec{
			Configuration: name,
			Settings:      managedSettingsFor(p.cfg, name, choice),
		}
	})
	return uc.ManagedLaunchCatalog{
		Revision:        p.revision,
		Workflows:       workflows,
		WorkflowOptions: workflowOptions,
		Orchestrators:   orchestrators,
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
	return managedSettingsFor(p.cfg, name, choice), mo.TupleToOption(def, allowed), nil
}
