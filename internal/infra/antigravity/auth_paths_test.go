//go:build !integration

package antigravity

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestProtectedEnvAndFlagRoots scopes XDG settings and handles both flag forms.
func TestProtectedEnvAndFlagRoots(t *testing.T) {
	t.Parallel()
	// Arrange synthetic overrides with unrelated configuration paths.
	env := map[string]string{"GEMINI_CLI_HOME": "~/custom", "XDG_CONFIG_HOME": "/cfg", "XDG_DATA_HOME": "/data"}
	// Act on both argument forms and a missing argument.
	roots := ProtectedEnvAndFlagRoots(env, []string{"--gemini-dir", "~/one", "--gemini-dir=/two", "--gemini-dir"})
	// Assert only application-specific XDG roots are denied.
	require.ElementsMatch(t, []string{
		"~/custom", "~/one", "/two", "/cfg/antigravity", "/cfg/Antigravity",
		"/data/antigravity", "/data/Antigravity",
	}, roots)
}

// TestAuthPathDenier checks lexical aliases and reloadable roots without probing any provider paths.
func TestAuthPathDenier(t *testing.T) {
	t.Parallel()
	// Arrange a synthetic home alias and overlapping dynamic roots.
	roots := []string{"~/.gemini/antigravity-cli", "~/custom", "relative", ""}
	deny := authPathDenier("/home/user", "/real/user", "linux", []string{"~/env"}, func() []string { return roots })
	// Act and assert unrecognized descendants, including future names, are closed by default.
	for _, path := range []string{
		"/home/user/.gemini", "/real/user/.gemini/arbitrary",
		"/home/user/.gemini/antigravity-cli/unknown", "/home/user/.gemini/config/agents/a.yaml",
		"/home/user/.gemini/config/agents/nested/a.md", "/home/user/.gemini/brain/../private",
		"/home/user/.config/Antigravity/x", "/home/user/.config/antigravity/x",
		"/real/user/Library/Application Support/Antigravity/x", "/real/user/env/x", "/home/user/custom/x",
	} {
		require.True(t, deny(path), path)
	}
	// Act and assert reports and known config artifacts remain available.
	for _, path := range []string{
		"/home/user/.config/orca/report.md", "/home/user/.gemini-other/x",
		"/home/user/.gemini/brain/report.md", "/real/user/.gemini/antigravity/brain/report.md",
		"/home/user/.gemini/antigravity-cli/config/agents/a.md",
		"/home/user/.gemini/antigravity-cli/brain/sub/report.md", "/home/user/.gemini/config/agents/a.md",
		"/home/user/.gemini/config/mcp_config.json", "/home/user/.gemini/config/hooks.json", "/relative/file",
	} {
		require.False(t, deny(path), path)
	}
	// Act after publishing a replacement installation.
	roots = []string{"/new"}
	// Assert a live denier sees the active snapshot.
	require.True(t, deny("/new/x"))
	require.False(t, deny("/home/user/custom/x"))
}

// TestDarwinPaths normalizes macOS path aliases and case on roots and candidates.
func TestDarwinPaths(t *testing.T) {
	t.Parallel()
	// Arrange synthetic aliases only.
	deny := authPathDenier("/Users/Dev", "/Users/Dev", "darwin", []string{"/tmp/App", "/private/var/Custom"}, nil)
	// Act and assert canonical and alternate spellings have the same policy.
	require.True(t, deny("/private/tmp/app/x"))
	require.True(t, deny("/VAR/custom/x"))
	require.True(t, deny("/users/dev/.GEMINI/x"))
	require.False(t, deny("/VAR/custom/BRAIN/report.md"))
	require.False(t, deny("/tmp2/App/x"))
}
