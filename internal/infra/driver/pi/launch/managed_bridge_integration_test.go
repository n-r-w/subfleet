//go:build integration

package launch

import (
	"encoding/json/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestExtensionInstallWritesManagedBridgeTimeout verifies the embedded Pi extension receives the configured deadline.
func TestExtensionInstallWritesManagedBridgeTimeout(t *testing.T) {
	t.Parallel()
	// Arrange a temporary bootstrap directory and minimal managed open parameters.
	dir := t.TempDir()
	ext := Extension{
		ID:          "session-1",
		Nonce:       "nonce-1",
		WakeCommand: "wake-private",
		dir:         dir,
	}
	open := uc.ManagedOpen{
		DaemonURL:      "http://127.0.0.1:4312",
		Request:        uc.LaunchRequest{},
		Proof:          "",
		RetryProof:     nil,
		ListedTools:    nil,
		Guidance:       uc.ComposeGuidance("role", "initial"),
		LaunchOverride: mo.None[chat.Selection](),
	}

	// Act by installing the extension module and reading back its injected config header.
	require.NoError(t, ext.install(Snapshot{}, open, false))
	initial, err := os.ReadFile(filepath.Join(dir, guidanceFile))
	require.NoError(t, err)
	require.Equal(t, "role\n\ninitial", string(initial))
	// Act on a new turn and assert the complete replacement.
	require.NoError(t, ext.Refresh(uc.ComposeGuidance("role", "live")))
	refreshed, err := os.ReadFile(filepath.Join(dir, guidanceFile))
	require.NoError(t, err)
	require.Equal(t, "role\n\nlive", string(refreshed))
	raw, err := os.ReadFile(filepath.Join(dir, extensionFile))
	require.NoError(t, err)
	header, _, found := strings.Cut(string(raw), "\n")
	require.True(t, found)
	payload := strings.TrimSuffix(strings.TrimPrefix(header, "const config = "), ";")
	var cfg struct {
		// Timeout is the injected per-call bridge deadline in seconds.
		Timeout float64 `json:"timeout"`
		// WakeCommand is the exact launch-private invocation name.
		WakeCommand string `json:"wakeCommand"`
	}
	require.NoError(t, json.Unmarshal([]byte(payload), &cfg))

	// Assert the extension config matches the driver's bridge deadline constant.
	require.InDelta(t, ManagedBridgeTimeout.Seconds(), cfg.Timeout, 0)
	require.Equal(t, ext.WakeCommand, cfg.WakeCommand)
	coordinator, err := os.ReadFile(filepath.Join(dir, coordinatorFile))
	require.NoError(t, err)
	require.Equal(t, coordinatorSource, string(coordinator))
}

// TestCoordinatorExports verifies the Node-visible namespace of the installed artifact.
func TestCoordinatorExports(t *testing.T) {
	t.Parallel()
	// Arrange the embedded artifact in an isolated directory and select the Node runtime.
	node, err := exec.LookPath("node")
	require.NoError(t, err)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, coordinatorFile), []byte(coordinatorSource), 0o600))

	// Act by importing the standalone module and inspecting its exports.
	const script = "import * as coordinator from './" + coordinatorFile + "'; " +
		"console.log(JSON.stringify(Object.keys(coordinator)));"
	cmd := exec.CommandContext(t.Context(), node, "--input-type=module", "--eval", script)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", out)
	var exports []string
	require.NoError(t, json.Unmarshal(out, &exports))

	// Assert the exact public names, independent of how the module declares them.
	require.ElementsMatch(t, []string{
		"RPC_BACKGROUND_COORDINATOR_CHANNEL",
		"RPC_BACKGROUND_COORDINATOR_VERSION",
		"getOrCreateRpcBackgroundCoordinator",
	}, exports)
}

// TestManagedDelegationNode exercises the production adapter and coordinator in an isolated runtime.
func TestManagedDelegationNode(t *testing.T) {
	t.Parallel()
	// Arrange a local Node runtime for the Pi extension's ESM.
	node, err := exec.LookPath("node")
	require.NoError(t, err)

	// Act by running the registration and wait scenarios.
	out, err := exec.CommandContext(t.Context(), node, "--test", "managed_delegation.test.mjs").CombinedOutput()

	// Assert the runtime interpreted the artifact without dependencies or a provider.
	require.NoError(t, err, "%s", out)
}
