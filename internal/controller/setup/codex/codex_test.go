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
	"go.yaml.in/yaml/v3"

	"github.com/n-r-w/subfleet/internal/config/fields"
	hookcodex "github.com/n-r-w/subfleet/internal/controller/hook/codex"
	"github.com/n-r-w/subfleet/internal/controller/setup"
)

func fieldsFromYAML(t *testing.T, raw string) fields.Fields {
	t.Helper()
	var doc map[string]yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte(raw), &doc))
	return fields.New(t.TempDir(), doc)
}

// TestAdapterName verifies the Codex setup adapter reports its CLI client name.
func TestAdapterName(t *testing.T) {
	t.Parallel()

	// Arrange & Act construct the default adapter.
	adapter := New()

	// Assert the adapter uses the canonical Codex client name.
	require.Equal(t, hookcodex.ClientName, adapter.Name())
}

// TestConfigDecoder verifies valid enum/bool decoding and rejection of invalid or unknown settings.
func TestConfigDecoder(t *testing.T) {
	t.Parallel()

	decoder := NewConfigDecoder()

	t.Run("empty mapping decodes with all options unset", func(t *testing.T) {
		t.Parallel()

		// Arrange an empty YAML mapping.
		raw, err := decoder.DecodeClient(fieldsFromYAML(t, "{}"))
		require.NoError(t, err)

		// Act decode the marshaled client settings.
		settings, err := decodeClientSettings(mo.Some(raw))
		require.NoError(t, err)

		// Assert every optional Codex setting remains absent.
		require.True(t, settings.sandboxMode.IsNone())
		require.True(t, settings.approvalPolicy.IsNone())
		require.True(t, settings.webSearch.IsNone())
		require.True(t, settings.shellTool.IsNone())
	})

	t.Run("all valid enums and shell_tool false/true round-trip", func(t *testing.T) {
		t.Parallel()

		// Arrange all valid combinations of Codex profile settings.
		cases := []struct {
			name           string
			yaml           string
			sandboxMode    string
			approvalPolicy string
			webSearch      string
			shellTool      bool
		}{
			{
				name:           "read-only untrusted disabled false",
				yaml:           "sandbox_mode: read-only\napproval_policy: untrusted\nweb_search: disabled\nshell_tool: false\n",
				sandboxMode:    "read-only",
				approvalPolicy: "untrusted",
				webSearch:      "disabled",
				shellTool:      false,
			},
			{
				name: "workspace-write on-request cached true",
				yaml: "sandbox_mode: workspace-write\napproval_policy: on-request\n" +
					"web_search: cached\nshell_tool: true\n",
				sandboxMode:    "workspace-write",
				approvalPolicy: "on-request",
				webSearch:      "cached",
				shellTool:      true,
			},
			{
				name:           "danger-full-access never live false",
				yaml:           "sandbox_mode: danger-full-access\napproval_policy: never\nweb_search: live\nshell_tool: false\n",
				sandboxMode:    "danger-full-access",
				approvalPolicy: "never",
				webSearch:      "live",
				shellTool:      false,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				// Act decode YAML and unmarshal JSON settings.
				raw, err := decoder.DecodeClient(fieldsFromYAML(t, tc.yaml))
				require.NoError(t, err)
				settings, err := decodeClientSettings(mo.Some(raw))
				require.NoError(t, err)

				// Assert all fields match and shell_tool=false stays distinguishable from unset.
				require.Equal(t, tc.sandboxMode, settings.sandboxMode.MustGet())
				require.Equal(t, tc.approvalPolicy, settings.approvalPolicy.MustGet())
				require.Equal(t, tc.webSearch, settings.webSearch.MustGet())
				require.True(t, settings.shellTool.IsPresent())
				require.Equal(t, tc.shellTool, settings.shellTool.MustGet())
			})
		}
	})

	t.Run("rejects invalid values and unknown keys", func(t *testing.T) {
		t.Parallel()

		// Arrange invalid Codex client config payloads.
		cases := []struct {
			name string
			yaml string
			want string
		}{
			{"invalid sandbox_mode", "sandbox_mode: full-auto\n", "sandbox_mode"},
			{"blank sandbox_mode", "sandbox_mode: ''\n", "sandbox_mode"},
			{"invalid approval_policy", "approval_policy: always\n", "approval_policy"},
			{"invalid web_search", "web_search: online\n", "web_search"},
			{"non-bool shell_tool", "shell_tool: 'yes'\n", "shell_tool"},
			{"unknown key", "model: gpt-5\n", "model"},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				// Act & Assert DecodeClient fails with a descriptive error.
				_, err := decoder.DecodeClient(fieldsFromYAML(t, tc.yaml))
				require.ErrorContains(t, err, tc.want)
			})
		}
	})
}

// TestProfileValidationAndRender verifies Codex profile name rules and valid TOML round-trip rendering.
func TestProfileValidationAndRender(t *testing.T) {
	t.Parallel()

	t.Run("validates codex profile names", func(t *testing.T) {
		t.Parallel()

		// Arrange valid and invalid profile name candidates.
		for _, valid := range []string{"subfleet", "my_agent-1", "Orchestrator_09"} {
			require.NoError(t, validateProfileName(valid), valid)
		}
		for _, invalid := range []string{"", "my.agent", "a/b", "with space", "a:b", "агент"} {
			require.Error(t, validateProfileName(invalid), invalid)
		}
	})

	t.Run("renders minimal profile with ownership marker and agents disabled", func(t *testing.T) {
		t.Parallel()

		// Act render a profile with no body and no optional client settings.
		rendered, err := renderProfile("", clientSettings{})
		require.NoError(t, err)

		// Assert first line is ownership marker and TOML parses cleanly.
		firstLine, _, _ := strings.Cut(string(rendered), "\n")
		require.Equal(t, profileOwnershipMarker, firstLine)
		require.True(t, hasOwnershipMarker(rendered))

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

	t.Run("renders full profile with multiline escaped instructions and shell_tool false", func(t *testing.T) {
		t.Parallel()

		// Arrange multiline instructions containing quotes, triple quotes, and backslashes.
		body := "Line 1 with \"double\" and 'single' quotes.\nPath: C:\\Users\\dev\\file\nTriple: \"\"\"end\"\"\"\n"
		settings := clientSettings{
			sandboxMode:    mo.Some("read-only"),
			approvalPolicy: mo.Some("on-request"),
			webSearch:      mo.Some("cached"),
			shellTool:      mo.Some(false),
		}

		// Act render and parse back with go-toml/v2.
		rendered, err := renderProfile(body, settings)
		require.NoError(t, err)
		require.True(t, hasOwnershipMarker(rendered))

		var parsed map[string]any
		require.NoError(t, toml.Unmarshal(rendered, &parsed))

		// Assert all fields round-trip identically.
		require.Equal(t, strings.TrimSpace(body), parsed["developer_instructions"])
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

// TestHooksPlanInstallAndUninstall verifies hooks.json install, in-place upgrade, append, and uninstall behavior.
func TestHooksPlanInstallAndUninstall(t *testing.T) {
	t.Parallel()

	t.Run("creates clean hooks.json with shell-quoted binary path and is idempotent", func(t *testing.T) {
		t.Parallel()

		// Arrange a binary path containing spaces.
		binPath := "/opt/my tools/subfleet"

		// Act plan install on missing file.
		plan, err := planHooksInstall(nil, false, binPath)
		require.NoError(t, err)
		require.True(t, plan.changed)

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
		require.NoError(t, json.Unmarshal(plan.updated, &doc))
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

		// Act & Assert re-planning on the rendered bytes reports unchanged and byte-identical output.
		plan2, err := planHooksInstall(plan.updated, true, binPath)
		require.NoError(t, err)
		require.False(t, plan2.changed)
		require.True(t, bytes.Equal(plan.updated, plan2.updated))
	})

	t.Run(
		"preserves unrelated keys and updates existing subfleet group in-place without shifting indices",
		func(t *testing.T) {
			t.Parallel()

			// Arrange hooks.json with top-level extra key, another event, Subfleet at index 0, and third-party at index 1.
			existing := []byte(`{
  "extraTop": "keep-me",
  "hooks": {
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
			plan, err := planHooksInstall(existing, true, "/new/subfleet")
			require.NoError(t, err)
			require.True(t, plan.changed)

			// Assert Subfleet SessionStart updated in-place at index 0, duplicate dropped, third-party stayed at index 1,
			// PostToolUse appended at index 1, and unrelated keys/events preserved.
			var parsed map[string]any
			require.NoError(t, json.Unmarshal(plan.updated, &parsed))
			require.Equal(t, "keep-me", parsed["extraTop"])
			hooksMap := parsed["hooks"].(map[string]any)
			require.Contains(t, hooksMap, "PreToolUse")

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
    ]
  }
}`)

			// Act plan uninstall.
			plan, err := planHooksUninstall(onlySubfleet, true)
			require.NoError(t, err)
			require.True(t, plan.changed)

			// Assert empty event arrays and empty "hooks" object are removed while unrelated top-level key remains.
			var parsed map[string]any
			require.NoError(t, json.Unmarshal(plan.updated, &parsed))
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
			mixedPlan, err := planHooksUninstall(mixed, true)
			require.NoError(t, err)
			require.True(t, mixedPlan.changed)

			// Assert only Subfleet handler was removed while third-party handler and matcher remain intact.
			var mixedParsed map[string]any
			require.NoError(t, json.Unmarshal(mixedPlan.updated, &mixedParsed))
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

		// Arrange top-level null and null hooks field payloads.
		topNull := []byte("null\n")
		hooksNull := []byte(`{"hooks": null}`)

		// Act plan install and uninstall against null JSON payloads.
		_, errTopInstall := planHooksInstall(topNull, true, "/usr/local/bin/subfleet")
		_, errHooksInstall := planHooksInstall(hooksNull, true, "/usr/local/bin/subfleet")
		_, errTopUninstall := planHooksUninstall(topNull, true)
		_, errHooksUninstall := planHooksUninstall(hooksNull, true)

		// Assert all four return descriptive parse errors instead of panicking on nil map assignment.
		require.ErrorContains(t, errTopInstall, "expected object, got null")
		require.ErrorContains(t, errHooksInstall, "expected object, got null")
		require.ErrorContains(t, errTopUninstall, "expected object, got null")
		require.ErrorContains(t, errHooksUninstall, "expected object, got null")
	})
}

func makeTestHookEntry(key, eventName, command, currentHash string) rpcHookEntry {
	return rpcHookEntry{
		Key:         key,
		EventName:   eventName,
		HandlerType: hookCommandType,
		Command:     command,
		SourcePath:  "",
		Source:      hookSourceUser,
		Enabled:     true,
		CurrentHash: currentHash,
		TrustStatus: "",
	}
}

// TestBuildUninstallHooksStateEdits verifies collision-free hooks.state re-keying and deletion during uninstall.
func TestBuildUninstallHooksStateEdits(t *testing.T) {
	t.Parallel()

	t.Run("re-keys shifted third-party hooks across subfleet slot and deletes vacated slot", func(t *testing.T) {
		t.Parallel()

		// Arrange before/after hooks/list snapshots where Subfleet at 0:0 is removed and A(1->0), B(2->1), C(3->2) shift.
		const (
			k0 = "/codex/hooks.json:session_start:0:0"
			k1 = "/codex/hooks.json:session_start:1:0"
			k2 = "/codex/hooks.json:session_start:2:0"
			k3 = "/codex/hooks.json:session_start:3:0"
		)
		before := []rpcHookEntry{
			makeTestHookEntry(k0, "sessionStart", "/bin/subfleet hook codex session-start --managed-by-hooks", ""),
			makeTestHookEntry(k1, "sessionStart", "echo A", ""),
			makeTestHookEntry(k2, "sessionStart", "echo B", ""),
			makeTestHookEntry(k3, "sessionStart", "echo C", ""),
		}
		after := []rpcHookEntry{
			makeTestHookEntry(k0, "sessionStart", "echo A", ""),
			makeTestHookEntry(k1, "sessionStart", "echo B", ""),
			makeTestHookEntry(k2, "sessionStart", "echo C", ""),
		}
		// K0 (Subfleet), K1 (A: enabled=true), K2 (B: enabled=false) exist in config.toml; K3 (C) was untrusted.
		persisted := map[string]hookStateEntry{
			k0: {
				Enabled:     true,
				TrustedHash: "sha256:subfleet",
				Raw:         map[string]any{"enabled": true, "trusted_hash": "sha256:subfleet"},
			},
			k1: {
				Enabled:     true,
				TrustedHash: "sha256:A",
				Raw:         map[string]any{"enabled": true, "trusted_hash": "sha256:A"},
			},
			k2: {
				Enabled:     false,
				TrustedHash: "sha256:B",
				Raw:         map[string]any{"enabled": false, "trusted_hash": "sha256:B"},
			},
		}

		// Act compute collision-free edits.
		edits, err := buildUninstallHooksStateEdits(before, after, persisted)
		require.NoError(t, err)

		// Assert each affected key appears exactly once: K0<-A, K1<-B, K2<-null, K3 untouched.
		byKey := make(map[string]rpcConfigEdit, len(edits))
		for _, edit := range edits {
			require.NotContains(t, byKey, edit.KeyPath, "duplicate edit for %s", edit.KeyPath)
			require.Equal(t, mergeStrategyReplace, edit.MergeStrategy)
			byKey[edit.KeyPath] = edit
		}
		require.Len(t, byKey, 3)
		require.Equal(
			t,
			map[string]any{"enabled": true, "trusted_hash": "sha256:A"},
			byKey[hooksStateKeyPath(k0)].Value,
		)
		require.Equal(
			t,
			map[string]any{"enabled": false, "trusted_hash": "sha256:B"},
			byKey[hooksStateKeyPath(k1)].Value,
		)
		require.Nil(t, byKey[hooksStateKeyPath(k2)].Value)
		require.NotContains(t, byKey, hooksStateKeyPath(k3))
	})

	t.Run("deletes subfleet slot when untrusted third-party shifts into it", func(t *testing.T) {
		t.Parallel()

		// Arrange Subfleet at 0:0 (trusted) followed by untrusted third-party at 1:0.
		const (
			k0 = "/codex/hooks.json:session_start:0:0"
			k1 = "/codex/hooks.json:session_start:1:0"
		)
		before := []rpcHookEntry{
			makeTestHookEntry(k0, "sessionStart", "/bin/subfleet hook codex session-start --managed-by-hooks", ""),
			makeTestHookEntry(k1, "sessionStart", "echo untrusted", ""),
		}
		after := []rpcHookEntry{
			makeTestHookEntry(k0, "sessionStart", "echo untrusted", ""),
		}
		persisted := map[string]hookStateEntry{
			k0: {
				Enabled:     true,
				TrustedHash: "sha256:subfleet",
				Raw:         map[string]any{"enabled": true, "trusted_hash": "sha256:subfleet"},
			},
		}

		// Act compute edits.
		edits, err := buildUninstallHooksStateEdits(before, after, persisted)
		require.NoError(t, err)

		// Assert K0 is deleted so the untrusted third-party hook does not inherit Subfleet's trust entry.
		require.Len(t, edits, 1)
		require.Equal(t, hooksStateKeyPath(k0), edits[0].KeyPath)
		require.Nil(t, edits[0].Value)
	})
}

// TestResolveTargetProfileName verifies default and explicit profile name resolution.
func TestResolveTargetProfileName(t *testing.T) {
	t.Parallel()

	// Arrange options with absent and present orchestrator agent names.
	require.Equal(t, "subfleet", resolveTargetProfileName(setup.Options{
		BinaryPath:        "",
		ConfigDir:         "",
		DryRun:            false,
		Uninstall:         false,
		OrchestratorAgent: mo.None[setup.OrchestratorAgent](),
	}))
	require.Equal(t, "custom_orch-1", resolveTargetProfileName(setup.Options{
		BinaryPath: "",
		ConfigDir:  "",
		DryRun:     false,
		Uninstall:  false,
		OrchestratorAgent: mo.Some(setup.OrchestratorAgent{
			Name:            "custom_orch-1",
			HasInstructions: false,
			Body:            "",
			ClientSettings:  mo.None[[]byte](),
		}),
	}))
}

// TestConfigSnapshotAndHelpers verifies TOML matching, hook state fallback, and error paths.
func TestConfigSnapshotAndHelpers(t *testing.T) {
	t.Parallel()

	// Arrange a desired MCP config and snapshots covering float64 timeout, int64 timeout, and mismatches.
	desired := buildDesiredMCPConfig("/bin/subfleet")

	floatSnap := codexConfigSnapshot{
		existed: true,
		hasMCP:  true,
		mcpRaw: map[string]any{
			mcpFieldCommand:        "/bin/subfleet",
			mcpFieldArgs:           []any{"mcp", "--managed-by-hooks"},
			mcpFieldEnvVars:        []any{"SUBFLEET_SESSION_ID"},
			mcpFieldToolTimeoutSec: float64(3600),
		},
		hooksState: map[string]hookStateEntry{},
	}
	require.True(t, floatSnap.matchesDesiredMCP(desired))

	// Assert mismatches on timeout type, args, env_vars, command, and extra keys return false.
	badTimeout := codexConfigSnapshot{
		existed: true,
		hasMCP:  true,
		mcpRaw: map[string]any{
			mcpFieldCommand:        "/bin/subfleet",
			mcpFieldArgs:           []any{"mcp", "--managed-by-hooks"},
			mcpFieldEnvVars:        []any{"SUBFLEET_SESSION_ID"},
			mcpFieldToolTimeoutSec: "3600",
		},
		hooksState: map[string]hookStateEntry{},
	}
	require.False(t, badTimeout.matchesDesiredMCP(desired))

	badArgs := codexConfigSnapshot{
		existed: true,
		hasMCP:  true,
		mcpRaw: map[string]any{
			mcpFieldCommand:        "/bin/subfleet",
			mcpFieldArgs:           []any{"mcp"},
			mcpFieldEnvVars:        []any{"SUBFLEET_SESSION_ID"},
			mcpFieldToolTimeoutSec: int64(3600),
		},
		hooksState: map[string]hookStateEntry{},
	}
	require.False(t, badArgs.matchesDesiredMCP(desired))

	badEnv := codexConfigSnapshot{
		existed: true,
		hasMCP:  true,
		mcpRaw: map[string]any{
			mcpFieldCommand:        "/bin/subfleet",
			mcpFieldArgs:           []any{"mcp", "--managed-by-hooks"},
			mcpFieldEnvVars:        []any{123},
			mcpFieldToolTimeoutSec: int64(3600),
		},
		hooksState: map[string]hookStateEntry{},
	}
	require.False(t, badEnv.matchesDesiredMCP(desired))

	// Act & Assert hookStateEntry.toWriteMap works both with and without Raw map.
	noRaw := hookStateEntry{
		Enabled:     false,
		TrustedHash: "sha256:abc",
		Raw:         nil,
	}
	require.Equal(t, map[string]any{"enabled": false, "trusted_hash": "sha256:abc"}, noRaw.toWriteMap())

	// Act & Assert decodeClientSettings rejects malformed JSON and invalid enum values.
	_, err := decodeClientSettings(mo.Some([]byte("{not-json")))
	require.Error(t, err)
	_, err = decodeClientSettings(mo.Some([]byte(`{"sandbox_mode":"bad"}`)))
	require.Error(t, err)
	_, err = decodeClientSettings(mo.Some([]byte(`{"approval_policy":"bad"}`)))
	require.Error(t, err)
	_, err = decodeClientSettings(mo.Some([]byte(`{"web_search":"bad"}`)))
	require.Error(t, err)

	// Act & Assert buildUninstallHooksStateEdits rejects mismatched non-Subfleet hook counts.
	_, err = buildUninstallHooksStateEdits(
		[]rpcHookEntry{makeTestHookEntry("k0", "sessionStart", "echo a", "")},
		nil,
		map[string]hookStateEntry{},
	)
	require.ErrorContains(t, err, "unexpected non-Subfleet hook count")

	// Act & Assert commandHasSubcommand skips non-token-bounded occurrences and matches later valid ones.
	require.False(t, commandHasSubcommand("echo hook codex post-tool-extra", subfleetPostToolSubcmd))
	require.True(
		t,
		commandHasSubcommand("/tmp/ hook codex post-tool-dir/subfleet hook codex post-tool", subfleetPostToolSubcmd),
	)

	// Act & Assert parseJSONObject and planHooksInstall/Uninstall reject malformed JSON and non-object hooks.
	_, err = planHooksInstall([]byte("{invalid"), true, "/bin/subfleet")
	require.Error(t, err)
	_, err = planHooksInstall([]byte(`{"hooks": "not-a-map"}`), true, "/bin/subfleet")
	require.Error(t, err)
	_, err = planHooksInstall([]byte(`{"hooks": {"SessionStart": "not-an-array"}}`), true, "/bin/subfleet")
	require.Error(t, err)
	_, err = planHooksUninstall([]byte("{invalid"), true)
	require.Error(t, err)
	planNoHooks, err := planHooksUninstall([]byte(`{"extra": 1}`), true)
	require.NoError(t, err)
	require.False(t, planNoHooks.changed)
	planAbsent, err := planHooksUninstall(nil, false)
	require.NoError(t, err)
	require.False(t, planAbsent.changed)

	// Act & Assert dryRunConfigWillChange detects stale pre-write Subfleet key removal.
	staleChanged := dryRunConfigWillChange(
		codexConfigSnapshot{
			existed: true,
			hasMCP:  true,
			mcpRaw:  floatSnap.mcpRaw,
			hooksState: map[string]hookStateEntry{
				"k0": {Enabled: true, TrustedHash: "sha256:cur", Raw: nil},
				"k1": {Enabled: true, TrustedHash: "sha256:stale", Raw: nil},
			},
		},
		desired,
		map[string]struct{}{"k0": {}, "k1": {}},
		[]rpcHookEntry{makeTestHookEntry("k0", "sessionStart", "", "sha256:cur")},
	)
	require.True(t, staleChanged)

	// Act & Assert extractHookKeySuffix returns key unchanged when no prefix matches.
	require.Equal(t, "unmatched:key", extractHookKeySuffix("unmatched:key", "/other/path"))

	// Act & Assert parseIncomingResponse handles malformed JSON, notifications, mismatched ID, and RPC errors.
	_, _, err = parseIncomingResponse([]byte("{bad"), 1)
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

	// Act & Assert withEnvVar replaces existing entries cleanly and reportAction tolerates nil writer.
	envList := withEnvVar([]string{"A=1", "CODEX_HOME=/old", "B=2"}, "CODEX_HOME", "/new")
	require.Equal(t, []string{"A=1", "B=2", "CODEX_HOME=/new"}, envList)
	reportAction(nil, "/tmp/x", actionCreate, false)
}
