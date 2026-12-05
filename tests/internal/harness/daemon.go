//go:build integration

// Package harness owns test daemon lifecycles and private case state.
package harness

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/n-r-w/subfleet-go/internal/app"
	policy "github.com/n-r-w/subfleet-go/internal/domain/config"
)

// Timeout bounds test-owned calls and shutdown.
const Timeout = 3 * time.Second

// configFile is the YAML entry point in each case directory.
const configFile = "subfleet.yaml"

// Daemon owns one case's private state and server lifecycle.
type Daemon struct {
	dir        string
	t          *testing.T
	binary     string
	baseURL    string
	tmuxDir    string
	cancel     context.CancelFunc
	force      context.CancelFunc
	served     chan error
	unowned    *os.Process
	shutdownAt time.Time
}

// New creates a daemon fixture without starting the server.
func New(t *testing.T, dir, binary string) *Daemon {
	return &Daemon{
		dir:        dir,
		t:          t,
		binary:     binary,
		baseURL:    "",
		tmuxDir:    "",
		cancel:     nil,
		force:      nil,
		served:     nil,
		unowned:    nil,
		shutdownAt: time.Time{},
	}
}

// Active reports whether the current daemon run still needs to drain.
func (h *Daemon) Active() bool { return h.served != nil }

// Endpoint returns the current loopback URL, or an empty string after the run drains.
func (h *Daemon) Endpoint() string {
	if !h.Active() {
		return ""
	}
	return h.baseURL
}

// ShutdownAt returns when explicit shutdown started, or zero before shutdown.
func (h *Daemon) ShutdownAt() time.Time { return h.shutdownAt }

// WriteConfig writes YAML to the private daemon configuration file.
func WriteConfig(dir, config string) error {
	return os.WriteFile(filepath.Join(dir, configFile), []byte(config), 0o600)
}

// ConfigPath returns the case's private configuration path.
func (h *Daemon) ConfigPath() string { return filepath.Join(h.dir, configFile) }

// LoadConfig loads the daemon configuration for the case directory.
func (h *Daemon) LoadConfig() (policy.Config, error) {
	return app.LoadConfig(h.ConfigPath())
}

// Start loads the case configuration and binds a real loopback listener.
func (h *Daemon) Start(ctx context.Context) (any, error) {
	h.shutdownAt = time.Time{}
	cfg, err := h.LoadConfig()
	if err != nil {
		return nil, err
	}
	if cfg.Port != 0 || cfg.StateDir != filepath.Join(h.dir, "state") {
		return nil, errors.New("fixture must use an ephemeral port and its private state directory")
	}
	if h.binary != "" {
		return struct{}{}, h.startBinary(ctx, h.binary)
	}
	daemon, err := app.New(ctx, cfg, h.LoadConfig, new(slog.LevelVar))
	if err != nil {
		return nil, err
	}
	run, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- daemon.Serve(run); close(done) }()
	h.baseURL, h.cancel, h.served = "http://"+daemon.Addr(), cancel, done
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
