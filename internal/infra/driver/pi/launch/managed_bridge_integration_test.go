//go:build integration

package launch

import (
	"encoding/json/v2"
	"os"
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
	}
	require.NoError(t, json.Unmarshal([]byte(payload), &cfg))

	// Assert the extension config matches the driver's bridge deadline constant.
	require.InDelta(t, ManagedBridgeTimeout.Seconds(), cfg.Timeout, 0)
}
