//go:build integration

package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestConfigCLI checks offline validation, path precedence, and persisted Pi setup.
func TestConfigCLI(t *testing.T) {
	t.Parallel()
	// Arrange an isolated home and a backend that cannot be launched.
	bin, err := clientBinary(t.Context())
	require.NoError(t, err)
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	state := filepath.Join(dir, "local state")
	require.NoError(
		t,
		os.WriteFile(
			path,
			[]byte("server: {port: 8345, state_dir: local state}\nbackends: {local: {type: pi, bin: unavailable}}"),
			0o600,
		),
	)
	bad := filepath.Join(dir, "bad.yaml")
	require.NoError(t, os.WriteFile(bad, []byte("memories: {}"), 0o600))
	run := func(args ...string) (string, error) {
		cmd := exec.CommandContext(t.Context(), bin.Path, args...)
		cmd.Env = append(os.Environ(), bin.Env...)
		cmd.Env = append(cmd.Env, "HOME="+dir, "SUBFLEET_CONFIG="+bad, "GORACE=atexit_sleep_ms=0")
		data, runErr := cmd.CombinedOutput()
		return string(data), runErr
	}
	// Act and assert explicit validation does not create server state.
	out, err := run("validate", "-c", path)
	require.NoError(t, err, out)
	require.Contains(t, out, path)
	require.NoDirExists(t, state)
	// Act and assert an invalid environment-selected file fails with its offending key.
	out, err = run("validate")
	require.Error(t, err)
	require.Contains(t, out, "memories")
	// Act and assert both persisted registrations target the configured daemon.
	out, err = run("setup", "pi", "--config", path, "--config-dir", dir)
	require.NoError(t, err, out)
	for _, file := range []string{"mcp.json", "extensions/subfleet.ts"} {
		data, readErr := os.ReadFile(filepath.Join(dir, file))
		require.NoError(t, readErr)
		require.Contains(t, string(data), "http://127.0.0.1:8345")
		if file != "mcp.json" {
			require.Contains(t, string(data), state)
		}
	}
}
