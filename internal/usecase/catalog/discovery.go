package catalog

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"

	operator "github.com/n-r-w/subfleet/internal/controller/http"
	"github.com/n-r-w/subfleet/internal/domain/catalog"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/usecase/hook"
	mcpuc "github.com/n-r-w/subfleet/internal/usecase/mcp"
	textgenuc "github.com/n-r-w/subfleet/internal/usecase/textgen"
)

// Log event messages and attribute keys for backend availability probes.
const (
	backendUnavailable = "backend unavailable" // backendUnavailable logs a failed availability probe.
	backendWarning     = "backend warning"     // backendWarning logs a nonblocking prerequisite issue.
	backendAvailable   = "backend available"   // backendAvailable logs a successful availability probe.
	logKeyBackend      = "backend"
	logKeyDriver       = "driver"
	logKeyVersion      = "version"
	logKeyHandler      = "handler"
	logKeyWarning      = "warning"
	logKeyError        = "error"
)

// ListSubagents probes only permitted roles and returns those currently available.
func (s *Service) ListSubagents(ctx context.Context, actor delegation.Identity) ([]mcpuc.Subagent, error) {
	cfg, names, err := s.availableSubagentNames(ctx, actor)
	if err != nil {
		return nil, err
	}
	available := make([]mcpuc.Subagent, 0, len(names))
	for _, name := range names {
		available = append(available, mcpuc.Subagent{
			Name:        name,
			Description: cfg.Agents[name].Description,
		})
	}
	return available, nil
}

// discoverySnapshot holds tool access, workflow catalog, and available roles evaluated from one config snapshot.
type discoverySnapshot struct {
	// subagentsAccess reports whether the actor may discover subagent tools.
	subagentsAccess bool
	// workflowsAccess reports whether the actor may discover workflow tools.
	workflowsAccess bool
	// initNeeded reports whether the actor should call the init tool.
	initNeeded bool
	// workflows is the workflow catalog view for the snapshot.
	workflows config.WorkflowCatalog
	// cfg is the configuration snapshot used for this discovery evaluation.
	cfg *config.Config
	// names holds sorted available subagent role names when subagentsAccess is true.
	names []string
}

// loadDiscoverySnapshot evaluates tool access, workflow catalog, and available subagents from one active snapshot.
func (s *Service) loadDiscoverySnapshot(ctx context.Context, actor delegation.Identity) (discoverySnapshot, error) {
	cfg := s.active.Load().cfg
	subagentsAccess, workflowsAccess, initNeeded := toolAccessFrom(cfg, actor)
	snapshot := discoverySnapshot{
		subagentsAccess: subagentsAccess,
		workflowsAccess: workflowsAccess,
		initNeeded:      initNeeded,
		workflows:       cfg.Catalog(),
		cfg:             cfg,
		names:           nil,
	}
	if !subagentsAccess {
		return snapshot, nil
	}
	names, err := s.availableSubagentNamesFrom(ctx, cfg, actor)
	if err != nil {
		return discoverySnapshot{}, err
	}
	snapshot.names = names
	return snapshot, nil
}

// mapDiscoverySubagents projects available subagent names from snap into caller-specific items.
func mapDiscoverySubagents[T any](snap discoverySnapshot, build func(name, description string) T) []T {
	if !snap.subagentsAccess {
		return nil
	}
	available := make([]T, 0, len(snap.names))
	for _, name := range snap.names {
		available = append(available, build(name, snap.cfg.Agents[name].Description))
	}
	return available
}

// StartupCatalog resolves hook tool access, workflow catalog, and available subagents from one configuration snapshot.
func (s *Service) StartupCatalog(ctx context.Context, actor delegation.Identity) (hook.CatalogSnapshot, error) {
	snap, err := s.loadDiscoverySnapshot(ctx, actor)
	if err != nil {
		return hook.CatalogSnapshot{}, err
	}
	return hook.CatalogSnapshot{
		OrchestratorInstructions: snap.cfg.OrchestratorInstructions,
		Access: hook.ToolAccess{
			Subagents: snap.subagentsAccess,
			Workflows: snap.workflowsAccess,
			Init:      snap.initNeeded,
		},
		Workflows: snap.workflows,
		Subagents: mapDiscoverySubagents(snap, func(name, description string) hook.Subagent {
			return hook.Subagent{
				Name:        name,
				Description: description,
			}
		}),
	}, nil
}

// InitCatalog resolves MCP tool access, workflow catalog, and available subagents from one configuration snapshot.
func (s *Service) InitCatalog(ctx context.Context, actor delegation.Identity) (mcpuc.CatalogSnapshot, error) {
	snap, err := s.loadDiscoverySnapshot(ctx, actor)
	if err != nil {
		return mcpuc.CatalogSnapshot{}, err
	}
	return mcpuc.CatalogSnapshot{
		Access: mcpuc.ToolAccess{
			Subagents:   snap.subagentsAccess,
			Workflows:   snap.workflowsAccess,
			Init:        snap.initNeeded,
			WaitPolicy:  waitPolicyFrom(snap.cfg, actor),
			MemoryScope: memoryAccessFrom(snap.cfg, actor),
		},
		Workflows: snap.workflows,
		Subagents: mapDiscoverySubagents(snap, func(name, description string) mcpuc.Subagent {
			return mcpuc.Subagent{
				Name:        name,
				Description: description,
			}
		}),
	}, nil
}

// availableSubagentNames resolves the sorted names of permitted roles whose backends are currently available.
func (s *Service) availableSubagentNames(
	ctx context.Context, actor delegation.Identity,
) (*config.Config, []string, error) {
	cfg := s.active.Load().cfg
	available, err := s.availableSubagentNamesFrom(ctx, cfg, actor)
	if err != nil {
		return nil, nil, err
	}
	return cfg, available, nil
}

// availableSubagentNamesFrom resolves available permitted role names against one configuration snapshot.
func (s *Service) availableSubagentNamesFrom(
	ctx context.Context,
	cfg *config.Config,
	actor delegation.Identity,
) ([]string, error) {
	allowed, err := grants(cfg, actor)
	if err != nil {
		return nil, err
	}
	if actor.Depth >= cfg.MaxDepth {
		return nil, nil
	}
	selected, checked := s.checkVisibleAgents(ctx, cfg, allowed)
	if contextErr := ctx.Err(); contextErr != nil {
		return nil, contextErr
	}
	available := make([]string, 0, len(selected))
	for _, name := range selected {
		if checked[cfg.Agents[name].Backend].Failure == nil {
			available = append(available, name)
		}
	}
	return available, nil
}

// ListAgents includes unavailable roles so the operator can diagnose failures.
func (s *Service) ListAgents(ctx context.Context) []operator.Agent {
	cfg := s.active.Load().cfg
	selected, checked := s.checkVisibleAgents(ctx, cfg, config.Grants{
		All:   true,
		Names: nil,
	})
	agents := make([]operator.Agent, 0, len(selected))
	for _, name := range selected {
		agent := cfg.Agents[name]
		agents = append(agents, operator.Agent{
			Name:         name,
			Description:  agent.Description,
			Backend:      agent.Backend,
			Driver:       cfg.Backends[agent.Backend].Driver,
			Model:        agent.Model,
			Tags:         agent.Tags,
			Availability: checked[agent.Backend],
		})
	}
	return agents
}

// CheckBackends includes even configured installations with no agent roles.
func (s *Service) CheckBackends(ctx context.Context) map[string]catalog.Availability {
	return s.check(ctx, s.active.Load().cfg.Backends)
}

// checkVisibleAgents returns sorted permitted role names and one probe outcome per selected installation.
func (s *Service) checkVisibleAgents(
	ctx context.Context,
	cfg *config.Config,
	allowed config.Grants,
) (names []string, outcomes map[string]catalog.Availability) {
	names = make([]string, 0, len(cfg.Agents))
	backends := make(map[string]config.Backend)
	for name := range cfg.Agents {
		role := cfg.Agents[name]
		if !allowed.Allows(name) {
			continue
		}
		names = append(names, name)
		backends[role.Backend] = cfg.Backends[role.Backend]
	}
	slices.Sort(names)
	return names, s.check(ctx, backends)
}

// check runs independent version probes concurrently and joins them before returning.
func (s *Service) check(ctx context.Context, backends map[string]config.Backend) map[string]catalog.Availability {
	checked := make(chan checkedBackend, len(backends))
	var running sync.WaitGroup
	for name, backend := range backends {
		running.Go(func() {
			checked <- checkedBackend{
				name:         name,
				availability: s.checkBackend(ctx, name, backend),
			}
		})
	}
	running.Wait()
	close(checked)
	result := make(map[string]catalog.Availability, len(backends))
	for item := range checked {
		result[item.name] = item.availability
	}
	return result
}

// checkedBackend associates an availability result with its configured instance.
type checkedBackend struct {
	// name is the configured backend instance name.
	name string
	// availability is the probe result for that backend.
	availability catalog.Availability
}

// checkBackend delegates one probe to the installation's driver.
func (s *Service) checkBackend(ctx context.Context, name string, backend config.Backend) catalog.Availability {
	checker, ok := s.checkers[backend.Driver]
	if !ok {
		err := fmt.Errorf("no availability checker for driver %q", backend.Driver)
		slog.LogAttrs(ctx, slog.LevelWarn, backendUnavailable,
			slog.String(logKeyBackend, name),
			slog.String(logKeyDriver, string(backend.Driver)),
			slog.Any(logKeyError, err),
		)
		return catalog.Availability{
			Failure:   err,
			Version:   "",
			HandlerID: "",
			Warning:   "",
		}
	}
	avail := checker.CheckAvailability(ctx, backend)
	switch {
	case avail.Failure != nil:
		attrs := []slog.Attr{
			slog.String(logKeyBackend, name),
			slog.String(logKeyDriver, string(backend.Driver)),
			slog.Any(logKeyError, avail.Failure),
		}
		if avail.Warning != "" {
			attrs = append(attrs, slog.String(logKeyWarning, avail.Warning))
		}
		slog.LogAttrs(ctx, slog.LevelWarn, backendUnavailable, attrs...)
	case avail.Warning != "":
		slog.LogAttrs(ctx, slog.LevelWarn, backendWarning,
			slog.String(logKeyBackend, name),
			slog.String(logKeyDriver, string(backend.Driver)),
			slog.String(logKeyVersion, avail.Version),
			slog.String(logKeyHandler, avail.HandlerID),
			slog.String(logKeyWarning, avail.Warning),
		)
	default:
		slog.LogAttrs(ctx, slog.LevelDebug, backendAvailable,
			slog.String(logKeyBackend, name),
			slog.String(logKeyDriver, string(backend.Driver)),
			slog.String(logKeyVersion, avail.Version),
			slog.String(logKeyHandler, avail.HandlerID),
		)
	}
	return avail
}

// Backends lists configured installations and their current availability.
func (s *Service) Backends(ctx context.Context) []textgenuc.CatalogBackend {
	configured := s.active.Load().cfg.Backends
	checked := s.check(ctx, configured)
	result := make([]textgenuc.CatalogBackend, 0, len(configured))
	for _, name := range slices.Sorted(maps.Keys(configured)) {
		availability := checked[name]
		diagnostic := mo.None[string]()
		if availability.Failure != nil {
			diagnostic = mo.Some(availability.Failure.Error())
		}
		result = append(result, textgenuc.CatalogBackend{
			Name:       name,
			Config:     configured[name],
			Available:  availability.Failure == nil,
			Diagnostic: diagnostic,
			Failure:    availability.Failure,
		})
	}
	return result
}

// LookupBackend returns one configured backend from the active snapshot without probing CLI availability.
func (s *Service) LookupBackend(name string) (config.Backend, bool) {
	backend, ok := s.active.Load().cfg.Backends[name]
	return backend, ok
}
