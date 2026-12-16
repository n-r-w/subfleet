//go:build !integration

package pi

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	domainclient "github.com/n-r-w/subfleet/internal/domain/client"
	setupuc "github.com/n-r-w/subfleet/internal/usecase/setup"
	piuc "github.com/n-r-w/subfleet/internal/usecase/setup/pi"
)

// TestResolveConfigDir verifies override, PI_CODING_AGENT_DIR fallback, and default ~/.pi/agent resolution.
func TestResolveConfigDir(t *testing.T) {
	t.Parallel()

	// Arrange store with an envConfigDir set.
	store := NewStore("/env/pi-agent")

	// Act & Assert explicit override wins over envConfigDir.
	dir, err := store.ResolveConfigDir("/explicit/pi-dir")
	require.NoError(t, err)
	require.Equal(t, "/explicit/pi-dir", dir)

	// Act & Assert envConfigDir wins over default home directory.
	dir, err = store.ResolveConfigDir("")
	require.NoError(t, err)
	require.Equal(t, "/env/pi-agent", dir)

	// Act & Assert default resolves to ~/.pi/agent when both override and env are empty.
	defaultStore := NewStore("")
	home, err := os.UserHomeDir()
	require.NoError(t, err)
	dir, err = defaultStore.ResolveConfigDir("")
	require.NoError(t, err)
	require.Equal(t, filepath.Join(home, ".pi", "agent"), dir)
}

// TestDecodeSettings verifies decoding of orchestrator.clients.pi settings into usecase Settings.
func TestDecodeSettings(t *testing.T) {
	t.Parallel()

	// Arrange store and valid JSON settings.
	store := NewStore("")

	// Act & Assert empty option returns zero defaults.
	settings, err := store.DecodeSettings(mo.None[[]byte]())
	require.NoError(t, err)
	require.True(t, settings.Tools.IsAbsent())
	require.True(t, settings.ExcludeTools.IsAbsent())
	require.False(t, settings.ReplaceSystemPrompt)

	// Act & Assert explicit empty tools slice is preserved as Some([]).
	settings, err = store.DecodeSettings(
		mo.Some([]byte(`{"tools":[],"exclude_tools":["bash"],"replace_system_prompt":true}`)),
	)
	require.NoError(t, err)
	tools, ok := settings.Tools.Get()
	require.True(t, ok)
	require.Empty(t, tools)
	excludeTools, ok := settings.ExcludeTools.Get()
	require.True(t, ok)
	require.Equal(t, []string{"bash"}, excludeTools)
	require.True(t, settings.ReplaceSystemPrompt)

	// Act & Assert malformed JSON returns error.
	_, err = store.DecodeSettings(mo.Some([]byte(`{bad`)))
	require.Error(t, err)
}

// TestRenderExtensionReservedFlags verifies all 42 Pi 1.10.0 built-in CLI flags are rejected.
func TestRenderExtensionReservedFlags(t *testing.T) {
	t.Parallel()

	// Arrange all 42 reserved Pi 1.10.0 built-in CLI long flags.
	reserved := []string{
		"agent-dir", "api-key", "append-system-prompt", "approve", "continue",
		"exclude-tools", "export", "extension", "fork", "help",
		"list-models", "mode", "model", "models", "name",
		"no-approve", "no-builtin-tools", "no-context-files", "no-extensions", "no-mcp",
		"no-prompt-templates", "no-session", "no-skills", "no-themes", "no-tools",
		"offline", "print", "prompt-template", "provider", "resume",
		"session", "session-dir", "session-id", "skill", "system-prompt",
		"theme", "thinking", "tools", "tui-mode", "use-theme",
		"verbose", "version",
	}
	require.Len(t, reserved, 42)
	require.Len(t, reservedCLIFlagList(), 42)

	store := NewStore("")
	for _, flag := range reserved {
		// Act: attempt to render extension with each reserved flag.
		_, err := store.RenderExtension(piuc.ExtensionSpec{
			BinaryPath:          "/usr/local/bin/subfleet",
			ClientName:          domainclient.Pi,
			FlagName:            flag,
			Instructions:        "",
			ReplaceSystemPrompt: false,
			Tools:               mo.None[[]string](),
			ExcludeTools:        mo.None[[]string](),
		})

		// Assert reserved flag is rejected with clear --<flag> message.
		require.Error(t, err, "expected reserved flag %q to be rejected", flag)
		require.ErrorContains(t, err, "--"+flag)
	}
}

// TestRenderExtensionOutput verifies line-1 ownership marker, JSON config embedding, and special character escaping.
func TestRenderExtensionOutput(t *testing.T) {
	t.Parallel()

	// Arrange spec with special characters, quotes, backticks, newlines, and Unicode.
	store := NewStore("")
	spec := piuc.ExtensionSpec{
		BinaryPath:          `/opt/my "bin"/subfleet`,
		ClientName:          domainclient.Pi,
		FlagName:            "subfleet",
		Instructions:        "Line 1\nLine 2 with `backticks`, \"quotes\", and \u2603",
		ReplaceSystemPrompt: true,
		Tools:               mo.Some([]string{"read", "mcp__subfleet__*"}),
		ExcludeTools:        mo.Some([]string{"bash"}),
	}

	// Act: render extension bytes.
	rendered, err := store.RenderExtension(spec)
	require.NoError(t, err)
	text := string(rendered)

	// Assert line 1 is the exact ownership marker.
	firstLine, _, found := strings.Cut(text, "\n")
	require.True(t, found)
	require.Equal(t, "// managed by subfleet setup; do not edit manually", firstLine)

	// Assert only node:child_process is imported.
	require.Contains(t, text, `import { spawn } from "node:child_process";`)

	// Assert embedded JSON config parses cleanly back to expected values.
	const prefix = "const CONFIG = "
	idx := strings.Index(text, prefix)
	require.Positive(t, idx)
	after := text[idx+len(prefix):]
	jsonLine, _, ok := strings.Cut(after, ";\n")
	require.True(t, ok)

	var cfg extensionConfigWire
	require.NoError(t, json.Unmarshal([]byte(jsonLine), &cfg))
	require.Equal(t, spec.BinaryPath, cfg.Binary)
	require.Equal(t, domainclient.Pi, cfg.ClientName)
	require.Equal(t, spec.FlagName, cfg.FlagName)
	require.Equal(t, spec.Instructions, cfg.Instructions)
	require.True(t, cfg.ReplaceSystemPrompt)
	require.True(t, cfg.HasTools)
	require.Equal(t, []string{"read", "mcp__subfleet__*"}, cfg.Tools)
	require.Equal(t, []string{"bash"}, cfg.ExcludeTools)

	// Assert deterministic rendering on repeated calls.
	rendered2, err := store.RenderExtension(spec)
	require.NoError(t, err)
	require.Equal(t, rendered, rendered2)
}

// TestPlanMCPInstallAndUninstall verifies mcp.json planning, key preservation, idempotency, and error handling.
func TestPlanMCPInstallAndUninstall(t *testing.T) {
	t.Parallel()

	store := NewStore("")
	spec := piuc.MCPServerSpec{
		ServerKey:      "subfleet",
		Command:        "/usr/local/bin/subfleet",
		Args:           []string{"mcp", "--managed-by-hooks"},
		Exposure:       "direct",
		TimeoutSeconds: 3600,
	}

	t.Run("create new mcp.json and verify idempotent re-run", func(t *testing.T) {
		t.Parallel()

		// Arrange non-existent mcp.json path.
		path := filepath.Join(t.TempDir(), "mcp.json")

		// Act: plan install for missing file.
		plan, err := store.PlanMCPInstall(path, spec)
		require.NoError(t, err)

		// Assert create action with expected mcpServers.subfleet fields.
		require.Equal(t, setupuc.ActionCreate, plan.Action)
		var parsed struct {
			MCPServers map[string]mcpServerEntry `json:"mcpServers"`
		}
		require.NoError(t, json.Unmarshal(plan.Content, &parsed))
		entry, ok := parsed.MCPServers["subfleet"]
		require.True(t, ok)
		require.Equal(t, spec.Command, entry.Command)
		require.Equal(t, "direct", entry.Exposure)
		require.Equal(t, 3600, entry.TimeoutSeconds)

		// Arrange: write planned file to disk and plan again.
		require.NoError(t, os.WriteFile(path, plan.Content, 0o600))
		plan2, err := store.PlanMCPInstall(path, spec)
		require.NoError(t, err)
		require.Equal(t, setupuc.ActionUnchanged, plan2.Action)
	})

	t.Run("preserve schema, top-level keys, and other mcpServers on install and uninstall", func(t *testing.T) {
		t.Parallel()

		// Arrange existing mcp.json with $schema, extra top-level key, and another server.
		path := filepath.Join(t.TempDir(), "mcp.json")
		initial := `{
  "$schema": "https://example.com/mcp.schema.json",
  "customKey": true,
  "mcpServers": {
    "other": {
      "command": "/usr/bin/other",
      "args": ["serve"]
    }
  }
}
`
		require.NoError(t, os.WriteFile(path, []byte(initial), 0o600))

		// Act: plan install and write result.
		installPlan, err := store.PlanMCPInstall(path, spec)
		require.NoError(t, err)
		require.Equal(t, setupuc.ActionUpdate, installPlan.Action)
		require.NoError(t, os.WriteFile(path, installPlan.Content, 0o600))

		// Assert existing keys preserved alongside subfleet.
		var installed map[string]any
		require.NoError(t, json.Unmarshal(installPlan.Content, &installed))
		require.Equal(t, "https://example.com/mcp.schema.json", installed["$schema"])
		require.Equal(t, true, installed["customKey"])
		servers := installed["mcpServers"].(map[string]any)
		require.Contains(t, servers, "other")
		require.Contains(t, servers, "subfleet")

		// Act: plan uninstall and write result.
		uninstallPlan, err := store.PlanMCPUninstall(path, "subfleet")
		require.NoError(t, err)
		require.Equal(t, setupuc.ActionUpdate, uninstallPlan.Action)
		require.NoError(t, os.WriteFile(path, uninstallPlan.Content, 0o600))

		// Assert only subfleet was removed and repeated uninstall is unchanged.
		var afterUninstall map[string]any
		require.NoError(t, json.Unmarshal(uninstallPlan.Content, &afterUninstall))
		require.Equal(t, "https://example.com/mcp.schema.json", afterUninstall["$schema"])
		require.Equal(t, true, afterUninstall["customKey"])
		afterServers := afterUninstall["mcpServers"].(map[string]any)
		require.Contains(t, afterServers, "other")
		require.NotContains(t, afterServers, "subfleet")

		repeatPlan, err := store.PlanMCPUninstall(path, "subfleet")
		require.NoError(t, err)
		require.Equal(t, setupuc.ActionUnchanged, repeatPlan.Action)
	})

	t.Run("uninstall on missing file or missing mcpServers returns unchanged", func(t *testing.T) {
		t.Parallel()

		// Act & Assert missing file returns unchanged.
		missingPath := filepath.Join(t.TempDir(), "missing.json")
		plan, err := store.PlanMCPUninstall(missingPath, "subfleet")
		require.NoError(t, err)
		require.Equal(t, setupuc.ActionUnchanged, plan.Action)

		// Act & Assert file without mcpServers returns unchanged.
		noServersPath := filepath.Join(t.TempDir(), "no-servers.json")
		require.NoError(t, os.WriteFile(noServersPath, []byte(`{"$schema":"x"}`), 0o600))
		plan, err = store.PlanMCPUninstall(noServersPath, "subfleet")
		require.NoError(t, err)
		require.Equal(t, setupuc.ActionUnchanged, plan.Action)
	})

	t.Run("rejects malformed JSON, null root, non-object root, and null or non-object mcpServers", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			name string
			body string
		}{
			{name: "malformed", body: `{invalid`},
			{name: "null root", body: `null`},
			{name: "array root", body: `[]`},
			{name: "null mcpServers", body: `{"mcpServers":null}`},
			{name: "array mcpServers", body: `{"mcpServers":[]}`},
		}

		for _, tc := range cases {
			path := filepath.Join(t.TempDir(), tc.name+".json")
			require.NoError(t, os.WriteFile(path, []byte(tc.body), 0o600))

			_, installErr := store.PlanMCPInstall(path, spec)
			require.Error(t, installErr, "install case %s", tc.name)

			_, uninstallErr := store.PlanMCPUninstall(path, "subfleet")
			require.Error(t, uninstallErr, "uninstall case %s", tc.name)
		}
	})
}

// TestInspectFile verifies absent, regular, and symlink detection using os.Lstat.
func TestInspectFile(t *testing.T) {
	t.Parallel()

	store := NewStore("")
	dir := t.TempDir()

	// Act & Assert missing path.
	state, err := store.InspectFile(filepath.Join(dir, "missing.ts"))
	require.NoError(t, err)
	require.False(t, state.Exists)
	require.False(t, state.Regular)

	// Act & Assert regular file.
	regPath := filepath.Join(dir, "regular.ts")
	require.NoError(t, os.WriteFile(regPath, []byte("hello"), 0o600))
	state, err = store.InspectFile(regPath)
	require.NoError(t, err)
	require.True(t, state.Exists)
	require.True(t, state.Regular)
	require.Equal(t, []byte("hello"), state.Content)

	// Act & Assert symlink is reported as existing and non-regular.
	linkPath := filepath.Join(dir, "link.ts")
	require.NoError(t, os.Symlink(regPath, linkPath))
	state, err = store.InspectFile(linkPath)
	require.NoError(t, err)
	require.True(t, state.Exists)
	require.False(t, state.Regular)
	require.Nil(t, state.Content)
}
