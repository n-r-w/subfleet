//go:build integration

package antigravity

import (
	"bytes"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"testing"

	"github.com/samber/mo"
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
			BinaryPath:        binPath,
			ConfigDir:         cfgDir,
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[client.OrchestratorAgent](),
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
			BinaryPath:        binPath,
			ConfigDir:         cfgDir,
			DryRun:            true,
			Uninstall:         false,
			OrchestratorAgent: mo.None[client.OrchestratorAgent](),
		}, &dryOut))
		require.Contains(t, dryOut.String(), dryRunSuffix)
		rawMCP, err := os.ReadFile(filepath.Join(cfgDir, mcpConfigFileName))
		require.NoError(t, err)
		require.Equal(t, foreignMCP, string(rawMCP))

		// Act: apply setup.
		require.NoError(t, adapter.Setup(t.Context(), client.SetupOptions{
			BinaryPath:        binPath,
			ConfigDir:         cfgDir,
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[client.OrchestratorAgent](),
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
			BinaryPath:        "",
			ConfigDir:         cfgDir,
			DryRun:            true,
			Uninstall:         true,
			OrchestratorAgent: mo.None[client.OrchestratorAgent](),
		}, &dryOut))
		require.Contains(t, dryOut.String(), actionRemove)
		require.Contains(t, dryOut.String(), dryRunSuffix)

		// Act: run uninstall.
		require.NoError(t, adapter.Setup(t.Context(), client.SetupOptions{
			BinaryPath:        "",
			ConfigDir:         cfgDir,
			DryRun:            false,
			Uninstall:         true,
			OrchestratorAgent: mo.None[client.OrchestratorAgent](),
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

	t.Run("manages orchestrator agent lifecycle and preserves foreign agent files", func(t *testing.T) {
		t.Parallel()

		// Arrange an existing foreign main.md alongside an empty mcp/hooks config directory.
		cfgDir := t.TempDir()
		agentsDir := filepath.Join(cfgDir, agentsSubDir)
		require.NoError(t, os.MkdirAll(agentsDir, 0o750))
		foreignPath := filepath.Join(agentsDir, "main.md")
		foreignContent := "---\nname: main\n---\nUser authored main agent.\n"
		require.NoError(t, os.WriteFile(foreignPath, []byte(foreignContent), 0o600))

		agentV1 := client.OrchestratorAgent{
			Name:        "subfleet",
			Description: "Subfleet orchestrator agent.",
			Tools:       mo.Some([]string{"read_file", "edit_file"}),
			Body:        "First version instructions.",
		}
		managedPath := filepath.Join(agentsDir, "subfleet.md")

		// Act: dry-run create reports planned creation without creating subfleet.md.
		var out bytes.Buffer
		require.NoError(t, adapter.Setup(t.Context(), client.SetupOptions{
			BinaryPath:        binPath,
			ConfigDir:         cfgDir,
			DryRun:            true,
			Uninstall:         false,
			OrchestratorAgent: mo.Some(agentV1),
		}, &out))
		require.Contains(t, out.String(), "create: "+managedPath+dryRunSuffix)
		_, statErr := os.Stat(managedPath)
		require.ErrorIs(t, statErr, os.ErrNotExist)

		// Act: install creates subfleet.md with 0600 permissions and leaves foreign main.md untouched.
		out.Reset()
		require.NoError(t, adapter.Setup(t.Context(), client.SetupOptions{
			BinaryPath:        binPath,
			ConfigDir:         cfgDir,
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.Some(agentV1),
		}, &out))
		require.Contains(t, out.String(), "create: "+managedPath+"\n")

		info, err := os.Stat(managedPath)
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
		gotManaged, err := os.ReadFile(managedPath)
		require.NoError(t, err)
		require.True(t, hasOwnershipMarker(gotManaged))
		require.Contains(t, string(gotManaged), "First version instructions.")

		gotForeign, err := os.ReadFile(foreignPath)
		require.NoError(t, err)
		require.Equal(t, foreignContent, string(gotForeign))

		// Act: repeat install reports unchanged.
		out.Reset()
		require.NoError(t, adapter.Setup(t.Context(), client.SetupOptions{
			BinaryPath:        binPath,
			ConfigDir:         cfgDir,
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.Some(agentV1),
		}, &out))
		require.Contains(t, out.String(), "unchanged: "+managedPath+"\n")

		// Act: update instructions reports update and writes new body.
		agentV2 := agentV1
		agentV2.Body = "Second version instructions."
		out.Reset()
		require.NoError(t, adapter.Setup(t.Context(), client.SetupOptions{
			BinaryPath:        binPath,
			ConfigDir:         cfgDir,
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.Some(agentV2),
		}, &out))
		require.Contains(t, out.String(), "update: "+managedPath+"\n")
		gotManaged, err = os.ReadFile(managedPath)
		require.NoError(t, err)
		require.Contains(t, string(gotManaged), "Second version instructions.")

		// Act: uninstall --dry-run reports remove without deleting managed file.
		out.Reset()
		require.NoError(t, adapter.Setup(t.Context(), client.SetupOptions{
			BinaryPath:        "",
			ConfigDir:         cfgDir,
			DryRun:            true,
			Uninstall:         true,
			OrchestratorAgent: mo.None[client.OrchestratorAgent](),
		}, &out))
		require.Contains(t, out.String(), "remove: "+managedPath+dryRunSuffix)
		_, err = os.Stat(managedPath)
		require.NoError(t, err)

		// Act: uninstall without config scans markers, deletes managed file, preserves foreign main.md.
		out.Reset()
		require.NoError(t, adapter.Setup(t.Context(), client.SetupOptions{
			BinaryPath:        "",
			ConfigDir:         cfgDir,
			DryRun:            false,
			Uninstall:         true,
			OrchestratorAgent: mo.None[client.OrchestratorAgent](),
		}, &out))
		require.Contains(t, out.String(), "remove: "+managedPath+"\n")
		_, statErr = os.Stat(managedPath)
		require.ErrorIs(t, statErr, os.ErrNotExist)
		gotForeign, err = os.ReadFile(foreignPath)
		require.NoError(t, err)
		require.Equal(t, foreignContent, string(gotForeign))

		// Act: uninstall again when orchestrator agent is configured reports unchanged.
		out.Reset()
		require.NoError(t, adapter.Setup(t.Context(), client.SetupOptions{
			BinaryPath:        "",
			ConfigDir:         cfgDir,
			DryRun:            false,
			Uninstall:         true,
			OrchestratorAgent: mo.Some(agentV2),
		}, &out))
		require.Contains(t, out.String(), "unchanged: "+managedPath+"\n")
	})

	t.Run("refuses foreign agent conflict without modifying mcp_config or hooks", func(t *testing.T) {
		t.Parallel()

		// Arrange a foreign main.md and initial mcp_config.json / hooks.json.
		cfgDir := t.TempDir()
		agentsDir := filepath.Join(cfgDir, agentsSubDir)
		require.NoError(t, os.MkdirAll(agentsDir, 0o750))
		foreignPath := filepath.Join(agentsDir, "main.md")
		foreignContent := "---\nname: main\n---\nHand-written.\n"
		require.NoError(t, os.WriteFile(foreignPath, []byte(foreignContent), 0o600))

		initialMCP := `{"mcpServers":{"subfleet":{"command":"/bin/old","args":["mcp"]}}}`
		initialHooks := `{"subfleet":{"SessionStart":[]}}`
		mcpPath := filepath.Join(cfgDir, mcpConfigFileName)
		hooksPath := filepath.Join(cfgDir, hooksConfigFileName)
		require.NoError(t, os.WriteFile(mcpPath, []byte(initialMCP), 0o600))
		require.NoError(t, os.WriteFile(hooksPath, []byte(initialHooks), 0o600))

		conflictAgent := client.OrchestratorAgent{
			Name:        "main",
			Description: "Subfleet orchestrator agent.",
			Tools:       mo.Some([]string{"read_file"}),
			Body:        "Should not overwrite.",
		}

		// Act & Assert install and dry-run both fail and leave all files byte-identical.
		for _, dryRun := range []bool{false, true} {
			err := adapter.Setup(t.Context(), client.SetupOptions{
				BinaryPath:        binPath,
				ConfigDir:         cfgDir,
				DryRun:            dryRun,
				Uninstall:         false,
				OrchestratorAgent: mo.Some(conflictAgent),
			}, &bytes.Buffer{})
			require.ErrorContains(t, err, foreignPath)
			require.ErrorContains(t, err, "orchestrator.agent_name")
		}

		// Act & Assert uninstall on unmarked target agent also fails without modifying mcp_config or hooks.
		err := adapter.Setup(t.Context(), client.SetupOptions{
			BinaryPath:        "",
			ConfigDir:         cfgDir,
			DryRun:            false,
			Uninstall:         true,
			OrchestratorAgent: mo.Some(conflictAgent),
		}, &bytes.Buffer{})
		require.ErrorContains(t, err, foreignPath)

		gotForeign, readErr := os.ReadFile(foreignPath)
		require.NoError(t, readErr)
		require.Equal(t, foreignContent, string(gotForeign))
		gotMCP, readErr := os.ReadFile(mcpPath)
		require.NoError(t, readErr)
		require.Equal(t, initialMCP, string(gotMCP))
		gotHooks, readErr := os.ReadFile(hooksPath)
		require.NoError(t, readErr)
		require.Equal(t, initialHooks, string(gotHooks))
	})

	t.Run("uninstall without config removes custom-named managed agent and preserves foreign file", func(t *testing.T) {
		t.Parallel()

		// Arrange a custom-named managed agent installed via setup alongside an unmarked foreign file.
		cfgDir := t.TempDir()
		agentsDir := filepath.Join(cfgDir, agentsSubDir)
		require.NoError(t, os.MkdirAll(agentsDir, 0o750))
		foreignPath := filepath.Join(agentsDir, "main.md")
		foreignContent := "---\nname: main\n---\nForeign agent.\n"
		require.NoError(t, os.WriteFile(foreignPath, []byte(foreignContent), 0o600))

		customAgent := client.OrchestratorAgent{
			Name:        "custom-orch",
			Description: "Custom orchestrator.",
			Tools:       mo.Some([]string{"read_file"}),
			Body:        "Custom body.",
		}
		customPath := filepath.Join(agentsDir, "custom-orch.md")
		require.NoError(t, adapter.Setup(t.Context(), client.SetupOptions{
			BinaryPath:        binPath,
			ConfigDir:         cfgDir,
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.Some(customAgent),
		}, &bytes.Buffer{}))

		info, err := os.Stat(customPath)
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0o600), info.Mode().Perm())

		// Act: run uninstall with no config (OrchestratorAgent=None).
		var out bytes.Buffer
		require.NoError(t, adapter.Setup(t.Context(), client.SetupOptions{
			BinaryPath:        "",
			ConfigDir:         cfgDir,
			DryRun:            false,
			Uninstall:         true,
			OrchestratorAgent: mo.None[client.OrchestratorAgent](),
		}, &out))

		// Assert custom-orch.md was discovered by marker and removed while foreign main.md remains untouched.
		require.Contains(t, out.String(), "remove: "+customPath+"\n")
		_, statErr := os.Stat(customPath)
		require.ErrorIs(t, statErr, os.ErrNotExist)
		gotForeign, readErr := os.ReadFile(foreignPath)
		require.NoError(t, readErr)
		require.Equal(t, foreignContent, string(gotForeign))
	})
}
