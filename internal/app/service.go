// Package app composes the daemon and manages its lifetime.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"time"

	httpcontroller "github.com/n-r-w/subfleet/internal/controller/http"
	mcpcontroller "github.com/n-r-w/subfleet/internal/controller/mcp"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi"
	"github.com/n-r-w/subfleet/internal/infra/driver/tmux"
	"github.com/n-r-w/subfleet/internal/infra/mcpwire"
	"github.com/n-r-w/subfleet/internal/infra/projectdir"
	repository "github.com/n-r-w/subfleet/internal/repository/session"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	runstore "github.com/n-r-w/subfleet/internal/repository/workflow"
	"github.com/n-r-w/subfleet/internal/usecase/catalog"
	"github.com/n-r-w/subfleet/internal/usecase/daemon"
	"github.com/n-r-w/subfleet/internal/usecase/hook"
	mcpuc "github.com/n-r-w/subfleet/internal/usecase/mcp"
	"github.com/n-r-w/subfleet/internal/usecase/operator"
	"github.com/n-r-w/subfleet/internal/usecase/orchestrator"
	"github.com/n-r-w/subfleet/internal/usecase/session"
	"github.com/n-r-w/subfleet/internal/usecase/status"
	"github.com/n-r-w/subfleet/internal/usecase/workflow"
)

const (
	// listenerNetwork binds the known IPv4 loopback address.
	listenerNetwork = "tcp4"

	// shutdownTimeout bounds graceful HTTP shutdown before forced connection close.
	shutdownTimeout = 5 * time.Second

	// readTimeout bounds incomplete requests before the longer shutdown deadline.
	readTimeout = 2 * time.Second

	// reloadReplyTimeout bounds the time a reload can spend writing its completed response.
	reloadReplyTimeout = 2 * time.Second

	// daemonShuttingDown logs the start of graceful daemon shutdown.
	daemonShuttingDown = "subfleet shutting down"
	// daemonStopped logs completion of daemon shutdown and resource cleanup.
	daemonStopped = "subfleet stopped"
)

// Service owns the listener, MCP server and SQLite state for one daemon run.
type Service struct {
	listener *net.TCPListener
	http     *httpcontroller.Service
	mcp      *mcpcontroller.Service
	db       *sqlite.Service
	daemon   *daemon.Service
}

// New initializes state and starts listening, ready for one call to Serve.
func New(
	ctx context.Context,
	cfg config.Config,
	load daemon.ConfigLoader,
	level *slog.LevelVar,
	appVersion string,
) (*Service, error) {
	const (
		terminalLogDir = "tmux-logs"
		acpLogDir      = "acp-logs"
	)
	terminal := tmux.New(terminalProfiles(filepath.Join(cfg.StateDir, terminalLogDir)))
	acpDriver := acp.New(acpProfiles(filepath.Join(cfg.StateDir, acpLogDir)), appVersion)
	db, err := sqlite.New(ctx, cfg.StateDir)
	if err != nil {
		return nil, fmt.Errorf("initialize daemon state: %w", err)
	}
	addr := net.JoinHostPort(config.Loopback, strconv.Itoa(cfg.Port))
	listener, err := listen(ctx, addr)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("listen on %s: %w", addr, err), db.Close())
	}
	if sweepErr := acpDriver.SweepStaleArtifacts(ctx); sweepErr != nil {
		return nil, errors.Join(fmt.Errorf("clean stale ACP artifacts: %w", sweepErr), listener.Close(), db.Close())
	}
	piAdapter, codexAdapter := pi.New(), codex.New(appVersion)
	agents := catalog.New(cfg, map[driver.Kind]catalog.AvailabilityChecker{
		driver.PiRPC: piAdapter, driver.CodexAppServer: codexAdapter,
		driver.TmuxSession: terminal, driver.ACP: acpDriver,
	})
	dirs := projectdir.New()
	runs := runstore.New(db)
	repo := repository.New(db, runs)
	workflows := workflow.New(runs, dirs, agents, workflow.ActivationText{
		Activation: mcpcontroller.FormatActivation,
		FollowUp:   mcpcontroller.FormatFollowUp,
	})
	sessions := session.New(repo, dirs, agents, workflows, map[driver.Kind]session.Driver{
		driver.PiRPC: piAdapter, driver.CodexAppServer: codexAdapter,
		driver.TmuxSession: terminal, driver.ACP: acpDriver,
	})
	workflows.ObserveSessionEvents(sessions.RecordWorkflowEvent)
	inspection := operator.New(repo, sessions, dirs, workflows, runs, map[driver.Kind]operator.LaunchReader{
		driver.PiRPC: pi.SavedSelections, driver.CodexAppServer: codex.SavedSelections,
		driver.TmuxSession: terminal.SavedSelections, driver.ACP: acpDriver.SavedSelections,
	})
	lifecycle, err := daemon.New(ctx, cfg, load, agents, sessions,
		map[driver.Kind]daemon.ManagedAgentManager{
			driver.TmuxSession: terminal,
			driver.ACP:         acpDriver,
		}, level)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("prepare startup configuration: %w", err), listener.Close(), db.Close())
	}
	if restoreErr := sessions.Restore(ctx); restoreErr != nil {
		return nil, errors.Join(fmt.Errorf("restore durable sessions: %w", restoreErr),
			listener.Close(), db.Close())
	}
	orchestrators := orchestrator.New(repo, dirs, sessions, time.Now)
	statuses := status.New(repo, sessions, time.Now)
	mcpUsecase := mcpuc.New(agents, orchestrators, statuses, sessions, workflows)
	controller := mcpcontroller.New(mcpUsecase, appVersion)
	hooks := hook.New(agents, orchestrators, statuses, workflows)
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	return &Service{
		listener: listener,
		http:     httpcontroller.New(port, mcpwire.Path, controller, agents, inspection, lifecycle, hooks),
		mcp:      controller,
		db:       db,
		daemon:   lifecycle,
	}, nil
}

// listen binds the daemon's TCP listener using the startup context.
func listen(ctx context.Context, addr string) (*net.TCPListener, error) {
	var cfg net.ListenConfig
	listener, err := cfg.Listen(ctx, listenerNetwork, addr)
	if err != nil {
		return nil, err
	}
	return listener.(*net.TCPListener), nil
}

// Addr returns the actual listener authority, including its assigned port.
func (s *Service) Addr() string {
	return s.listener.Addr().String()
}

// Serve handles requests until cancellation or a listener failure, then drains before closing storage.
func (s *Service) Serve(ctx context.Context) error {
	admission, cancelAdmission := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelAdmission()
	transport := newHTTPRuntime(admission, s.http, reloadReplyTimeout)
	served := make(chan error, 1)
	go func() { served <- transport.server.Serve(s.listener) }()

	var serveErr error
	select {
	case <-ctx.Done():
	case serveErr = <-served:
		served = nil
	}
	shutdownCtx := context.WithoutCancel(ctx)
	if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
		slog.WarnContext(shutdownCtx, daemonShuttingDown, "error", serveErr)
	} else {
		slog.InfoContext(shutdownCtx, daemonShuttingDown)
	}
	s.daemon.BeginShutdown()
	s.mcp.BeginShutdown()
	cancelAdmission()
	closingSessions := make(chan error, 1)
	go func() { closingSessions <- s.mcp.CloseSessions() }()

	shutdownErr := transport.shutdown(ctx, shutdownTimeout)
	if served != nil {
		serveErr = <-served
	}
	if errors.Is(serveErr, http.ErrServerClosed) {
		serveErr = nil
	}

	sessionErr := errors.Join(<-closingSessions, s.mcp.CloseSessions())
	s.mcp.Drain()
	finalErr := errors.Join(serveErr, shutdownErr, sessionErr, s.daemon.Close(ctx), s.db.Close())
	if finalErr != nil {
		slog.WarnContext(shutdownCtx, daemonStopped, "error", finalErr)
	} else {
		slog.InfoContext(shutdownCtx, daemonStopped)
	}
	return finalErr
}
