//go:build integration

package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alecthomas/chroma/v2/styles"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/tests/internal/harness"
)

// TestWatchCLIConfig verifies error causes and that help and other modes ignore the watch preference.
func TestWatchCLIConfig(t *testing.T) {
	t.Parallel()
	client, err := harness.ClientBinary(t, *harness.BuiltDaemon)()
	require.NoError(t, err)

	// Arrange private configuration paths and the real sibling launcher.
	dir := t.TempDir()
	invalid := filepath.Join(dir, "invalid.yaml")
	empty := filepath.Join(dir, "empty.yaml")
	missing := filepath.Join(dir, "missing.yaml")
	require.NoError(t, os.WriteFile(invalid, []byte("terminal_monitor: {theme: neon}\n"), 0o600))
	require.NoError(t, os.WriteFile(empty, []byte("terminal_monitor: {theme: ''}\n"), 0o600))
	launcher, err := harness.InstallWatchLauncher(dir, client.Path)
	require.NoError(t, err)
	invoke := func(t *testing.T, executable, path string, args ...string) (string, error) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), executable, args...)
		cmd.Dir = dir
		cmd.Env = append(append(cmd.Environ(), client.Env...), "SUBFLEET_CONFIG="+path, "GORACE=atexit_sleep_ms=0")
		out, runErr := cmd.CombinedOutput()
		return string(out), runErr
	}

	// Act and assert CLI help and flag parsing happen without opening the configured file.
	out, err := invoke(t, client.Path, missing, "watch", "--help")
	require.NoError(t, err)
	require.Contains(t, out, "--url")
	require.Contains(t, out, "--agent")
	require.Contains(t, out, "--list-themes")
	require.NotContains(t, out, "--theme")
	out, err = invoke(t, client.Path, missing, "watch", "--theme", "terminal")
	require.Error(t, err)
	require.Contains(t, out, "--theme")

	// Act and assert: theme discovery accepts one agent without loading the missing config.
	_, err = invoke(t, client.Path, missing, "watch", "--list-themes", "--agent", "orchestrator")
	require.NoError(t, err)

	// Act and assert: the same command rejects empty and repeated agent filters.
	for _, args := range [][]string{
		{"watch", "--list-themes", "--agent", ""},
		{"watch", "--list-themes", "--agent", "x", "--agent", "y"},
	} {
		_, err = invoke(t, client.Path, missing, args...)
		require.Error(t, err, "args: %q", args)
	}

	// Act and assert invoking subfleet without a command fails and directs the user to available commands.
	out, err = invoke(t, client.Path, missing)
	require.Error(t, err)
	require.Contains(t, out, "watch")

	// Act without a TTY, a usable config file, or a daemon address.
	out, err = invoke(t, launcher, missing, "--list-themes", "--url", ":unusable")
	// Assert discovery prints the whole canonical registry plus the monitor's additional schemes.
	require.NoError(t, err)
	expected := append(styles.Names(), "dark", "light", "pink", "terminal", "tokyo-night")
	slices.Sort(expected)
	require.Equal(t, expected, strings.Fields(out))

	// Act and assert ordinary invocations retain the original value or open failure in the diagnostic.
	t.Run("unknown", func(t *testing.T) {
		t.Parallel()
		out, err := invoke(t, client.Path, filepath.Base(invalid), "watch")
		require.Error(t, err)
		for _, part := range []string{invalid, "terminal_monitor.theme", "neon", "--list-themes"} {
			require.Contains(t, out, part)
		}
	})
	t.Run("empty name", func(t *testing.T) {
		t.Parallel()
		out, err := invoke(t, client.Path, empty, "watch")
		require.Error(t, err)
		require.Contains(t, out, "unsupported terminal_monitor.theme")
	})
	t.Run("missing", func(t *testing.T) {
		t.Parallel()
		out, err := invoke(t, client.Path, missing, "watch")
		require.Error(t, err)
		require.Contains(t, out, missing)
		require.Contains(t, out, "no such file or directory")
	})

	// Act and assert stdio keeps its own options and does not consult the watch preference.
	out, err = invoke(t, client.Path, invalid, "mcp", "--help")
	require.NoError(t, err)
	require.Contains(t, out, "-url")
	require.Contains(t, out, "http://127.0.0.1:7337")
	require.NotContains(t, out, "?agent=")
	require.NotContains(t, out, "?delegated=")
	require.NotContains(t, out, "-agent")
	require.NotContains(t, out, "-list-themes")
	require.NotContains(t, out, "-theme")
}
