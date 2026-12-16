package catalog

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sync"

	state "github.com/n-r-w/subfleet/internal/domain/session"

	operator "github.com/n-r-w/subfleet/internal/controller/http"
	"github.com/n-r-w/subfleet/internal/controller/mcp"
	"github.com/n-r-w/subfleet/internal/domain/catalog"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/usecase/hook"
	"github.com/n-r-w/subfleet/internal/usecase/orchestrator"
)

const (
	backendUnavailable = "backend unavailable"     // backendUnavailable logs a failed availability probe.
	backendWarning     = "backend version warning" // backendWarning logs an unverified CLI version warning.
	backendAvailable   = "backend available"       // backendAvailable logs a successful availability probe.
	logKeyBackend      = "backend"
	logKeyDriver       = "driver"
	logKeyVersion      = "version"
	logKeyHandler      = "handler"
	logKeyWarning      = "warning"
	logKeyError        = "error"
)

// ListSubagents probes only permitted roles and returns those currently available.
func (s *Service) ListSubagents(ctx context.Context, actor state.Identity) ([]mcp.Subagent, error) {
	cfg, names, err := s.availableSubagentNames(ctx, actor)
	if err != nil {
		return nil, err
	}
	available := make([]mcp.Subagent, 0, len(names))
	for _, name := range names {
		available = append(available, mcp.Subagent{
			Name:        name,
			Description: cfg.Agents[name].Description,
		})
	}
	return available, nil
}

// StartupCatalog resolves hook tool access, workflow catalog, and available subagents from one configuration snapshot.
func (s *Service) StartupCatalog(ctx context.Context, actor state.Identity) (hook.CatalogSnapshot, error) {
	cfg := s.active.Load()
	subagentsAccess, workflowsAccess := toolAccessFrom(cfg, actor)
	snapshot := hook.CatalogSnapshot{
		Access: hook.ToolAccess{
			Subagents: subagentsAccess,
			Workflows: workflowsAccess,
		},
		Workflows: cfg.Catalog(),
		Subagents: nil,
	}
	if !subagentsAccess {
		return snapshot, nil
	}
	names, err := s.availableSubagentNamesFrom(ctx, cfg, actor)
	if err != nil {
		return hook.CatalogSnapshot{}, err
	}
	available := make([]hook.Subagent, 0, len(names))
	for _, name := range names {
		available = append(available, hook.Subagent{
			Name:        name,
			Description: cfg.Agents[name].Description,
		})
	}
	snapshot.Subagents = available
	return snapshot, nil
}

// DiscoverSubagents probes permitted roles and returns orchestrator-facing summaries for those currently available.
func (s *Service) DiscoverSubagents(ctx context.Context, actor state.Identity) ([]orchestrator.Subagent, error) {
	cfg, names, err := s.availableSubagentNames(ctx, actor)
	if err != nil {
		return nil, err
	}
	available := make([]orchestrator.Subagent, 0, len(names))
	for _, name := range names {
		available = append(available, orchestrator.Subagent{
			Name:        name,
			Description: cfg.Agents[name].Description,
		})
	}
	return available, nil
}

// availableSubagentNames resolves the sorted names of permitted roles whose backends are currently available.
func (s *Service) availableSubagentNames(ctx context.Context, actor state.Identity) (*config.Config, []string, error) {
	cfg := s.active.Load()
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
	actor state.Identity,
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
	cfg := s.active.Load()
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
	return s.check(ctx, s.active.Load().Backends)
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
	name         string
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
