//go:build integration

// Package harness owns test daemon lifecycles and private case state.
package harness

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/n-r-w/subfleet/internal/app"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
)

// Timeout bounds test-owned calls and shutdown.
const Timeout = 10 * time.Second

// configFile is the YAML entry point in each case directory.
const configFile = "subfleet.yaml"

// Daemon owns one case's private state and server lifecycle.
type Daemon struct {
	// dir is the physical case directory containing config and state.
	dir string
	// t registers cleanup callbacks and skips cases requiring a built binary.
	t *testing.T
	// binary is the optional absolute path to a built subfleet executable.
	binary string
	// baseURL is the active loopback HTTP URL of the running daemon.
	baseURL string
	// webURL is the active Workbench URL, which may use a separate listener.
	webURL string
	// environment replaces the inherited environment when a fixture needs an isolated home.
	environment []string
	// tmuxDir overrides TMUX_TMPDIR for the next built daemon launch.
	tmuxDir string
	// cancel initiates graceful shutdown of the active daemon run.
	cancel context.CancelFunc
	// force terminates a built daemon process with SIGKILL on crash or drain timeout.
	force context.CancelFunc
	// served receives the daemon's terminal error when Serve or the process exits.
	served chan error
	// unowned tracks a separate process group started to verify cleanup isolation.
	unowned *os.Process
	// shutdownAt records when explicit stop or crash began.
	shutdownAt time.Time
}

// New creates a daemon fixture without starting the server.
func New(t *testing.T, dir, binary string) *Daemon {
	return &Daemon{
		dir:         dir,
		t:           t,
		binary:      binary,
		baseURL:     "",
		webURL:      "",
		environment: nil,
		tmuxDir:     "",
		cancel:      nil,
		force:       nil,
		served:      nil,
		unowned:     nil,
		shutdownAt:  time.Time{},
	}
}

// SetEnvironment supplies an isolated environment to the built daemon only.
func (h *Daemon) SetEnvironment(environment []string) { h.environment = environment }

// Active reports whether the current daemon run still needs to drain.
func (h *Daemon) Active() bool { return h.served != nil }

// Endpoint returns the current loopback URL, or an empty string after the run drains.
func (h *Daemon) Endpoint() string {
	if !h.Active() {
		return ""
	}
	return h.baseURL
}

// WebEndpoint returns the active Workbench URL from daemon readiness.
func (h *Daemon) WebEndpoint() string {
	if !h.Active() {
		return ""
	}
	return h.webURL
}

// ShutdownAt returns when explicit shutdown started, or zero before shutdown.
func (h *Daemon) ShutdownAt() time.Time { return h.shutdownAt }

// WriteConfig writes YAML to the private daemon configuration file.
func WriteConfig(dir, config string) error {
	return os.WriteFile(filepath.Join(dir, configFile), []byte(config), 0o600)
}

// ConfigPath returns the case's private configuration path.
func (h *Daemon) ConfigPath() string { return filepath.Join(h.dir, configFile) }

// StateDir is the private SQLite directory used across all daemon runs for this case.
func (h *Daemon) StateDir() string { return filepath.Join(h.dir, "state") }

// LoadConfig loads the daemon configuration for the case directory.
func (h *Daemon) LoadConfig() (policy.Config, error) {
	return app.LoadConfig(h.ConfigPath())
}

// Start loads the case configuration and binds a real loopback listener.
func (h *Daemon) Start(ctx context.Context) (any, error) {
	return h.startWithPort(ctx, 0)
}

// StartSameAddress restarts the daemon on its previously assigned loopback port and private state directory.
func (h *Daemon) StartSameAddress(ctx context.Context) (any, error) {
	if h.baseURL == "" {
		return nil, errors.New("daemon must be started once before restarting on the same address")
	}
	parsed, err := url.Parse(h.baseURL)
	if err != nil {
		return nil, fmt.Errorf("parse previous daemon URL: %w", err)
	}
	endpoint, err := netip.ParseAddrPort(parsed.Host)
	if err != nil || !endpoint.Addr().IsLoopback() || endpoint.Port() == 0 || endpoint.Port() == 7337 {
		return nil, fmt.Errorf("previous daemon URL is not an isolated loopback port: %q", h.baseURL)
	}
	port := int(endpoint.Port())
	cfg, err := h.LoadConfig()
	if err != nil {
		return nil, err
	}
	if cfg.Port == 0 {
		if err = h.RewriteConfig("port: 0", fmt.Sprintf("port: %d", port)); err != nil {
			return nil, err
		}
	}
	return h.startWithPort(ctx, port)
}

// startWithPort validates the isolated listener port and state directory before starting the daemon.
func (h *Daemon) startWithPort(ctx context.Context, expectedPort int) (any, error) {
	h.shutdownAt = time.Time{}
	cfg, err := h.LoadConfig()
	if err != nil {
		return nil, err
	}
	if cfg.Port != expectedPort || cfg.StateDir != h.StateDir() {
		return nil, errors.New("fixture must use the expected isolated port and its private state directory")
	}
	if h.binary != "" {
		return struct{}{}, h.startBinary(ctx, h.binary)
	}
	daemon, err := app.New(ctx, cfg, h.LoadConfig, new(slog.LevelVar), "test")
	if err != nil {
		return nil, err
	}
	run, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- daemon.Serve(run); close(done) }()
	h.baseURL, h.cancel, h.served = "http://"+daemon.Addr(), cancel, done
	h.webURL = "http://" + daemon.WebAddr()
	return struct{}{}, nil
}

// Stop cancels the daemon and waits for shutdown before a case can restart it.
func (h *Daemon) Stop(ctx context.Context) (any, error) {
	h.shutdownAt = time.Now()
	limit, cancel := context.WithDeadline(ctx, h.shutdownAt.Add(Timeout))
	defer cancel()
	return nil, h.Drain(limit)
}

// Drain waits for the daemon without closing the SDK clients under observation.
func (h *Daemon) Drain(ctx context.Context) error {
	if h.served == nil {
		return nil
	}
	h.cancel()
	select {
	case err := <-h.served:
		h.served = nil
		return errors.Join(err, ctx.Err())
	case <-ctx.Done():
		cause := fmt.Errorf("daemon did not drain: %w", ctx.Err())
		if h.force != nil {
			h.force()
			exitErr := <-h.served
			h.served = nil
			return errors.Join(cause, exitErr)
		}
		return cause
	}
}
