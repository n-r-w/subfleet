//go:build integration

package codex

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/driver/codex/launch"
)

// TestRelativeCodexHome keeps backend discovery independent of the daemon's working directory.
func TestRelativeCodexHome(t *testing.T) {
	// Arrange opposite forwarding settings under the same relative home in two working directories.
	const (
		home    = "private-home"
		missing = "[mcp_servers.subfleet]\ncommand = 'subfleet'\n"
		allowed = missing + "env_vars = ['SUBFLEET_SESSION_ID']"
	)
	dirs := []string{t.TempDir(), t.TempDir()}
	for index, data := range []string{missing, allowed} {
		path := filepath.Join(dirs[index], home)
		require.NoError(t, os.Mkdir(path, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(path, "config.toml"), []byte(data), 0o600))
	}
	t.Setenv(launch.HomeEnv, home)
	for _, dir := range dirs {
		t.Chdir(dir)
		for _, env := range []map[string]string{nil, {launch.HomeEnv: home}} {
			// Act on both inherited and backend-provided relative values.
			warning := forwardingWarning(env)

			// Assert neither file is authoritative and no private value escapes.
			require.Contains(t, warning, "CODEX_HOME")
			require.Contains(t, warning, "codex_home")
			require.NotContains(t, warning, home)
			require.NotContains(t, warning, "SUBFLEET_SESSION_ID")
		}
	}
}
