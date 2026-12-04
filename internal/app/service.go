// Package app composes the daemon and manages its lifetime.
package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"time"

	httpcontroller "github.com/n-r-w/subfleet-go/internal/controller/http"
	mcpcontroller "github.com/n-r-w/subfleet-go/internal/controller/mcp"
	"github.com/n-r-w/subfleet-go/internal/domain/config"
	"github.com/n-r-w/subfleet-go/internal/domain/driver"
	"github.com/n-r-w/subfleet-go/internal/driver/codex"
	"github.com/n-r-w/subfleet-go/internal/driver/pi"
	"github.com/n-r-w/subfleet-go/internal/driver/tmux"
	"github.com/n-r-w/subfleet-go/internal/driver/tmux/antigravity"
	"github.com/n-r-w/subfleet-go/internal/repository/projectdir"
	repository "github.com/n-r-w/subfleet-go/internal/repository/session"
	"github.com/n-r-w/subfleet-go/internal/usecase/catalog"
	"github.com/n-r-w/subfleet-go/internal/usecase/operator"
	"github.com/n-r-w/subfleet-go/internal/usecase/session"
)

const (
	// listenerNetwork binds the known IPv4 loopback address.
	listenerNetwork = "tcp4"

	// shutdownTimeout bounds graceful HTTP shutdown before forced connection close.
	shutdownTimeout = 5 * time.Second

	// readTimeout bounds incomplete requests before the longer shutdown deadline.
	readTimeout = 2 * time.Second
)

// Service owns the listener, MCP server and SQLite state for one daemon run.
type Service struct {
	listener *net.TCPListener
	http     *httpcontroller.Service
	mcp      *mcpcontroller.Service
	repo     *repository.Service
	sessions *session.Service
}

// New initializes state and starts listening, ready for one call to Serve.
func New(ctx context.Context, cfg config.Config) (*Service, error) {
	const terminalLogDir = "tmux-logs"
	terminal, err := tmux.New(filepath.Join(cfg.StateDir, terminalLogDir), cfg.ServerDriverSettings[driver.TmuxSession],
		map[driver.ProfileKind]tmux.Profile{driver.Antigravity: antigravity.Profile{}})
	if err != nil {
		return nil, fmt.Errorf("configure terminal driver: %w", err)
	}
	repo, err := repository.New(ctx, cfg.StateDir)
	if err != nil {
		return nil, fmt.Errorf("initialize daemon state: %w", err)
	}
	addr := net.JoinHostPort(config.Loopback, strconv.Itoa(cfg.Port))
	listener, err := listen(ctx, addr)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("listen on %s: %w", addr, err), repo.Close())
	}
	piAdapter, codexAdapter := pi.New(), codex.New()
	agents := catalog.New(cfg, map[driver.Kind]catalog.AvailabilityChecker{
		driver.PiRPC: piAdapter, driver.CodexAppServer: codexAdapter, driver.TmuxSession: terminal,
	})
	dirs := projectdir.New()
	sessions := session.New(repo, dirs, agents, map[driver.Kind]session.Driver{
		driver.PiRPC: piAdapter, driver.CodexAppServer: codexAdapter, driver.TmuxSession: terminal,
	})
	if restoreErr := sessions.Restore(ctx); restoreErr != nil {
		return nil, errors.Join(fmt.Errorf("restore durable sessions: %w", restoreErr),
			listener.Close(), repo.Close())
	}
	controller := mcpcontroller.New(agents, sessions)
	inspection := operator.New(repo, sessions, dirs, agents)
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	return &Service{
		listener: listener,
		http:     httpcontroller.New(port, mcpcontroller.Path, controller, agents, inspection),
		mcp:      controller,
		repo:     repo,
		sessions: sessions,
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
	//nolint:exhaustruct_v5 // The remaining server settings use net/http defaults.
	server := &http.Server{
		Handler: s.http, ReadTimeout: readTimeout,
		BaseContext: func(net.Listener) context.Context { return admission },
	}
	served := make(chan error, 1)
	go func() { served <- server.Serve(s.listener) }()

	var serveErr error
	select {
	case <-ctx.Done():
	case serveErr = <-served:
		served = nil
	}
	s.sessions.BeginShutdown()
	s.mcp.BeginShutdown()
	cancelAdmission()
	closingSessions := make(chan error, 1)
	go func() { closingSessions <- s.mcp.CloseSessions() }()

	shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	shutdownErr := server.Shutdown(shutdown)
	if shutdownErr != nil {
		shutdownErr = errors.Join(shutdownErr, server.Close())
	}
	if served != nil {
		serveErr = <-served
	}
	if errors.Is(serveErr, http.ErrServerClosed) {
		serveErr = nil
	}

	sessionErr := errors.Join(<-closingSessions, s.mcp.CloseSessions())
	s.mcp.Drain()
	return errors.Join(serveErr, shutdownErr, sessionErr, s.sessions.Close(ctx), s.repo.Close())
}
