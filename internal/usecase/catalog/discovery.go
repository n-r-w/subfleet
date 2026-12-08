package catalog

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sync"

	"github.com/samber/mo"

	operator "github.com/n-r-w/subfleet/internal/controller/http"
	"github.com/n-r-w/subfleet/internal/controller/mcp"
	"github.com/n-r-w/subfleet/internal/domain/catalog"
	"github.com/n-r-w/subfleet/internal/domain/config"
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
func (s *Service) ListSubagents(ctx context.Context, boundCaller string) ([]mcp.Subagent, error) {
	cfg := s.active.Load()
	caller, ok := cfg.Callers.Policies[boundCaller]
	if !ok {
		return nil, fmt.Errorf("bound caller %q is no longer configured", boundCaller)
	}
	selected, checked := s.checkVisibleAgents(ctx, cfg, caller)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	available := make([]mcp.Subagent, 0, len(selected))
	for _, name := range selected {
		agent := cfg.Agents[name]
		if checked[agent.Backend].Failure == nil {
			available = append(available, mcp.Subagent{
				Name:        name,
				Description: agent.Description,
			})
		}
	}
	return available, nil
}

// ListAgents includes unavailable roles so the operator can diagnose failures.
func (s *Service) ListAgents(ctx context.Context, requested mo.Option[string]) (operator.AgentCatalog, error) {
	cfg := s.active.Load()
	caller := config.Caller{
		AllAgents:          true,
		AllowedAgents:      nil,
		CanViewAllSessions: false,
	}
	var resolved mo.Option[string]
	if label, ok := requested.Get(); ok {
		name, err := resolveInitialCaller(cfg.Callers, label)
		if err != nil {
			return operator.AgentCatalog{}, err
		}
		caller = cfg.Callers.Policies[name]
		resolved = mo.Some(name)
	}
	selected, checked := s.checkVisibleAgents(ctx, cfg, caller)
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
	return operator.AgentCatalog{
		Caller: resolved,
		Agents: agents,
	}, nil
}

// CheckBackends includes even configured installations with no agent roles.
func (s *Service) CheckBackends(ctx context.Context) map[string]catalog.Availability {
	return s.check(ctx, s.active.Load().Backends)
}

// checkVisibleAgents returns sorted permitted role names and one probe outcome per selected installation.
func (s *Service) checkVisibleAgents(
	ctx context.Context,
	cfg *config.Config,
	caller config.Caller,
) (names []string, outcomes map[string]catalog.Availability) {
	names = make([]string, 0, len(cfg.Agents))
	backends := make(map[string]config.Backend)
	for name := range cfg.Agents {
		if caller.Allows(name) {
			names = append(names, name)
			backend := cfg.Agents[name].Backend
			backends[backend] = cfg.Backends[backend]
		}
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
		slog.LogAttrs(ctx, slog.LevelWarn, backendUnavailable,
			slog.String(logKeyBackend, name),
			slog.String(logKeyDriver, string(backend.Driver)),
			slog.Any(logKeyError, avail.Failure),
		)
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
