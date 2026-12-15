//go:build integration

package antigravity

import (
	"bytes"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/controller/client"
)

// TestSetupFromScratchIdempotentPreserveDryRunAndUninstall verifies all antigravity setup modes.
func TestSetupFromScratchIdempotentPreserveDryRunAndUninstall(t *testing.T) {
	t.Parallel()

	adapter := New()
	binPath := "/usr/local/bin/subfleet"

	t.Run("create from scratch and idempotent repeat", func(t *testing.T) {
		t.Parallel()

		// Arrange an empty config directory.
		cfgDir := filepath.Join(t.TempDir(), "gemini-config")
		opts := client.SetupOptions{
			BinaryPath: binPath,
			ConfigDir:  cfgDir,
			DryRun:     false,
			Uninstall:  false,
		}

		// Act: run setup the first time.
		var out bytes.Buffer
		require.NoError(t, adapter.Setup(t.Context(), opts, &out))

		// Assert mcp_config.json and hooks.json were created with expected Subfleet keys.
		mcpBytes1, err := os.ReadFile(filepath.Join(cfgDir, mcpConfigFileName))
		require.NoError(t, err)
		hooksBytes1, err := os.ReadFile(filepath.Join(cfgDir, hooksConfigFileName))
		require.NoError(t, err)

		var mcpDoc struct {
			MCPServers map[string]mcpServerEntry `json:"mcpServers"`
		}
		require.NoError(t, json.Unmarshal(mcpBytes1, &mcpDoc))
		sfMCP, ok := mcpDoc.MCPServers["subfleet"]
		require.True(t, ok)
		require.Equal(t, binPath, sfMCP.Command)
		require.Equal(t, []string{"mcp", "--managed-by-hooks"}, sfMCP.Args)
		require.Equal(t, -1, sfMCP.TimeoutSeconds)
		require.Len(t, sfMCP.Tools, 10)
		require.NotContains(t, sfMCP.Tools, "init")
		require.NotContains(t, sfMCP.Tools, "subagent_list")
		require.NotContains(t, sfMCP.Tools, "workflow_list")
		require.Equal(t, "always", sfMCP.Tools["subagent_wait"].Background)

		var hooksDoc map[string]hookGroupEntry
		require.NoError(t, json.Unmarshal(hooksBytes1, &hooksDoc))
		sfHooks, ok := hooksDoc["subfleet"]
		require.True(t, ok)
		require.Len(t, sfHooks.SessionStart, 1)
		require.Contains(t, sfHooks.SessionStart[0].Command, "--managed-by-hooks")
		require.Len(t, sfHooks.PostToolUse, 1)
		require.Equal(t, postToolMatcher, sfHooks.PostToolUse[0].Matcher)
		require.Len(t, sfHooks.PreInvocation, 1)
		require.Contains(t, sfHooks.PreInvocation[0].Command, "--managed-by-hooks")

		// Act: repeat setup and assert byte-for-byte idempotency and unchanged report.
		out.Reset()
		require.NoError(t, adapter.Setup(t.Context(), opts, &out))
		require.Contains(t, out.String(), actionUnchanged)
		mcpBytes2, err := os.ReadFile(filepath.Join(cfgDir, mcpConfigFileName))
		require.NoError(t, err)
		hooksBytes2, err := os.ReadFile(filepath.Join(cfgDir, hooksConfigFileName))
		require.NoError(t, err)
		require.Equal(t, mcpBytes1, mcpBytes2)
		require.Equal(t, hooksBytes1, hooksBytes2)
	})

	t.Run("preserves foreign servers hooks and user files then uninstalls cleanly", func(t *testing.T) {
		t.Parallel()

		// Arrange existing foreign MCP server, foreign hook groups, and user AGENTS.md.
		cfgDir := t.TempDir()
		foreignMCP := `{"mcpServers":{"asteria":{"command":"/bin/asteria","args":[]}},"extraTop":true}`
		foreignHooks := `{"orca-status":{"PreInvocation":[` +
			`{"type":"command","command":"echo orca","timeout":5}]},` +
			`"read-guard":{"PreToolUse":[{"matcher":"read_file","hooks":[` +
			`{"type":"command","command":"echo guard","timeout":5}]}]}}`
		agentsContent := "# User instructions\n"
		require.NoError(t, os.WriteFile(filepath.Join(cfgDir, mcpConfigFileName), []byte(foreignMCP), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(cfgDir, hooksConfigFileName), []byte(foreignHooks), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(cfgDir, "AGENTS.md"), []byte(agentsContent), 0o600))

		// Act: run dry-run first and verify files are not modified.
		var dryOut bytes.Buffer
		require.NoError(t, adapter.Setup(t.Context(), client.SetupOptions{
			BinaryPath: binPath,
			ConfigDir:  cfgDir,
			DryRun:     true,
			Uninstall:  false,
		}, &dryOut))
		require.Contains(t, dryOut.String(), dryRunSuffix)
		rawMCP, err := os.ReadFile(filepath.Join(cfgDir, mcpConfigFileName))
		require.NoError(t, err)
		require.Equal(t, foreignMCP, string(rawMCP))

		// Act: apply setup.
		require.NoError(t, adapter.Setup(t.Context(), client.SetupOptions{
			BinaryPath: binPath,
			ConfigDir:  cfgDir,
			DryRun:     false,
			Uninstall:  false,
		}, &bytes.Buffer{}))

		// Assert foreign entries and AGENTS.md are intact alongside subfleet.
		var mcpObj map[string]any
		rawMCP, err = os.ReadFile(filepath.Join(cfgDir, mcpConfigFileName))
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(rawMCP, &mcpObj))
		require.Equal(t, true, mcpObj["extraTop"])
		servers := mcpObj["mcpServers"].(map[string]any)
		require.Contains(t, servers, "asteria")
		require.Contains(t, servers, "subfleet")

		var hooksObj map[string]any
		rawHooks, err := os.ReadFile(filepath.Join(cfgDir, hooksConfigFileName))
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(rawHooks, &hooksObj))
		require.Contains(t, hooksObj, "orca-status")
		require.Contains(t, hooksObj, "read-guard")
		require.Contains(t, hooksObj, "subfleet")

		gotAgents, err := os.ReadFile(filepath.Join(cfgDir, "AGENTS.md"))
		require.NoError(t, err)
		require.Equal(t, agentsContent, string(gotAgents))

		// Act: run uninstall --dry-run and verify subfleet keys remain.
		dryOut.Reset()
		require.NoError(t, adapter.Setup(t.Context(), client.SetupOptions{
			BinaryPath: "",
			ConfigDir:  cfgDir,
			DryRun:     true,
			Uninstall:  true,
		}, &dryOut))
		require.Contains(t, dryOut.String(), actionRemove)
		require.Contains(t, dryOut.String(), dryRunSuffix)

		// Act: run uninstall.
		require.NoError(t, adapter.Setup(t.Context(), client.SetupOptions{
			BinaryPath: "",
			ConfigDir:  cfgDir,
			DryRun:     false,
			Uninstall:  true,
		}, &bytes.Buffer{}))

		// Assert only subfleet keys were removed and foreign entries remain untouched.
		rawMCP, err = os.ReadFile(filepath.Join(cfgDir, mcpConfigFileName))
		require.NoError(t, err)
		mcpObj = nil
		require.NoError(t, json.Unmarshal(rawMCP, &mcpObj))
		servers = mcpObj["mcpServers"].(map[string]any)
		require.Contains(t, servers, "asteria")
		require.NotContains(t, servers, "subfleet")

		rawHooks, err = os.ReadFile(filepath.Join(cfgDir, hooksConfigFileName))
		require.NoError(t, err)
		hooksObj = nil
		require.NoError(t, json.Unmarshal(rawHooks, &hooksObj))
		require.Contains(t, hooksObj, "orca-status")
		require.Contains(t, hooksObj, "read-guard")
		require.NotContains(t, hooksObj, "subfleet")
	})
}
