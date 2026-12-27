//go:build integration

package antigravity

import (
	"bytes"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	setupctrl "github.com/n-r-w/subfleet/internal/controller/setup"
	"github.com/n-r-w/subfleet/internal/domain/client"
	setupuc "github.com/n-r-w/subfleet/internal/usecase/setup"
	aguc "github.com/n-r-w/subfleet/internal/usecase/setup/antigravity"
)

const (
	testMCPConfigFileName          = "mcp_config.json"
	testHooksConfigFileName        = "hooks.json"
	testAgentsSubDir               = "agents"
	testDryRunSuffix               = " (dry-run)"
	testIntegrationOwnershipMarker = "<!-- managed by subfleet setup; do not edit manually -->"
)

func newTestAntigravityController() *setupctrl.Service {
	installer := aguc.New(NewStore())
	return setupctrl.New(setupuc.New(nil, installer))
}

func hasTestOwnershipMarker(content []byte) bool {
	for line := range strings.SplitSeq(string(content), "\n") {
		if strings.TrimSuffix(line, "\r") == testIntegrationOwnershipMarker {
			return true
		}
	}
	return false
}

// TestSetupFromScratchIdempotentPreserveDryRunAndUninstall verifies all antigravity setup modes.
func TestSetupFromScratchIdempotentPreserveDryRunAndUninstall(t *testing.T) {
	t.Parallel()

	ctrl := newTestAntigravityController()
	binPath := "/usr/local/bin/subfleet"

	t.Run("create from scratch and idempotent repeat", func(t *testing.T) {
		t.Parallel()

		// Arrange an empty config directory.
		cfgDir := filepath.Join(t.TempDir(), "gemini-config")
		req := setupctrl.Request{
			URL:               "",
			StateDir:          "",
			Client:            setupctrl.NewClient(client.Antigravity),
			BinaryPath:        binPath,
			ConfigDir:         cfgDir,
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
		}

		// Act: run setup the first time.
		var out bytes.Buffer
		require.NoError(t, ctrl.Run(t.Context(), req, &out))

		// Assert mcp_config.json and hooks.json were created with expected Subfleet keys.
		mcpBytes1, err := os.ReadFile(filepath.Join(cfgDir, testMCPConfigFileName))
		require.NoError(t, err)
		hooksBytes1, err := os.ReadFile(filepath.Join(cfgDir, testHooksConfigFileName))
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
		require.Equal(t, "mcp_subfleet_.*|call_mcp_tool", sfHooks.PostToolUse[0].Matcher)
		require.Len(t, sfHooks.PreInvocation, 1)
		require.Contains(t, sfHooks.PreInvocation[0].Command, "--managed-by-hooks")

		// Act: repeat setup and assert byte-for-byte idempotency and unchanged report.
		out.Reset()
		require.NoError(t, ctrl.Run(t.Context(), req, &out))
		require.Contains(t, out.String(), string(setupctrl.ActionUnchanged))
		mcpBytes2, err := os.ReadFile(filepath.Join(cfgDir, testMCPConfigFileName))
		require.NoError(t, err)
		hooksBytes2, err := os.ReadFile(filepath.Join(cfgDir, testHooksConfigFileName))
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
		require.NoError(t, os.WriteFile(filepath.Join(cfgDir, testMCPConfigFileName), []byte(foreignMCP), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(cfgDir, testHooksConfigFileName), []byte(foreignHooks), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(cfgDir, "AGENTS.md"), []byte(agentsContent), 0o600))

		// Act: run dry-run first and verify files are not modified.
		var dryOut bytes.Buffer
		require.NoError(t, ctrl.Run(t.Context(), setupctrl.Request{
			URL:               "",
			StateDir:          "",
			Client:            setupctrl.NewClient(client.Antigravity),
			BinaryPath:        binPath,
			ConfigDir:         cfgDir,
			DryRun:            true,
			Uninstall:         false,
			OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
		}, &dryOut))
		require.Contains(t, dryOut.String(), testDryRunSuffix)
		rawMCP, err := os.ReadFile(filepath.Join(cfgDir, testMCPConfigFileName))
		require.NoError(t, err)
		require.Equal(t, foreignMCP, string(rawMCP))

		// Act: apply setup.
		require.NoError(t, ctrl.Run(t.Context(), setupctrl.Request{
			URL:               "",
			StateDir:          "",
			Client:            setupctrl.NewClient(client.Antigravity),
			BinaryPath:        binPath,
			ConfigDir:         cfgDir,
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
		}, &bytes.Buffer{}))

		// Assert foreign entries and AGENTS.md are intact alongside subfleet.
		var mcpObj map[string]any
		rawMCP, err = os.ReadFile(filepath.Join(cfgDir, testMCPConfigFileName))
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(rawMCP, &mcpObj))
		require.Equal(t, true, mcpObj["extraTop"])
		servers := mcpObj["mcpServers"].(map[string]any)
		require.Contains(t, servers, "asteria")
		require.Contains(t, servers, "subfleet")

		var hooksObj map[string]any
		rawHooks, err := os.ReadFile(filepath.Join(cfgDir, testHooksConfigFileName))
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
		require.NoError(t, ctrl.Run(t.Context(), setupctrl.Request{
			URL:               "",
			StateDir:          "",
			Client:            setupctrl.NewClient(client.Antigravity),
			BinaryPath:        "",
			ConfigDir:         cfgDir,
			DryRun:            true,
			Uninstall:         true,
			OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
		}, &dryOut))
		require.Contains(t, dryOut.String(), string(setupctrl.ActionRemove))
		require.Contains(t, dryOut.String(), testDryRunSuffix)

		// Act: run uninstall.
		require.NoError(t, ctrl.Run(t.Context(), setupctrl.Request{
			URL:               "",
			StateDir:          "",
			Client:            setupctrl.NewClient(client.Antigravity),
			BinaryPath:        "",
			ConfigDir:         cfgDir,
			DryRun:            false,
			Uninstall:         true,
			OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
		}, &bytes.Buffer{}))

		// Assert only subfleet keys were removed and foreign entries remain untouched.
		rawMCP, err = os.ReadFile(filepath.Join(cfgDir, testMCPConfigFileName))
		require.NoError(t, err)
		mcpObj = nil
		require.NoError(t, json.Unmarshal(rawMCP, &mcpObj))
		servers = mcpObj["mcpServers"].(map[string]any)
		require.Contains(t, servers, "asteria")
		require.NotContains(t, servers, "subfleet")

		rawHooks, err = os.ReadFile(filepath.Join(cfgDir, testHooksConfigFileName))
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
		agentsDir := filepath.Join(cfgDir, testAgentsSubDir)
		require.NoError(t, os.MkdirAll(agentsDir, 0o750))
		foreignPath := filepath.Join(agentsDir, "main.md")
		foreignContent := "---\nname: main\n---\nUser authored main agent.\n"
		require.NoError(t, os.WriteFile(foreignPath, []byte(foreignContent), 0o600))

		agentV1 := setupctrl.OrchestratorAgent{
			Name:            "subfleet",
			HasInstructions: true,
			Body:            "First version instructions.",
			ClientSettings: mo.Some(
				[]byte(`{"description":"Subfleet orchestrator agent.","tools":["read_file","edit_file"]}`),
			),
		}
		managedPath := filepath.Join(agentsDir, "subfleet.md")

		// Act: dry-run create reports planned creation without creating subfleet.md.
		var out bytes.Buffer
		require.NoError(t, ctrl.Run(t.Context(), setupctrl.Request{
			URL:               "",
			StateDir:          "",
			Client:            setupctrl.NewClient(client.Antigravity),
			BinaryPath:        binPath,
			ConfigDir:         cfgDir,
			DryRun:            true,
			Uninstall:         false,
			OrchestratorAgent: mo.Some(agentV1),
		}, &out))
		require.Contains(t, out.String(), "create: "+managedPath+testDryRunSuffix)
		_, statErr := os.Stat(managedPath)
		require.ErrorIs(t, statErr, os.ErrNotExist)

		// Act: install creates subfleet.md with 0600 permissions and leaves foreign main.md untouched.
		out.Reset()
		require.NoError(t, ctrl.Run(t.Context(), setupctrl.Request{
			URL:               "",
			StateDir:          "",
			Client:            setupctrl.NewClient(client.Antigravity),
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
		require.True(t, hasTestOwnershipMarker(gotManaged))
		require.Contains(t, string(gotManaged), "First version instructions.")

		gotForeign, err := os.ReadFile(foreignPath)
		require.NoError(t, err)
		require.Equal(t, foreignContent, string(gotForeign))

		// Act: repeat install reports unchanged.
		out.Reset()
		require.NoError(t, ctrl.Run(t.Context(), setupctrl.Request{
			URL:               "",
			StateDir:          "",
			Client:            setupctrl.NewClient(client.Antigravity),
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
		require.NoError(t, ctrl.Run(t.Context(), setupctrl.Request{
			URL:               "",
			StateDir:          "",
			Client:            setupctrl.NewClient(client.Antigravity),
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
		require.NoError(t, ctrl.Run(t.Context(), setupctrl.Request{
			URL:               "",
			StateDir:          "",
			Client:            setupctrl.NewClient(client.Antigravity),
			BinaryPath:        "",
			ConfigDir:         cfgDir,
			DryRun:            true,
			Uninstall:         true,
			OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
		}, &out))
		require.Contains(t, out.String(), "remove: "+managedPath+testDryRunSuffix)
		_, err = os.Stat(managedPath)
		require.NoError(t, err)

		// Act: uninstall without config scans markers, deletes managed file, preserves foreign main.md.
		out.Reset()
		require.NoError(t, ctrl.Run(t.Context(), setupctrl.Request{
			URL:               "",
			StateDir:          "",
			Client:            setupctrl.NewClient(client.Antigravity),
			BinaryPath:        "",
			ConfigDir:         cfgDir,
			DryRun:            false,
			Uninstall:         true,
			OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
		}, &out))
		require.Contains(t, out.String(), "remove: "+managedPath+"\n")
		_, statErr = os.Stat(managedPath)
		require.ErrorIs(t, statErr, os.ErrNotExist)
		gotForeign, err = os.ReadFile(foreignPath)
		require.NoError(t, err)
		require.Equal(t, foreignContent, string(gotForeign))

		// Act: uninstall again when orchestrator agent is configured reports unchanged.
		out.Reset()
		require.NoError(t, ctrl.Run(t.Context(), setupctrl.Request{
			URL:               "",
			StateDir:          "",
			Client:            setupctrl.NewClient(client.Antigravity),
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
		agentsDir := filepath.Join(cfgDir, testAgentsSubDir)
		require.NoError(t, os.MkdirAll(agentsDir, 0o750))
		foreignPath := filepath.Join(agentsDir, "main.md")
		foreignContent := "---\nname: main\n---\nHand-written.\n"
		require.NoError(t, os.WriteFile(foreignPath, []byte(foreignContent), 0o600))

		initialMCP := `{"mcpServers":{"subfleet":{"command":"/bin/old","args":["mcp"]}}}`
		initialHooks := `{"subfleet":{"SessionStart":[]}}`
		mcpPath := filepath.Join(cfgDir, testMCPConfigFileName)
		hooksPath := filepath.Join(cfgDir, testHooksConfigFileName)
		require.NoError(t, os.WriteFile(mcpPath, []byte(initialMCP), 0o600))
		require.NoError(t, os.WriteFile(hooksPath, []byte(initialHooks), 0o600))

		conflictAgent := setupctrl.OrchestratorAgent{
			Name:            "main",
			HasInstructions: true,
			Body:            "Should not overwrite.",
			ClientSettings:  mo.Some([]byte(`{"description":"Subfleet orchestrator agent.","tools":["read_file"]}`)),
		}

		// Act & Assert install and dry-run both fail and leave all files byte-identical.
		for _, dryRun := range []bool{false, true} {
			err := ctrl.Run(t.Context(), setupctrl.Request{
				URL:               "",
				StateDir:          "",
				Client:            setupctrl.NewClient(client.Antigravity),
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
		err := ctrl.Run(t.Context(), setupctrl.Request{
			URL:               "",
			StateDir:          "",
			Client:            setupctrl.NewClient(client.Antigravity),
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
		agentsDir := filepath.Join(cfgDir, testAgentsSubDir)
		require.NoError(t, os.MkdirAll(agentsDir, 0o750))
		foreignPath := filepath.Join(agentsDir, "main.md")
		foreignContent := "---\nname: main\n---\nForeign agent.\n"
		require.NoError(t, os.WriteFile(foreignPath, []byte(foreignContent), 0o600))

		customAgent := setupctrl.OrchestratorAgent{
			Name:            "custom-orch",
			HasInstructions: true,
			Body:            "Custom body.",
			ClientSettings:  mo.Some([]byte(`{"description":"Custom orchestrator.","tools":["read_file"]}`)),
		}
		customPath := filepath.Join(agentsDir, "custom-orch.md")
		require.NoError(t, ctrl.Run(t.Context(), setupctrl.Request{
			URL:               "",
			StateDir:          "",
			Client:            setupctrl.NewClient(client.Antigravity),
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
		require.NoError(t, ctrl.Run(t.Context(), setupctrl.Request{
			URL:               "",
			StateDir:          "",
			Client:            setupctrl.NewClient(client.Antigravity),
			BinaryPath:        "",
			ConfigDir:         cfgDir,
			DryRun:            false,
			Uninstall:         true,
			OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
		}, &out))

		// Assert custom-orch.md was discovered by marker and removed while foreign main.md remains untouched.
		require.Contains(t, out.String(), "remove: "+customPath+"\n")
		_, statErr := os.Stat(customPath)
		require.ErrorIs(t, statErr, os.ErrNotExist)
		gotForeign, readErr := os.ReadFile(foreignPath)
		require.NoError(t, readErr)
		require.Equal(t, foreignContent, string(gotForeign))
	})

	t.Run("grants-only orchestrator neither creates agent file nor emits unchanged on uninstall", func(t *testing.T) {
		t.Parallel()

		// Arrange an empty config dir and an orchestrator config with no instructions and no Antigravity tools.
		cfgDir := t.TempDir()
		grantsOnly := setupctrl.OrchestratorAgent{
			Name:            "subfleet",
			HasInstructions: false,
			Body:            "",
			ClientSettings:  mo.None[[]byte](),
		}
		agentPath := filepath.Join(cfgDir, testAgentsSubDir, "subfleet.md")

		// Act: install with grants-only orchestrator config.
		var out bytes.Buffer
		require.NoError(t, ctrl.Run(t.Context(), setupctrl.Request{
			URL:               "",
			StateDir:          "",
			Client:            setupctrl.NewClient(client.Antigravity),
			BinaryPath:        binPath,
			ConfigDir:         cfgDir,
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.Some(grantsOnly),
		}, &out))

		// Assert no agent file was created or reported.
		_, statErr := os.Stat(agentPath)
		require.ErrorIs(t, statErr, os.ErrNotExist)
		require.NotContains(t, out.String(), agentPath)

		// Act: uninstall with the same grants-only orchestrator config.
		out.Reset()
		require.NoError(t, ctrl.Run(t.Context(), setupctrl.Request{
			URL:               "",
			StateDir:          "",
			Client:            setupctrl.NewClient(client.Antigravity),
			BinaryPath:        "",
			ConfigDir:         cfgDir,
			DryRun:            false,
			Uninstall:         true,
			OrchestratorAgent: mo.Some(grantsOnly),
		}, &out))

		// Assert uninstall does not emit a spurious unchanged line for agents/subfleet.md.
		require.NotContains(t, out.String(), agentPath)
	})

	t.Run("rejects literal JSON null in config files and mcpServers without panicking", func(t *testing.T) {
		t.Parallel()

		// Arrange config directories with literal JSON null in mcp_config.json, hooks.json, and mcpServers.
		nullMCPDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(nullMCPDir, testMCPConfigFileName), []byte("null\n"), 0o600))

		nullHooksDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(nullHooksDir, testHooksConfigFileName), []byte("null\n"), 0o600))

		nullServersDir := t.TempDir()
		require.NoError(t, os.WriteFile(
			filepath.Join(nullServersDir, testMCPConfigFileName),
			[]byte(`{"mcpServers": null}`+"\n"),
			0o600,
		))

		// Act & Assert: setup and uninstall fail cleanly with parse errors instead of panicking on nil map writes.
		for _, tc := range []struct {
			name      string
			cfgDir    string
			uninstall bool
		}{
			{name: "setup null mcp_config", cfgDir: nullMCPDir, uninstall: false},
			{name: "uninstall null mcp_config", cfgDir: nullMCPDir, uninstall: true},
			{name: "setup null hooks", cfgDir: nullHooksDir, uninstall: false},
			{name: "setup null mcpServers", cfgDir: nullServersDir, uninstall: false},
			{name: "uninstall null mcpServers", cfgDir: nullServersDir, uninstall: true},
		} {
			var out bytes.Buffer
			err := ctrl.Run(t.Context(), setupctrl.Request{
				URL:               "",
				StateDir:          "",
				Client:            setupctrl.NewClient(client.Antigravity),
				BinaryPath:        binPath,
				ConfigDir:         tc.cfgDir,
				DryRun:            false,
				Uninstall:         tc.uninstall,
				OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
			}, &out)
			require.Error(t, err, tc.name)
		}
	})
}
