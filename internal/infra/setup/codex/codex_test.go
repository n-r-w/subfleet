//go:build !integration

package codex

import (
	"bytes"
	"encoding/json/v2"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	codexuc "github.com/n-r-w/subfleet/internal/usecase/setup/codex"
)

const testProfileOwnershipMarker = "# managed by subfleet setup; do not edit manually"

// TestRenderProfile verifies valid TOML round-trip rendering for minimal and full profiles.
func TestRenderProfile(t *testing.T) {
	t.Parallel()

	store := NewStore("")

	t.Run("renders minimal profile with ownership marker and agents disabled", func(t *testing.T) {
		t.Parallel()

		// Act render a profile with no body and no optional client settings.
		rendered, err := store.RenderProfile(codexuc.ProfileSpec{
			OwnershipMarker: testProfileOwnershipMarker,
			Settings: codexuc.Settings{
				SandboxMode:    mo.None[string](),
				ApprovalPolicy: mo.None[string](),
				WebSearch:      mo.None[string](),
				ShellTool:      mo.None[bool](),
			},
		})
		require.NoError(t, err)

		// Assert first line is ownership marker and TOML parses cleanly.
		firstLine, _, _ := strings.Cut(string(rendered), "\n")
		require.Equal(t, testProfileOwnershipMarker, firstLine)

		var parsed map[string]any
		require.NoError(t, toml.Unmarshal(rendered, &parsed))
		agents, ok := parsed["agents"].(map[string]any)
		require.True(t, ok)
		require.Equal(t, false, agents["enabled"])
		require.NotContains(t, parsed, "developer_instructions")
		require.NotContains(t, parsed, "sandbox_mode")
		require.NotContains(t, parsed, "approval_policy")
		require.NotContains(t, parsed, "web_search")
		require.NotContains(t, parsed, "features")
	})

	t.Run("renders full profile with shell_tool false", func(t *testing.T) {
		t.Parallel()

		// Act render and parse back with go-toml/v2.
		rendered, err := store.RenderProfile(codexuc.ProfileSpec{
			OwnershipMarker: testProfileOwnershipMarker,
			Settings: codexuc.Settings{
				SandboxMode:    mo.Some("read-only"),
				ApprovalPolicy: mo.Some("on-request"),
				WebSearch:      mo.Some("cached"),
				ShellTool:      mo.Some(false),
			},
		})
		require.NoError(t, err)

		var parsed map[string]any
		require.NoError(t, toml.Unmarshal(rendered, &parsed))

		// Assert all fields round-trip identically.
		require.NotContains(t, parsed, "developer_instructions")
		require.Equal(t, "read-only", parsed["sandbox_mode"])
		require.Equal(t, "on-request", parsed["approval_policy"])
		require.Equal(t, "cached", parsed["web_search"])
		agents, ok := parsed["agents"].(map[string]any)
		require.True(t, ok)
		require.Equal(t, false, agents["enabled"])
		features, ok := parsed["features"].(map[string]any)
		require.True(t, ok)
		require.Equal(t, false, features["shell_tool"])
	})
}

func testHooksInstallSpec(binaryPath string) codexuc.HooksSpec {
	return codexuc.HooksSpec{
		Events: []codexuc.HookEventSpec{
			{
				EventKey:    "SessionStart",
				MatchSubcmd: " hook codex session-start",
				Group: codexuc.HookGroupSpec{
					Matcher: "",
					Hooks: []codexuc.HookCommandSpec{
						{
							BinaryPath:             binaryPath,
							Args:                   []string{"hook", "codex", "session-start", "--managed-by-hooks"},
							Timeout:                10,
							AdditionalContextLimit: mo.Some(0),
						},
					},
				},
			},
			{
				EventKey:    "PostToolUse",
				MatchSubcmd: " hook codex post-tool",
				Group: codexuc.HookGroupSpec{
					Matcher: "^mcp__subfleet__",
					Hooks: []codexuc.HookCommandSpec{
						{
							BinaryPath:             binaryPath,
							Args:                   []string{"hook", "codex", "post-tool"},
							Timeout:                10,
							AdditionalContextLimit: mo.None[int](),
						},
					},
				},
			},
			{
				EventKey:    "PreToolUse",
				MatchSubcmd: " hook codex pre-tool",
				Group: codexuc.HookGroupSpec{
					Matcher: "^(send_message_to_user_async|request_user_input_async)$",
					Hooks: []codexuc.HookCommandSpec{
						{
							BinaryPath:             binaryPath,
							Args:                   []string{"hook", "codex", "pre-tool"},
							Timeout:                10,
							AdditionalContextLimit: mo.None[int](),
						},
					},
				},
			},
		},
	}
}

func testHooksUninstallSpec() codexuc.HooksSpec {
	return codexuc.HooksSpec{
		Events: []codexuc.HookEventSpec{
			{EventKey: "SessionStart", MatchSubcmd: " hook codex session-start", Group: codexuc.HookGroupSpec{}},
			{EventKey: "PostToolUse", MatchSubcmd: " hook codex post-tool", Group: codexuc.HookGroupSpec{}},
			{EventKey: "PreToolUse", MatchSubcmd: " hook codex pre-tool", Group: codexuc.HookGroupSpec{}},
		},
	}
}

// TestHooksPlanInstallAndUninstall verifies hooks.json install, in-place upgrade, append, and uninstall behavior.
func TestHooksPlanInstallAndUninstall(t *testing.T) {
	t.Parallel()

	t.Run("creates clean hooks.json with shell-quoted binary path and is idempotent", func(t *testing.T) {
		t.Parallel()

		// Arrange a binary path containing spaces.
		binPath := "/opt/my tools/subfleet"

		// Act plan install on missing file.
		plan, err := planHooksInstall("hooks.json", nil, false, testHooksInstallSpec(binPath))
		require.NoError(t, err)
		require.True(t, plan.Changed)

		// Assert expected Codex hooks.json schema and parameters.
		var doc struct {
			Hooks map[string][]struct {
				Matcher string `json:"matcher"`
				Hooks   []struct {
					Type                   string `json:"type"`
					Command                string `json:"command"`
					Timeout                int    `json:"timeout"`
					AdditionalContextLimit *int   `json:"additionalContextLimit"`
				} `json:"hooks"`
			} `json:"hooks"`
		}
		require.NoError(t, json.Unmarshal(plan.Updated, &doc))
		require.Len(t, doc.Hooks["SessionStart"], 1)
		ss := doc.Hooks["SessionStart"][0]
		require.Empty(t, ss.Matcher)
		require.Len(t, ss.Hooks, 1)
		require.Equal(t, "command", ss.Hooks[0].Type)
		require.Equal(t, "'/opt/my tools/subfleet' hook codex session-start --managed-by-hooks", ss.Hooks[0].Command)
		require.Equal(t, 10, ss.Hooks[0].Timeout)
		require.NotNil(t, ss.Hooks[0].AdditionalContextLimit)
		require.Equal(t, 0, *ss.Hooks[0].AdditionalContextLimit)

		require.Len(t, doc.Hooks["PostToolUse"], 1)
		pt := doc.Hooks["PostToolUse"][0]
		require.Equal(t, "^mcp__subfleet__", pt.Matcher)
		require.Len(t, pt.Hooks, 1)
		require.Equal(t, "command", pt.Hooks[0].Type)
		require.Equal(t, "'/opt/my tools/subfleet' hook codex post-tool", pt.Hooks[0].Command)
		require.Equal(t, 10, pt.Hooks[0].Timeout)
		require.Nil(t, pt.Hooks[0].AdditionalContextLimit)

		require.Len(t, doc.Hooks["PreToolUse"], 1)
		pre := doc.Hooks["PreToolUse"][0]
		require.Equal(t, "^(send_message_to_user_async|request_user_input_async)$", pre.Matcher)
		require.Len(t, pre.Hooks, 1)
		require.Equal(t, "command", pre.Hooks[0].Type)
		require.Equal(t, "'/opt/my tools/subfleet' hook codex pre-tool", pre.Hooks[0].Command)
		require.Equal(t, 10, pre.Hooks[0].Timeout)
		require.Nil(t, pre.Hooks[0].AdditionalContextLimit)

		// Act & Assert re-planning on the rendered bytes reports unchanged and byte-identical output.
		plan2, err := planHooksInstall("hooks.json", plan.Updated, true, testHooksInstallSpec(binPath))
		require.NoError(t, err)
		require.False(t, plan2.Changed)
		require.True(t, bytes.Equal(plan.Updated, plan2.Updated))
	})

	t.Run(
		"preserves unrelated keys and updates existing subfleet group in-place without shifting indices",
		func(t *testing.T) {
			t.Parallel()

			// Arrange hooks.json with top-level extra key, another event, Subfleet at index 0, and third-party at index 1.
			existing := []byte(`{
  "extraTop": "keep-me",
  "hooks": {
    "Stop": [{"hooks": [{"type": "command", "command": "echo stop", "timeout": 5}]}],
    "PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "echo pre", "timeout": 5}]}],
    "SessionStart": [
      {"hooks": [{
        "type": "command",
        "command": "/old/subfleet hook codex session-start --managed-by-hooks",
        "timeout": 10
      }]},
      {"hooks": [{"type": "command", "command": "echo third-party", "timeout": 5}]},
      {"hooks": [{"type": "command", "command": "/dup/subfleet hook codex session-start", "timeout": 10}]}
    ],
    "PostToolUse": [
      {"matcher": "Bash", "hooks": [{"type": "command", "command": "echo bash-post", "timeout": 5}]}
    ]
  }
}`)

			// Act plan install with upgraded binary path.
			plan, err := planHooksInstall("hooks.json", existing, true, testHooksInstallSpec("/new/subfleet"))
			require.NoError(t, err)
			require.True(t, plan.Changed)

			// Assert Subfleet SessionStart updated in-place at index 0, duplicate dropped, third-party stayed at index 1,
			// PostToolUse and PreToolUse appended after third-party entries, and unrelated keys/events preserved.
			var parsed map[string]any
			require.NoError(t, json.Unmarshal(plan.Updated, &parsed))
			require.Equal(t, "keep-me", parsed["extraTop"])
			hooksMap := parsed["hooks"].(map[string]any)
			require.Contains(t, hooksMap, "Stop")

			ssGroups := hooksMap["SessionStart"].([]any)
			require.Len(t, ssGroups, 2)
			ss0Hooks := ssGroups[0].(map[string]any)["hooks"].([]any)
			require.Equal(
				t,
				"/new/subfleet hook codex session-start --managed-by-hooks",
				ss0Hooks[0].(map[string]any)["command"],
			)
			ss1Hooks := ssGroups[1].(map[string]any)["hooks"].([]any)
			require.Equal(t, "echo third-party", ss1Hooks[0].(map[string]any)["command"])

			ptGroups := hooksMap["PostToolUse"].([]any)
			require.Len(t, ptGroups, 2)
			require.Equal(t, "Bash", ptGroups[0].(map[string]any)["matcher"])
			require.Equal(t, "^mcp__subfleet__", ptGroups[1].(map[string]any)["matcher"])

			preGroups := hooksMap["PreToolUse"].([]any)
			require.Len(t, preGroups, 2)
			require.Equal(t, "Bash", preGroups[0].(map[string]any)["matcher"])
			require.Equal(
				t,
				"^(send_message_to_user_async|request_user_input_async)$",
				preGroups[1].(map[string]any)["matcher"],
			)
		},
	)

	t.Run(
		"uninstall removes subfleet entries cleanly including mixed groups and empty hooks object",
		func(t *testing.T) {
			t.Parallel()

			// Arrange hooks.json with only Subfleet hooks plus an unrelated top-level key.
			onlySubfleet := []byte(`{
  "extraTop": true,
  "hooks": {
    "SessionStart": [
      {"hooks": [{
        "type": "command",
        "command": "/bin/subfleet hook codex session-start --managed-by-hooks",
        "timeout": 10
      }]}
    ],
    "PostToolUse": [
      {
        "matcher": "^mcp__subfleet__",
        "hooks": [{"type": "command", "command": "/bin/subfleet hook codex post-tool", "timeout": 10}]
      }
    ],
    "PreToolUse": [
      {
        "matcher": "^(send_message_to_user_async|request_user_input_async)$",
        "hooks": [{"type": "command", "command": "/bin/subfleet hook codex pre-tool", "timeout": 10}]
      }
    ]
  }
}`)

			// Act plan uninstall.
			plan, err := planHooksUninstall("hooks.json", onlySubfleet, true, testHooksUninstallSpec())
			require.NoError(t, err)
			require.True(t, plan.Changed)

			// Assert empty event arrays and empty "hooks" object are removed while unrelated top-level key remains.
			var parsed map[string]any
			require.NoError(t, json.Unmarshal(plan.Updated, &parsed))
			require.Equal(t, true, parsed["extraTop"])
			require.NotContains(t, parsed, "hooks")

			// Arrange a mixed group with Subfleet and third-party handlers in the same matcher group.
			mixed := []byte(`{
  "hooks": {
    "SessionStart": [
      {
        "matcher": "startup",
        "hooks": [
          {"type": "command", "command": "/bin/subfleet hook codex session-start --managed-by-hooks", "timeout": 10},
          {"type": "command", "command": "echo keep-me", "timeout": 5}
        ]
      }
    ]
  }
}`)

			// Act plan uninstall on mixed group.
			mixedPlan, err := planHooksUninstall("hooks.json", mixed, true, testHooksUninstallSpec())
			require.NoError(t, err)
			require.True(t, mixedPlan.Changed)

			// Assert only Subfleet handler was removed while third-party handler and matcher remain intact.
			var mixedParsed map[string]any
			require.NoError(t, json.Unmarshal(mixedPlan.Updated, &mixedParsed))
			ssGroups := mixedParsed["hooks"].(map[string]any)["SessionStart"].([]any)
			require.Len(t, ssGroups, 1)
			group := ssGroups[0].(map[string]any)
			require.Equal(t, "startup", group["matcher"])
			handlers := group["hooks"].([]any)
			require.Len(t, handlers, 1)
			require.Equal(t, "echo keep-me", handlers[0].(map[string]any)["command"])
		},
	)

	t.Run("null JSON document and null hooks object return error without panicking", func(t *testing.T) {
		t.Parallel()

		// Arrange literal null root and null hooks object inputs.
		topNull := []byte("null\n")
		hooksNull := []byte(`{"hooks": null}`)

		// Act: attempt install and uninstall against null JSON values.
		_, errTopInstall := planHooksInstall(
			"hooks.json",
			topNull,
			true,
			testHooksInstallSpec("/usr/local/bin/subfleet"),
		)
		_, errHooksInstall := planHooksInstall(
			"hooks.json",
			hooksNull,
			true,
			testHooksInstallSpec("/usr/local/bin/subfleet"),
		)
		_, errTopUninstall := planHooksUninstall("hooks.json", topNull, true, testHooksUninstallSpec())
		_, errHooksUninstall := planHooksUninstall("hooks.json", hooksNull, true, testHooksUninstallSpec())

		// Assert all four operations reject null values without panicking.
		require.ErrorContains(t, errTopInstall, "expected object, got null")
		require.ErrorContains(t, errHooksInstall, "expected object, got null")
		require.ErrorContains(t, errTopUninstall, "expected object, got null")
		require.ErrorContains(t, errHooksUninstall, "expected object, got null")
	})

	t.Run("rejects malformed JSON and handles missing hooks key cleanly", func(t *testing.T) {
		t.Parallel()

		// Act & Assert malformed JSON and wrong types fail on install and uninstall.
		_, err := planHooksInstall("hooks.json", []byte("{invalid"), true, testHooksInstallSpec("/bin/subfleet"))
		require.Error(t, err)
		_, err = planHooksInstall(
			"hooks.json",
			[]byte(`{"hooks": "not-a-map"}`),
			true,
			testHooksInstallSpec("/bin/subfleet"),
		)
		require.Error(t, err)
		_, err = planHooksInstall(
			"hooks.json",
			[]byte(`{"hooks": {"SessionStart": "not-an-array"}}`),
			true,
			testHooksInstallSpec("/bin/subfleet"),
		)
		require.Error(t, err)
		_, err = planHooksUninstall("hooks.json", []byte("{invalid"), true, testHooksUninstallSpec())
		require.Error(t, err)

		// Act & Assert uninstall with no hooks key or an absent file reports unchanged.
		planNoHooks, err := planHooksUninstall("hooks.json", []byte(`{"extra": 1}`), true, testHooksUninstallSpec())
		require.NoError(t, err)
		require.False(t, planNoHooks.Changed)

		planAbsent, err := planHooksUninstall("hooks.json", nil, false, testHooksUninstallSpec())
		require.NoError(t, err)
		require.False(t, planAbsent.Changed)
	})
}

// TestConfigSnapshotAndRPCHelpers verifies TOML matching, hook state serialization, and RPC parsing helpers.
func TestConfigSnapshotAndRPCHelpers(t *testing.T) {
	t.Parallel()

	// Arrange the desired MCP server spec for comparison checks.
	desired := codexuc.MCPServerSpec{
		Command:        "/bin/subfleet",
		Args:           []string{"mcp", "--managed-by-hooks"},
		EnvVars:        []string{"SUBFLEET_SESSION_ID"},
		ToolTimeoutSec: 3600,
	}

	// Act & Assert TOML MCP matching handles float64/int64 timeout and rejects mismatches.
	require.True(t, matchesDesiredMCP(map[string]any{
		mcpFieldCommand:        "/bin/subfleet",
		mcpFieldArgs:           []any{"mcp", "--managed-by-hooks"},
		mcpFieldEnvVars:        []any{"SUBFLEET_SESSION_ID"},
		mcpFieldToolTimeoutSec: float64(3600),
	}, desired))
	require.False(t, matchesDesiredMCP(map[string]any{
		mcpFieldCommand:        "/bin/subfleet",
		mcpFieldArgs:           []any{"mcp", "--managed-by-hooks"},
		mcpFieldEnvVars:        []any{"SUBFLEET_SESSION_ID"},
		mcpFieldToolTimeoutSec: "3600",
	}, desired))
	require.False(t, matchesDesiredMCP(map[string]any{
		mcpFieldCommand:        "/bin/subfleet",
		mcpFieldArgs:           []any{"mcp"},
		mcpFieldEnvVars:        []any{"SUBFLEET_SESSION_ID"},
		mcpFieldToolTimeoutSec: int64(3600),
	}, desired))
	require.False(t, matchesDesiredMCP(map[string]any{
		mcpFieldCommand:        "/bin/subfleet",
		mcpFieldArgs:           []any{"mcp", "--managed-by-hooks"},
		mcpFieldEnvVars:        []any{123},
		mcpFieldToolTimeoutSec: int64(3600),
	}, desired))

	// Act & Assert hookStateWriteMap works both with and without Raw map.
	noRaw := codexuc.HookStateEntry{
		Enabled:     false,
		TrustedHash: "sha256:abc",
		Raw:         nil,
	}
	require.Equal(t, map[string]any{"enabled": false, "trusted_hash": "sha256:abc"}, hookStateWriteMap(noRaw))

	// Act & Assert parseIncomingResponse handles malformed JSON, notifications, mismatched ID, and RPC errors.
	_, _, err := parseIncomingResponse([]byte("{bad"), 1)
	require.Error(t, err)
	_, matched, err := parseIncomingResponse([]byte(`{"method":"notify","params":{}}`), 1)
	require.NoError(t, err)
	require.False(t, matched)
	_, matched, err = parseIncomingResponse([]byte(`{"id":99,"result":{}}`), 1)
	require.NoError(t, err)
	require.False(t, matched)
	_, matched, err = parseIncomingResponse([]byte(`{"id":1,"error":{"code":-32000,"message":"boom"}}`), 1)
	require.ErrorContains(t, err, "boom")
	require.True(t, matched)

	// Act & Assert withEnvVar replaces existing entries cleanly.
	envList := withEnvVar([]string{"A=1", "CODEX_HOME=/old", "B=2"}, "CODEX_HOME", "/new")
	require.Equal(t, []string{"A=1", "B=2", "CODEX_HOME=/new"}, envList)
}
