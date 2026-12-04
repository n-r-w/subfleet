//go:build integration

package tests

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/n-r-w/subfleet-go/internal/app"
)

// fixtureTimeout bounds test-owned calls and shutdown.
const fixtureTimeout = 3 * time.Second

// configFile is the YAML entry point in each case directory.
const configFile = "subfleet.yaml"

// harness owns the state and public connections of one case.
type harness struct {
	dir, baseURL string
	cancel       context.CancelFunc
	force        context.CancelFunc
	served       chan error
	clients      map[string]*mcp.ClientSession
	progress     map[string]chan mcp.ProgressNotificationParams
	pending      map[string]<-chan callResult
	t            *testing.T
	probe        *probePipe
	unowned      *os.Process
	shutdownAt   time.Time
}

// start loads the case configuration and binds a real loopback listener.
func start(ctx context.Context, h *harness, _ struct{}) (any, error) {
	if h.served != nil || len(h.pending) != 0 {
		return nil, errors.New("previous daemon run or MCP call is still active")
	}
	h.closeClients()
	h.shutdownAt = time.Time{}
	cfg, err := app.LoadConfig(filepath.Join(h.dir, configFile))
	if err != nil {
		return nil, err
	}
	if cfg.Port != 0 || cfg.StateDir != filepath.Join(h.dir, "state") {
		return nil, errors.New("fixture must use an ephemeral port and its private state directory")
	}
	h.clients = make(map[string]*mcp.ClientSession)
	h.progress = make(map[string]chan mcp.ProgressNotificationParams)
	if *builtDaemon != "" {
		return struct{}{}, h.startBinary(ctx, *builtDaemon)
	}
	daemon, err := app.New(ctx, cfg)
	if err != nil {
		return nil, err
	}
	run, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- daemon.Serve(run); close(done) }()
	h.baseURL, h.cancel, h.served = "http://"+daemon.Addr(), cancel, done
	return struct{}{}, nil
}

// stop cancels the daemon and waits for shutdown before a case can restart it.
func stop(ctx context.Context, h *harness, _ struct{}) (any, error) {
	h.shutdownAt = time.Now()
	limit, cancel := context.WithDeadline(ctx, h.shutdownAt.Add(fixtureTimeout))
	defer cancel()
	return nil, h.drain(limit)
}

// drain waits for the daemon without closing the SDK clients under observation.
func (h *harness) drain(ctx context.Context) error {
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

// closeClients releases SDK sessions after observation or before starting another run.
func (h *harness) closeClients() {
	for _, client := range h.clients {
		_ = client.Close()
	}
	h.clients = nil
}

// prepareRequest selects a test-owned external CLI fixture and supplies its daemon configuration.
type prepareRequest struct {
	Fixture string `json:"fixture"`
	YAML    string `json:"yaml"`
}

// fixtureConfigs contains configurations for test-owned executables.
//
//go:embed fixtures/*.yaml
var fixtureConfigs embed.FS

// prepare writes the case's configuration alongside its external fixtures.
func prepare(_ context.Context, h *harness, in prepareRequest) (any, error) {
	switch in.Fixture {
	case "":
		return nil, os.WriteFile(filepath.Join(h.dir, configFile), []byte(in.YAML), 0o600)
	case "catalog":
		if err := setupCatalog(h.dir); err != nil {
			return nil, err
		}
	case "blocking-probe":
		if err := setupBlockedProbe(h); err != nil {
			return nil, err
		}
	case "pi", "codex": // Driver-specific steps install the executable separately.
	default:
		return nil, fmt.Errorf("unknown external fixture %q", in.Fixture)
	}
	data, err := fixtureConfigs.ReadFile("fixtures/" + in.Fixture + ".yaml")
	if err != nil {
		return nil, err
	}
	config := strings.ReplaceAll(string(data), "${fixture_dir}", h.dir)
	return nil, os.WriteFile(filepath.Join(h.dir, configFile), []byte(config), 0o600)
}
