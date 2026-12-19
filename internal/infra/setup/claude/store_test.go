//go:build !integration

package claude

import (
	"encoding/json/v2"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	claudeuc "github.com/n-r-w/subfleet/internal/usecase/setup/claude"
)

func testMCPSpec(binaryPath string) claudeuc.MCPServerSpec {
	return claudeuc.MCPServerSpec{
		Transport:  "stdio",
		Command:    binaryPath,
		Args:       []string{"mcp", "--managed-by-hooks"},
		TimeoutMs:  3600000,
		AlwaysLoad: true,
	}
}

func testHooksInstallSpec(binaryPath string) claudeuc.HooksInstallSpec {
	return claudeuc.HooksInstallSpec{
		Hooks: []claudeuc.HookSpec{
			{
				EventKey:    "SessionStart",
				Matcher:     "",
				BinaryPath:  binaryPath,
				Args:        []string{"hook", "claude", "session-start", "--managed-by-hooks"},
				Timeout:     10,
				MatchSubcmd: " hook claude session-start",
			},
			{
				EventKey:    "PostToolUse",
				Matcher:     "^mcp__subfleet__.*",
				BinaryPath:  binaryPath,
				Args:        []string{"hook", "claude", "post-tool"},
				Timeout:     10,
				MatchSubcmd: " hook claude post-tool",
			},
		},
	}
}

func testHooksUninstallSpec() claudeuc.HooksUninstallSpec {
	return claudeuc.HooksUninstallSpec{
		Events: []claudeuc.HookEventMatch{
			{EventKey: "SessionStart", MatchSubcmd: " hook claude session-start"},
			{EventKey: "PostToolUse", MatchSubcmd: " hook claude post-tool"},
		},
	}
}

// TestPlanMCPInstallAndUninstall verifies .claude.json install, idempotency, preservation of unrelated keys,
// uninstall cleanup, and rejection of null or non-object JSON.
func TestPlanMCPInstallAndUninstall(t *testing.T) {
	t.Parallel()

	t.Run("preserves unrelated keys and servers, is idempotent, and uninstalls cleanly", func(t *testing.T) {
		t.Parallel()

		// Arrange existing .claude.json with unrelated top-level keys and another MCP server.
		existing := []byte(`{
  "machineID": "abc-123",
  "projects": {"/work": {"allowedTools": []}},
  "userID": "user-1",
  "mcpServers": {
    "other": {"type": "stdio", "command": "/bin/other", "args": []}
  }
}
`)

		// Act: install subfleet MCP server.
		plan, err := planMCPInstall(".claude.json", existing, true, testMCPSpec("/usr/local/bin/subfleet"))

		// Assert: subfleet entry is written and unrelated data is preserved.
		require.NoError(t, err)
		require.True(t, plan.Existed)
		require.True(t, plan.Changed)

		var parsed map[string]any
		require.NoError(t, json.Unmarshal(plan.Updated, &parsed))
		require.Equal(t, "abc-123", parsed["machineID"])
		require.Equal(t, "user-1", parsed["userID"])
		require.Contains(t, parsed, "projects")
		servers, ok := parsed["mcpServers"].(map[string]any)
		require.True(t, ok)
		require.Contains(t, servers, "other")
		subfleet, ok := servers["subfleet"].(map[string]any)
		require.True(t, ok)
		require.Equal(t, "stdio", subfleet["type"])
		require.Equal(t, "/usr/local/bin/subfleet", subfleet["command"])
		require.Equal(t, []any{"mcp", "--managed-by-hooks"}, subfleet["args"])
		require.EqualValues(t, 3600000, subfleet["timeout"])
		require.Equal(t, true, subfleet["alwaysLoad"])

		// Act & Assert: second install with identical bytes is unchanged.
		second, err := planMCPInstall(".claude.json", plan.Updated, true, testMCPSpec("/usr/local/bin/subfleet"))
		require.NoError(t, err)
		require.False(t, second.Changed)

		// Act & Assert: uninstall removes only subfleet and preserves other keys/servers.
		removed, err := planMCPUninstall(".claude.json", plan.Updated, true)
		require.NoError(t, err)
		require.True(t, removed.Changed)
		var afterUninstall map[string]any
		require.NoError(t, json.Unmarshal(removed.Updated, &afterUninstall))
		require.Equal(t, "abc-123", afterUninstall["machineID"])
		afterServers, ok := afterUninstall["mcpServers"].(map[string]any)
		require.True(t, ok)
		require.Contains(t, afterServers, "other")
		require.NotContains(t, afterServers, "subfleet")

		// Act & Assert: second uninstall reports unchanged.
		removedAgain, err := planMCPUninstall(".claude.json", removed.Updated, true)
		require.NoError(t, err)
		require.False(t, removedAgain.Changed)
	})

	t.Run("missing file on uninstall reports unchanged", func(t *testing.T) {
		t.Parallel()

		// Act & Assert missing file returns Existed=false, Changed=false.
		plan, err := planMCPUninstall(".claude.json", nil, false)
		require.NoError(t, err)
		require.False(t, plan.Existed)
		require.False(t, plan.Changed)
	})

	t.Run("rejects null and non-object JSON without panicking", func(t *testing.T) {
		t.Parallel()

		// Arrange malformed, null, and non-object JSON inputs.
		badInputs := []struct {
			name string
			raw  string
		}{
			{name: "null root", raw: "null"},
			{name: "array root", raw: "[]"},
			{name: "null mcpServers", raw: `{"mcpServers": null}`},
			{name: "array mcpServers", raw: `{"mcpServers": []}`},
		}
		// Act & Assert both install and uninstall reject each invalid input.
		for _, tc := range badInputs {
			t.Run("install/"+tc.name, func(t *testing.T) {
				t.Parallel()
				_, err := planMCPInstall(".claude.json", []byte(tc.raw), true, testMCPSpec("/bin/subfleet"))
				require.Error(t, err)
			})
			t.Run("uninstall/"+tc.name, func(t *testing.T) {
				t.Parallel()
				_, err := planMCPUninstall(".claude.json", []byte(tc.raw), true)
				require.Error(t, err)
			})
		}
	})
}

// TestPlanHooksInstallAndUninstall verifies settings.json hook merging, shell quoting, in-place updates,
// preservation of unrelated settings/hooks/handlers, uninstall cleanup, and null guards.
func TestPlanHooksInstallAndUninstall(t *testing.T) {
	t.Parallel()

	t.Run("preserves unrelated settings, events, groups, and mixed handlers", func(t *testing.T) {
		t.Parallel()

		// Arrange settings.json with unrelated keys, unrelated events, and a mixed SessionStart group.
		existing := []byte(`{
  "env": {"FOO": "bar"},
  "permissions": {"allow": ["Read"]},
  "model": "sonnet",
  "hooks": {
    "PreToolUse": [
      {"matcher": "Bash", "hooks": [{"type": "command", "command": "/bin/audit", "timeout": 5}]}
    ],
    "SessionStart": [
      {
        "hooks": [
          {"type": "command", "command": "/bin/user-start", "timeout": 5},
          {"type": "command", "command": "/old/subfleet hook claude session-start --managed-by-hooks", "timeout": 10}
        ]
      }
    ]
  }
}
`)

		// Act: install with a binary path containing spaces.
		plan, err := planHooksInstall("settings.json", existing, true, testHooksInstallSpec("/opt/my tools/subfleet"))

		// Assert: unrelated settings and user hooks are preserved, Subfleet hooks are upserted with quoting.
		require.NoError(t, err)
		require.True(t, plan.Changed)

		var parsed map[string]any
		require.NoError(t, json.Unmarshal(plan.Updated, &parsed))
		require.Equal(t, "sonnet", parsed["model"])
		require.Contains(t, parsed, "env")
		require.Contains(t, parsed, "permissions")
		require.NotContains(t, parsed, "agent")

		hooks, ok := parsed["hooks"].(map[string]any)
		require.True(t, ok)
		require.Contains(t, hooks, "PreToolUse")

		ssGroups, ok := hooks["SessionStart"].([]any)
		require.True(t, ok)
		require.Len(t, ssGroups, 2)
		userGroup, ok := ssGroups[0].(map[string]any)
		require.True(t, ok)
		require.Len(t, userGroup["hooks"], 1)
		subfleetGroup, ok := ssGroups[1].(map[string]any)
		require.True(t, ok)
		require.NotContains(t, subfleetGroup, "matcher")
		subfleetHandlers, ok := subfleetGroup["hooks"].([]any)
		require.True(t, ok)
		require.Len(t, subfleetHandlers, 1)
		require.Equal(
			t,
			`'/opt/my tools/subfleet' hook claude session-start --managed-by-hooks`,
			subfleetHandlers[0].(map[string]any)["command"],
		)

		ptGroups, ok := hooks["PostToolUse"].([]any)
		require.True(t, ok)
		require.Len(t, ptGroups, 1)
		ptGroup := ptGroups[0].(map[string]any)
		require.Equal(t, "^mcp__subfleet__.*", ptGroup["matcher"])

		// Act & Assert: second install with identical binary is unchanged.
		second, err := planHooksInstall(
			"settings.json",
			plan.Updated,
			true,
			testHooksInstallSpec("/opt/my tools/subfleet"),
		)
		require.NoError(t, err)
		require.False(t, second.Changed)

		// Act & Assert: install with new binary updates Subfleet group in-place without duplicating.
		updatedBin, err := planHooksInstall(
			"settings.json",
			plan.Updated,
			true,
			testHooksInstallSpec("/usr/bin/subfleet"),
		)
		require.NoError(t, err)
		require.True(t, updatedBin.Changed)
		var parsedUpdated map[string]any
		require.NoError(t, json.Unmarshal(updatedBin.Updated, &parsedUpdated))
		updatedSS := parsedUpdated["hooks"].(map[string]any)["SessionStart"].([]any)
		require.Len(t, updatedSS, 2)
		require.Equal(
			t,
			`/usr/bin/subfleet hook claude session-start --managed-by-hooks`,
			updatedSS[1].(map[string]any)["hooks"].([]any)[0].(map[string]any)["command"],
		)

		// Act & Assert: uninstall strips only Subfleet hooks and preserves user hooks & settings.
		uninstalled, err := planHooksUninstall("settings.json", updatedBin.Updated, true, testHooksUninstallSpec())
		require.NoError(t, err)
		require.True(t, uninstalled.Changed)
		var afterUninstall map[string]any
		require.NoError(t, json.Unmarshal(uninstalled.Updated, &afterUninstall))
		require.Equal(t, "sonnet", afterUninstall["model"])
		afterHooks := afterUninstall["hooks"].(map[string]any)
		require.Contains(t, afterHooks, "PreToolUse")
		require.NotContains(t, afterHooks, "PostToolUse")
		require.Len(t, afterHooks["SessionStart"].([]any), 1)
	})

	t.Run("uninstall removes empty hooks key while keeping other settings", func(t *testing.T) {
		t.Parallel()

		// Arrange settings.json containing only env and Subfleet hooks.
		installed, err := planHooksInstall(
			"settings.json",
			[]byte(`{"env": {"A": "1"}}`),
			true,
			testHooksInstallSpec("/usr/bin/subfleet"),
		)
		require.NoError(t, err)

		// Act: uninstall Subfleet hooks.
		uninstalled, err := planHooksUninstall("settings.json", installed.Updated, true, testHooksUninstallSpec())

		// Assert: hooks key is deleted and env remains.
		require.NoError(t, err)
		require.True(t, uninstalled.Changed)
		var parsed map[string]any
		require.NoError(t, json.Unmarshal(uninstalled.Updated, &parsed))
		require.Contains(t, parsed, "env")
		require.NotContains(t, parsed, "hooks")
	})

	t.Run("rejects null and malformed JSON without panicking", func(t *testing.T) {
		t.Parallel()

		// Arrange malformed, null, and non-object JSON inputs.
		badInputs := []struct {
			name string
			raw  string
		}{
			{name: "null root", raw: "null"},
			{name: "array root", raw: "[]"},
			{name: "null hooks", raw: `{"hooks": null}`},
			{name: "array hooks", raw: `{"hooks": []}`},
			{name: "non-array event", raw: `{"hooks": {"SessionStart": {}}}`},
			{name: "null group in event", raw: `{"hooks": {"SessionStart": [null]}}`},
		}
		// Act & Assert both install and uninstall reject each invalid input.
		for _, tc := range badInputs {
			t.Run("install/"+tc.name, func(t *testing.T) {
				t.Parallel()
				_, err := planHooksInstall("settings.json", []byte(tc.raw), true, testHooksInstallSpec("/bin/subfleet"))
				require.Error(t, err)
			})
			t.Run("uninstall/"+tc.name, func(t *testing.T) {
				t.Parallel()
				_, err := planHooksUninstall("settings.json", []byte(tc.raw), true, testHooksUninstallSpec())
				require.Error(t, err)
			})
		}
	})
}

// TestDecodeSettingsAndRenderAgent verifies DecodeSettings and RenderAgent bridge usecase DTOs to infra/claude.
func TestDecodeSettingsAndRenderAgent(t *testing.T) {
	t.Parallel()

	// Arrange a Store and raw JSON client settings.
	store := NewStore("")
	raw := []byte(
		`{"description":"Lead","tools":["Read"],"disallowed_tools":["Bash"],` +
			`"model":"opus","effort":"high","permission_mode":"plan"}`,
	)

	// Act: decode settings and render agent definition.
	settings, err := store.DecodeSettings(mo.Some(raw))
	require.NoError(t, err)
	rendered, err := store.RenderAgent(claudeuc.AgentRenderSpec{
		Name:            "lead",
		Description:     settings.Description,
		Tools:           settings.Tools,
		DisallowedTools: settings.DisallowedTools,
		Model:           settings.Model,
		Effort:          settings.Effort,
		PermissionMode:  settings.PermissionMode,
		OwnershipMarker: "<!-- managed by subfleet setup; do not edit manually -->",
		Body:            "Coordinate subagents.",
	})

	// Assert rendered frontmatter starts with --- on line 1, enforces Agent in disallowedTools, and includes marker/body.
	require.NoError(t, err)
	text := string(rendered)
	require.True(t, len(text) > 0 && text[:4] == "---\n")
	require.Contains(t, text, "name: lead\n")
	require.Contains(t, text, "description: Lead\n")
	require.Contains(t, text, "- Bash\n")
	require.Contains(t, text, "- Agent\n")
	require.Contains(t, text, "model: opus\n")
	require.Contains(t, text, "effort: high\n")
	require.Contains(t, text, "permissionMode: plan\n")
	require.Contains(t, text, "<!-- managed by subfleet setup; do not edit manually -->\n")
	require.Contains(t, text, "Coordinate subagents.\n")
}
