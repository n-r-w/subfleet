// Package daemon owns the lifecycle of the runtime configuration.
package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"

	httpcontroller "github.com/n-r-w/subfleet/internal/controller/http"
	webcontroller "github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
)

// Service owns serialized reloads and tracks their use of daemon resources through shutdown.
type Service struct {
	load         ConfigLoader
	catalog      CatalogLifecycle
	memory       MemoryConfigSync
	workspace    WorkspaceChangeNotifier
	quota        QuotaConfigSync
	autoArchive  AutoArchiveConfigSync
	session      SessionLifecycle
	managed      map[driver.Kind]ManagedAgentManager
	level        *slog.LevelVar
	toolsChanged func()
	// fixed retains startup-only settings that reloads must preserve.
	fixed startupSettings

	// serial ensures only one reload executes load, apply, and sweep at a time.
	serial sync.Mutex
	// admit guards closing and reloads wait-group registration.
	admit sync.Mutex
	// closing rejects new reload requests once shutdown begins.
	closing bool
	// reloads tracks admitted reload operations that must finish before session drain.
	reloads sync.WaitGroup
}

var (
	_ httpcontroller.ReloadUsecase = (*Service)(nil)
	_ webcontroller.ReloadUsecase  = (*Service)(nil)
)

// startupSettings are bound to resources the daemon does not recreate on reload.
type startupSettings struct {
	// port, logSize, and logArchives store immutable HTTP port and log rotation limits.
	port, logSize, logArchives int
	// web stores the immutable web listener binding.
	web config.WebConfig
	// stateDir stores the immutable daemon state directory path.
	stateDir string
	// worktreesDir stores the immutable managed worktree storage root.
	worktreesDir string
}

// New prepares the initial configuration before the caller starts serving requests.
func New(
	ctx context.Context,
	initial config.Config,
	load ConfigLoader,
	catalog CatalogLifecycle,
	session SessionLifecycle,
	managed map[driver.Kind]ManagedAgentManager,
	level *slog.LevelVar,
	toolsChanged func(),
	memory MemoryConfigSync,
	workspace WorkspaceChangeNotifier,
	quota QuotaConfigSync,
	autoArchive AutoArchiveConfigSync,
) (*Service, error) {
	s := &Service{
		load:         load,
		catalog:      catalog,
		memory:       memory,
		workspace:    workspace,
		quota:        quota,
		autoArchive:  autoArchive,
		session:      session,
		managed:      managed,
		level:        level,
		toolsChanged: toolsChanged,
		fixed: startupSettings{
			port:         initial.Port,
			web:          initial.Web,
			logSize:      initial.LogMaxSizeMiB,
			logArchives:  initial.LogMaxArchives,
			stateDir:     initial.StateDir,
			worktreesDir: initial.WorktreesDir,
		},
		serial:  sync.Mutex{},
		admit:   sync.Mutex{},
		closing: false,
		reloads: sync.WaitGroup{},
	}
	if _, err := s.apply(ctx, &initial, false); err != nil {
		return nil, err
	}
	return s, nil
}

// Reload admits one complete update and keeps it alive if the connection closes during shutdown.
func (s *Service) Reload(ctx context.Context) (warning, err error) {
	s.admit.Lock()
	if s.closing {
		s.admit.Unlock()
		return nil, config.ErrReloadClosed
	}
	s.reloads.Add(1)
	s.admit.Unlock()
	defer s.reloads.Done()

	ctx = context.WithoutCancel(ctx)
	s.serial.Lock()
	defer s.serial.Unlock()
	const (
		configReloaded = "configuration reloaded"
		reloadFailed   = "configuration reload failed"
		cleanupWarning = "Configuration applied but managed definitions could not be pruned"
	)
	cfg, err := s.load()
	if err != nil {
		slog.ErrorContext(ctx, reloadFailed, "error", err)
		return nil, err
	}
	cfg.Port, cfg.Web, cfg.StateDir = s.fixed.port, s.fixed.web, s.fixed.stateDir
	cfg.LogMaxSizeMiB, cfg.LogMaxArchives = s.fixed.logSize, s.fixed.logArchives
	cfg.WorktreesDir = s.fixed.worktreesDir
	memoryChanged, applyErr := s.apply(ctx, &cfg, true)
	if applyErr != nil {
		slog.ErrorContext(ctx, reloadFailed, "error", applyErr)
		return nil, applyErr
	}
	s.toolsChanged()
	if memoryChanged && s.workspace != nil {
		s.workspace.NotifyWorkspaceChanged()
	}
	slog.InfoContext(
		ctx,
		configReloaded,
		"log_level", cfg.LogLevel,
		"backends", len(cfg.Backends),
		"agents", len(cfg.Agents),
	)

	// The sweep combines the active config with selected and durable references.
	var warnings []error
	for _, kind := range slices.Sorted(maps.Keys(s.managed)) {
		manager := s.managed[kind]
		if sweepErr := s.session.SweepManagedAgents(
			ctx,
			kind,
			func(ctx context.Context, retained []driver.AgentReference) error {
				return manager.Prune(ctx, cfg, retained)
			},
		); sweepErr != nil {
			warnings = append(warnings, sweepErr)
		}
	}
	warning = errors.Join(warnings...)
	if warning != nil {
		slog.WarnContext(ctx, cleanupWarning, "error", warning)
	}
	return warning, nil
}

// apply materializes and publishes the candidate, reporting whether memory settings changed.
func (s *Service) apply(ctx context.Context, cfg *config.Config, notifyReload bool) (bool, error) {
	var level slog.Level
	if err := level.UnmarshalText([]byte(cfg.LogLevel)); err != nil {
		return false, fmt.Errorf("decode server.log_level: %w", err)
	}
	var definitions, orchestrators map[string]string
	for _, kind := range slices.Sorted(maps.Keys(s.managed)) {
		defs, err := s.managed[kind].Materialize(ctx, *cfg)
		if err != nil {
			return false, err
		}
		if len(defs.Agents) > 0 {
			if definitions == nil {
				definitions = make(map[string]string, len(defs.Agents))
			}
			maps.Copy(definitions, defs.Agents)
		}
		if len(defs.Orchestrators) > 0 {
			if orchestrators == nil {
				orchestrators = make(map[string]string, len(defs.Orchestrators))
			}
			maps.Copy(orchestrators, defs.Orchestrators)
		}
	}
	cfg.ManagedAgents = definitions
	cfg.ManagedOrchestratorAgents = orchestrators
	if s.session != nil {
		if err := s.session.ReconcileOrchestrators(ctx, *cfg); err != nil {
			return false, err
		}
	}
	s.level.Set(level)
	s.catalog.Publish(*cfg)
	if notifyReload && s.quota != nil {
		s.quota.ApplyConfig(*cfg)
	}
	if s.autoArchive != nil {
		s.autoArchive.ApplyAutoArchiveConfig(cfg.AutoArchiveAfterDays)
	}
	if s.memory != nil {
		return s.memory.ApplyConfig(cfg.Memory), nil
	}
	return false, nil
}

// CloseReloadAdmission rejects new reloads without stopping execution needed by admitted drains.
func (s *Service) CloseReloadAdmission() {
	s.admit.Lock()
	s.closing = true
	s.admit.Unlock()
}

// BeginShutdown closes reload admission before asking the session manager to stop accepting work.
func (s *Service) BeginShutdown() {
	s.CloseReloadAdmission()
	s.session.BeginShutdown()
}

// Close waits for admitted reloads before draining the session manager.
func (s *Service) Close(ctx context.Context) error {
	s.reloads.Wait()
	return s.session.Close(ctx)
}
