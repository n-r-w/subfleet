//go:build integration

package launch

import (
	"encoding/json/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestExtensionInstallWritesManagedBridgeTimeout verifies the embedded Pi extension receives the configured deadline.
func TestExtensionInstallWritesManagedBridgeTimeout(t *testing.T) {
	t.Parallel()
	// Arrange a temporary bootstrap directory and minimal managed open parameters.
	dir := t.TempDir()
	ext := Extension{
		ID:           "session-1",
		Nonce:        "nonce-1",
		WakeCommand:  "wake-private",
		dir:          dir,
		instructions: "",
	}
	open := uc.ManagedOpen{
		DaemonURL:   "http://127.0.0.1:4312",
		Request:     uc.LaunchRequest{},
		Proof:       "",
		RetryProof:  nil,
		ListedTools: nil,
		Guidance:    "guidance",
	}

	// Act by installing the extension module and reading back its injected config header.
	require.NoError(t, ext.install(open, false))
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
