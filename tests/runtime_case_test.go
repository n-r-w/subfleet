//go:build integration

package tests

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/n-r-w/itestkit/v2/httpkit"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/tests/internal/fixtures/acp"
	"github.com/n-r-w/subfleet/tests/internal/fixtures/antigravity"
	"github.com/n-r-w/subfleet/tests/internal/fixtures/catalog"
	"github.com/n-r-w/subfleet/tests/internal/fixtures/codex"
	"github.com/n-r-w/subfleet/tests/internal/fixtures/pi"
	quotafixture "github.com/n-r-w/subfleet/tests/internal/fixtures/quota"
	"github.com/n-r-w/subfleet/tests/internal/harness"
	"github.com/n-r-w/subfleet/tests/internal/mcp"
	"github.com/n-r-w/subfleet/tests/internal/operator"
)

// fixtureConfigs contains configurations for test-owned executables.
//
//go:embed fixtures/*.yaml
var fixtureConfigs embed.FS

// piFixture is a test-owned Pi RPC peer, not a native CLI or model.
//
//go:embed fixtures/pi.sh
var piFixture []byte

// runtimeCase composes the isolated daemon, transports and fixtures for one case.
type runtimeCase struct {
	t           *testing.T
	dir         string
	daemon      *harness.Daemon
	clients     *mcp.Clients
	streams     *operator.Streams
	httpStreams *httpkit.SSEStreams
	catalog     *catalog.Fixture
	pi          *pi.Fixture
	codex       *codex.Fixture
	antigravity *antigravity.Fixture
	acp         *acp.Fixture
	quota       *quotafixture.Fixture
}

// newRuntimeCase prepares isolated paths and registers fallback cleanup.
func newRuntimeCase(t *testing.T, binary string) *runtimeCase {
	t.Helper()
	// The terminal peer verifies its physical working directory against this path.
	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err, "resolve private case directory")
	h := &runtimeCase{
		t:           t,
		dir:         dir,
		daemon:      harness.New(t, dir, binary),
		clients:     mcp.New(t),
		streams:     operator.NewStreams(),
		httpStreams: nil,
		catalog:     catalog.New(t, dir),
		pi:          pi.New(t, dir, binary != ""),
		codex:       codex.New(t, dir),
		antigravity: antigravity.New(t, dir),
		acp:         acp.New(dir),
		quota:       quotafixture.New(t, dir),
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), harness.Timeout)
		defer cancel()
		defer h.clients.Close()
		require.NoError(t, errors.Join(h.streams.Close(), h.daemon.Drain(ctx)))
	})
	// Register native stream cleanup last so it runs before daemon drain.
	h.httpStreams = httpkit.NewSSEStreams(t)
	return h
}

// HTTPBaseURL resolves the listener anew so presets follow daemon restarts.
func (h *runtimeCase) HTTPBaseURL() string { return h.daemon.Endpoint() }

// HTTPSSEStreams returns the case-owned connections used by native HTTP steps.
func (h *runtimeCase) HTTPSSEStreams() *httpkit.SSEStreams { return h.httpStreams }

// AcquireSQLDB makes the case database available to the native SQL steps.
func (h *runtimeCase) AcquireSQLDB(ctx context.Context) (*sql.DB, func() error, error) {
	return h.daemon.AcquireSQLDB(ctx)
}

// start keeps pending SDK calls attached to their own daemon run.
func start(ctx context.Context, h *runtimeCase, _ struct{}) (any, error) {
	if h.daemon.Active() || h.clients.HasPending() {
		return nil, errors.New("previous daemon run or MCP call is still active")
	}
	h.clients.Reset()
	return h.daemon.Start(ctx)
}

// restartSameAddress starts a replacement daemon on the previous address while keeping existing clients open.
func restartSameAddress(ctx context.Context, h *runtimeCase, _ struct{}) (any, error) {
	if h.daemon.Active() || h.clients.HasPending() {
		return nil, errors.New("previous daemon run or MCP call is still active")
	}
	return h.daemon.StartSameAddress(ctx)
}

// stop lets the daemon drain without closing client sessions under observation.
func stop(ctx context.Context, h *runtimeCase, _ struct{}) (any, error) {
	return h.daemon.Stop(ctx)
}

// joinMCP observes cancellation within the daemon's shutdown window.
func joinMCP(ctx context.Context, h *runtimeCase, in mcp.JoinRequest) (any, error) {
	return h.clients.Join(ctx, h.daemon.ShutdownAt(), in)
}

// openRawSSE starts a connection for assertions about raw SSE or HTTP framing.
func openRawSSE(ctx context.Context, h *runtimeCase, in operator.OpenRequest) (any, error) {
	return h.streams.Open(ctx, h.daemon.Endpoint(), in)
}

// probeSignal observes the private probe using the daemon's shutdown window.
func probeSignal(_ context.Context, h *runtimeCase, _ struct{}) (any, error) {
	return h.catalog.Signal(h.daemon.ShutdownAt())
}

// prepareRequest selects a test-owned external CLI fixture and supplies its daemon configuration.
type prepareRequest struct {
	Fixture string `json:"fixture"`
	YAML    string `json:"yaml"`
}

// prepare selects embedded configuration and installs any catalog peer it needs.
func prepare(_ context.Context, h *runtimeCase, in prepareRequest) (any, error) {
	dir := h.dir
	switch in.Fixture {
	case "":
		return nil, harness.WriteConfig(dir, in.YAML)
	case "catalog":
		if err := catalog.Install(dir); err != nil {
			return nil, err
		}
	case "blocking-probe":
		if err := h.catalog.InstallBlockingProbe(); err != nil {
			return nil, err
		}
	case "pi", "codex", "acp_generic", "acp_antigravity": // Driver-specific steps install the executable separately.
	default:
		return nil, fmt.Errorf("unknown external fixture %q", in.Fixture)
	}
	data, err := fixtureConfigs.ReadFile("fixtures/" + in.Fixture + ".yaml")
	if err != nil {
		return nil, err
	}
	return nil, harness.WriteConfig(dir, strings.ReplaceAll(string(data), "${fixture_dir}", dir))
}

// observeDelivery extracts credentials and workflow data from the peer's last task.
func observeDelivery(_ context.Context, _ *runtimeCase, in struct {
	CWD string `json:"cwd"`
},
) (any, error) {
	return harness.ObserveDelivery(in.CWD)
}

// managedCodexRequest configures the native peer and optional delegated test worker.
type managedCodexRequest struct {
	// WithWorker enables a Pi worker and a probe for the managed bridge binding.
	WithWorker bool `json:"with_worker"`
	// GateCatalog makes the native peer wait for an explicit discovery reply.
	GateCatalog bool `json:"gate_catalog"`
}

// prepareManagedCodex supplies the case-local app-server with the shared bridge executable.
func prepareManagedCodex(
	binary func() (harness.ClientExecutable, error),
) func(context.Context, *runtimeCase, managedCodexRequest) (any, error) {
	return func(_ context.Context, h *runtimeCase, in managedCodexRequest) (any, error) {
		client, err := binary()
		if err != nil {
			return nil, err
		}
		return h.codex.InstallManaged(client.Path, in.WithWorker, in.GateCatalog)
	}
}

// prepareQueuePeer installs the managed peer with the suite's shared bridge executable.
func prepareQueuePeer(
	binary func() (harness.ClientExecutable, error),
) func(context.Context, *runtimeCase, struct{}) (any, error) {
	return func(_ context.Context, h *runtimeCase, _ struct{}) (any, error) {
		client, err := binary()
		if err != nil {
			return nil, err
		}
		return pi.PrepareQueue(h.dir, client.Path)
	}
}

// prepareChatTitleFixture installs a managed Pi peer and a deterministic one-shot title generator CLI.
func prepareChatTitleFixture(
	binary func() (harness.ClientExecutable, error),
) func(context.Context, *runtimeCase, struct{}) (any, error) {
	return func(_ context.Context, h *runtimeCase, _ struct{}) (any, error) {
		client, err := binary()
		if err != nil {
			return nil, err
		}
		return pi.PrepareChatTitle(h.dir, client.Path)
	}
}

// observeChatTitleCLIRequest selects an optional isolated gate name when inspecting the title CLI fixture.
type observeChatTitleCLIRequest struct {
	// Gate identifies the per-scenario started marker file to inspect, or empty to check call count only.
	Gate string `json:"gate"`
}

// observeChatTitleCLI reads recorded invocation counts and gate markers written by the title CLI fixture.
func observeChatTitleCLI(_ context.Context, h *runtimeCase, req observeChatTitleCLIRequest) (any, error) {
	return pi.ObserveChatTitleCLI(h.dir, req.Gate)
}

// prepareManagedACPBridge supplies the suite's shared CLI bridge to the managed ACP peer.
func prepareManagedACPBridge(
	binary func() (harness.ClientExecutable, error),
) func(context.Context, *runtimeCase, struct{}) (any, error) {
	return func(_ context.Context, h *runtimeCase, _ struct{}) (any, error) {
		client, err := binary()
		if err != nil {
			return nil, err
		}
		const anchor = "      AGY_CLI_DISABLE_AUTO_UPDATE: 'false'"
		return nil, h.daemon.RewriteConfig(anchor, anchor+fmt.Sprintf("\n      MANAGED_CLIENT: %q", client.Path))
	}
}

// queueExtensions exposes the peer's extension selection for JSONC assertions.
func queueExtensions(_ context.Context, h *runtimeCase, _ struct{}) (any, error) {
	return pi.QueueExtensions(h.dir)
}

// queueTools exposes the peer's tool filter flags for JSONC assertions.
func queueTools(_ context.Context, h *runtimeCase, _ struct{}) (any, error) {
	return pi.QueueTools(h.dir)
}

// queueWrites exposes the native prompts for JSONC assertions.
func queueWrites(_ context.Context, h *runtimeCase, _ struct{}) (any, error) {
	return pi.QueueWrites(h.dir)
}

// observeQueueWriter checks the last Pi peer to receive a prompt in this case.
func observeQueueWriter(_ context.Context, h *runtimeCase, _ struct{}) (any, error) {
	return pi.ObserveQueueWriter(h.dir)
}

// preparePi supplies the embedded RPC script to the Pi fixture.
func preparePi(_ context.Context, h *runtimeCase, _ struct{}) (any, error) {
	return nil, h.pi.Install(piFixture)
}

// prepareAntigravity drains the daemon before the fixture releases its private tmux server.
func prepareAntigravity(ctx context.Context, h *runtimeCase, in antigravity.PrepareRequest) (any, error) {
	config, err := fixtureConfigs.ReadFile("fixtures/antigravity.yaml")
	if err != nil {
		return nil, err
	}
	return h.antigravity.Prepare(ctx, in, config, h.daemon.Drain)
}

// terminalDirectory changes only the next daemon process's inherited private socket directory.
func terminalDirectory(_ context.Context, h *runtimeCase, in struct {
	Relocated bool `json:"relocated"`
},
) (any, error) {
	dir := h.antigravity.TerminalDirectory(in.Relocated)
	if dir == "" {
		return nil, errors.New("no private terminal directory for this case")
	}
	h.daemon.SetTerminalDirectory(dir)
	return struct{}{}, nil
}
