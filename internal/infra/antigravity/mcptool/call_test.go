//go:build !integration

package mcptool

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestSessionScopedIdentity verifies alias normalization never guesses the identity of foreign tools.
func TestSessionScopedIdentity(t *testing.T) {
	t.Parallel()

	// Arrange lazy identities with explicit server names.
	for _, tc := range []struct {
		server, tool, wantServer, wantTool string
	}{
		{"subfleet_f5e7b250", "workflow_exit", "subfleet", "workflow_exit"},
		{"subfleet_f5e7b250", "subagent_stop", "subfleet", "subagent_stop"},
		{"subfleet_f5e7b250", "mcp_subfleet_f5e7b250_workflow_exit", "subfleet", "workflow_exit"},
		{"subfleet_f5e7b250", "memory_recall", "subfleet", "memory_recall"},
		{"other", "memory_recall", "other", "memory_recall"},
		{"subfleet_f5e7b250", "custom_tool", "subfleet_f5e7b250", "custom_tool"},
		{"subfleet_nothex12", "workflow_exit", "subfleet_nothex12", "workflow_exit"},
		{"subfleet_1234567", "workflow_exit", "subfleet_1234567", "workflow_exit"},
		{"subfleet_F5E7B250", "workflow_exit", "subfleet_F5E7B250", "workflow_exit"},
		{"pi-workflows", "workflow_exit", "pi-workflows", "workflow_exit"},
	} {
		// Act by unwrapping the explicitly qualified call.
		server, tool, _, ok := UnwrapLazy("", map[string]any{"ServerName": tc.server, "ToolName": tc.tool})

		// Assert the actual identity, including distinct foreign servers.
		require.True(t, ok)
		require.Equal(t, tc.wantServer, server)
		require.Equal(t, tc.wantTool, tool)
	}

	// Arrange eager names with known and ambiguous namespaces.
	for _, tc := range []struct {
		name, wantServer, wantTool string
	}{
		{"mcp_subfleet_workflow_exit", "subfleet", "workflow_exit"},
		{"Run mcp_subfleet_836f864f_subagent_start", "subfleet", "subagent_start"},
		{"mcp_subfleet_836f864f_subagent_stop", "subfleet", "subagent_stop"},
		{"mcp_subfleet_836f864f_workflow_find", "subfleet", "workflow_find"},
		{"mcp_subfleet_836f864f_memory_get", "subfleet", "memory_get"},
		{"mcp_subfleet_836f864f_custom_tool", "", "mcp_subfleet_836f864f_custom_tool"},
		{"mcp_subfleet_other_workflow_exit", "", "mcp_subfleet_other_workflow_exit"},
		{"mcp_other_workflow_exit", "", "mcp_other_workflow_exit"},
	} {
		// Act by resolving the wire name.
		server, tool, ok := EagerIdentity(tc.name)

		// Assert that only exact Subfleet operations receive a server.
		require.True(t, ok)
		require.Equal(t, tc.wantServer, server)
		require.Equal(t, tc.wantTool, tool)
	}
}
