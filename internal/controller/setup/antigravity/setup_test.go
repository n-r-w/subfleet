//go:build !integration

package antigravity

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestBuildMCPServerAndHookEntries verifies the 10 eager working tools, --managed-by-hooks flags, and hook commands.
func TestBuildMCPServerAndHookEntries(t *testing.T) {
	t.Parallel()

	// Arrange & Act: build MCP entry and hook group for paths with and without spaces.
	mcpEntry := buildMCPServerEntry("/usr/local/bin/subfleet")
	hooksPlain := buildHookGroupEntry("/usr/local/bin/subfleet")
	hooksSpaced := buildHookGroupEntry("/opt/my tools/subfleet")

	// Assert MCP server entry has exact command, --managed-by-hooks arg, timeout, and 10 working tools.
	require.Equal(t, "/usr/local/bin/subfleet", mcpEntry.Command)
	require.Equal(t, []string{"mcp", "--managed-by-hooks"}, mcpEntry.Args)
	require.Equal(t, -1, mcpEntry.TimeoutSeconds)
	require.Len(t, mcpEntry.Tools, 10)
	require.NotContains(t, mcpEntry.Tools, "init")
	require.NotContains(t, mcpEntry.Tools, "subagent_list")
	require.NotContains(t, mcpEntry.Tools, "workflow_list")
	for name, ann := range mcpEntry.Tools {
		require.True(t, ann.Eager, "tool %s must be eager", name)
		if name == "subagent_wait" {
			require.Equal(t, "always", ann.Background)
		} else {
			require.Empty(t, ann.Background)
		}
	}

	// Assert hook group registers all three events with expected commands and matcher.
	require.Len(t, hooksPlain.SessionStart, 1)
	require.Equal(
		t,
		"/usr/local/bin/subfleet hook antigravity session-start --managed-by-hooks",
		hooksPlain.SessionStart[0].Command,
	)
	require.Len(t, hooksPlain.PostToolUse, 1)
	require.Equal(t, "mcp_subfleet_.*|call_mcp_tool", hooksPlain.PostToolUse[0].Matcher)
	require.Len(t, hooksPlain.PostToolUse[0].Hooks, 1)
	require.Equal(t, "/usr/local/bin/subfleet hook antigravity post-tool", hooksPlain.PostToolUse[0].Hooks[0].Command)
	require.Len(t, hooksPlain.PreInvocation, 1)
	require.Equal(
		t,
		"/usr/local/bin/subfleet hook antigravity pre-invocation --managed-by-hooks",
		hooksPlain.PreInvocation[0].Command,
	)

	// Assert paths with spaces are safely shell-quoted.
	require.Equal(
		t,
		"'/opt/my tools/subfleet' hook antigravity session-start --managed-by-hooks",
		hooksSpaced.SessionStart[0].Command,
	)
}
