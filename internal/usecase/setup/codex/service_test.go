//go:build !integration

package codex

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/client"
	setupuc "github.com/n-r-w/subfleet/internal/usecase/setup"
)

const testSessionIDEnv = "SUBFLEET_SESSION_ID"

func makeTestHookEntry(key, eventName, command, currentHash string) HookEntry {
	return HookEntry{
		Key:         key,
		EventName:   eventName,
		HandlerType: "command",
		Command:     command,
		SourcePath:  "",
		Enabled:     true,
		CurrentHash: currentHash,
		Trusted:     false,
	}
}

// TestProfileValidationAndTargetName verifies Codex profile name rules and default/explicit name resolution.
func TestProfileValidationAndTargetName(t *testing.T) {
	t.Parallel()

	// Act & Assert valid and invalid profile names.
	for _, valid := range []string{"subfleet", "my_agent-1", "Orchestrator_09"} {
		require.NoError(t, validateProfileName(valid), valid)
	}
	for _, invalid := range []string{"", "my.agent", "a/b", "with space", "a:b", "агент"} {
		require.Error(t, validateProfileName(invalid), invalid)
	}

	// Act & Assert default and explicit profile name resolution.
	require.Equal(t, "subfleet", resolveTargetProfileName(setupuc.Options{
		Daemon:            setupuc.Daemon{},
		BinaryPath:        "",
		ConfigDir:         "",
		DryRun:            false,
		Uninstall:         false,
		OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
	}))
	require.Equal(t, "custom_orch-1", resolveTargetProfileName(setupuc.Options{
		Daemon:     setupuc.Daemon{},
		BinaryPath: "",
		ConfigDir:  "",
		DryRun:     false,
		Uninstall:  false,
		OrchestratorAgent: mo.Some(setupuc.OrchestratorAgent{
			Name:            "custom_orch-1",
			HasInstructions: false,
			Body:            "",
			ClientSettings:  mo.None[[]byte](),
		}),
	}))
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
		before := []HookEntry{
			makeTestHookEntry(k0, "sessionStart", "/bin/subfleet hook codex session-start --managed-by-hooks", ""),
			makeTestHookEntry(k1, "sessionStart", "echo A", ""),
			makeTestHookEntry(k2, "sessionStart", "echo B", ""),
			makeTestHookEntry(k3, "sessionStart", "echo C", ""),
		}
		after := []HookEntry{
			makeTestHookEntry(k0, "sessionStart", "echo A", ""),
			makeTestHookEntry(k1, "sessionStart", "echo B", ""),
			makeTestHookEntry(k2, "sessionStart", "echo C", ""),
		}
		persisted := map[string]HookStateEntry{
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
		svc := New(nil, nil, testSessionIDEnv)
		edits, err := svc.buildUninstallHooksStateEdits(before, after, persisted)
		require.NoError(t, err)

		// Assert each affected key appears exactly once: K0<-A, K1<-B, K2<-delete, K3 untouched.
		byKey := make(map[string]ConfigEdit, len(edits))
		for _, edit := range edits {
			require.NotContains(t, byKey, edit.HookKey, "duplicate edit for %s", edit.HookKey)
			byKey[edit.HookKey] = edit
		}
		require.Len(t, byKey, 3)
		require.Equal(t, ConfigEditSetHookState, byKey[k0].Kind)
		require.Equal(t, persisted[k1], byKey[k0].HookState)
		require.Equal(t, ConfigEditSetHookState, byKey[k1].Kind)
		require.Equal(t, persisted[k2], byKey[k1].HookState)
		require.Equal(t, ConfigEditDeleteHookState, byKey[k2].Kind)
		require.NotContains(t, byKey, k3)
	})

	t.Run("deletes subfleet slot when untrusted third-party shifts into it", func(t *testing.T) {
		t.Parallel()

		// Arrange a before/after shift where an untrusted hook moves into Subfleet's trusted slot.
		const (
			k0 = "/codex/hooks.json:session_start:0:0"
			k1 = "/codex/hooks.json:session_start:1:0"
		)
		before := []HookEntry{
			makeTestHookEntry(k0, "sessionStart", "/bin/subfleet hook codex session-start --managed-by-hooks", ""),
			makeTestHookEntry(k1, "sessionStart", "echo untrusted", ""),
		}
		after := []HookEntry{
			makeTestHookEntry(k0, "sessionStart", "echo untrusted", ""),
		}
		persisted := map[string]HookStateEntry{
			k0: {
				Enabled:     true,
				TrustedHash: "sha256:subfleet",
				Raw:         map[string]any{"enabled": true, "trusted_hash": "sha256:subfleet"},
			},
		}

		// Act compute edits.
		svc := New(nil, nil, testSessionIDEnv)
		edits, err := svc.buildUninstallHooksStateEdits(before, after, persisted)
		require.NoError(t, err)

		// Assert K0 is deleted so the untrusted third-party hook does not inherit Subfleet's trust entry.
		require.Len(t, edits, 1)
		require.Equal(t, ConfigEditDeleteHookState, edits[0].Kind)
		require.Equal(t, k0, edits[0].HookKey)
	})

	t.Run("rejects mismatched non-Subfleet hook counts and checks helper rules", func(t *testing.T) {
		t.Parallel()

		// Act & Assert mismatched non-Subfleet hook counts fail with a descriptive error.
		svc := New(nil, nil, testSessionIDEnv)
		_, err := svc.buildUninstallHooksStateEdits(
			[]HookEntry{makeTestHookEntry("k0", "sessionStart", "echo a", "")},
			nil,
			map[string]HookStateEntry{},
		)
		require.ErrorContains(t, err, "unexpected non-Subfleet hook count")

		// Act & Assert only a complete subcommand marks the hook as owned.
		post := setupuc.HookSubcommand(svc.postToolSubcmd())
		require.False(t, post.Matches("echo hook codex post-tool-extra"))
		require.False(t, post.Matches("echo hook codex post-tool\n"))
		require.True(t, post.Matches("/tmp/ hook codex post-tool-dir/subfleet hook codex post-tool"))
		require.True(t, post.Matches("subfleet hook codex post-tool\t--flag"))
		require.True(t, post.Matches("subfleet hook codex post-tool --flag"))
		require.False(t, setupuc.HookSubcommand(svc.preToolSubcmd()).Matches("echo hook codex pre-tool-extra"))
		require.True(t, svc.isSubfleetCommand("/bin/subfleet hook codex pre-tool"))
		require.Equal(t, "unmatched:key", extractHookKeySuffix("unmatched:key", "/other/path"))

		// Act & Assert stale Subfleet hook state keys are deleted during install.
		staleEdits, staleErr := svc.buildInstallHooksStateEdits(
			ConfigSnapshot{
				Existed:           true,
				HasMCP:            true,
				MatchesDesiredMCP: true,
				HooksState: map[string]HookStateEntry{
					"k0": {Enabled: true, TrustedHash: "sha256:cur", Raw: nil},
					"k1": {Enabled: true, TrustedHash: "sha256:stale", Raw: nil},
				},
			},
			[]HookEntry{
				makeTestHookEntry("k0", "sessionStart", "/bin/subfleet hook codex session-start", "sha256:cur"),
				makeTestHookEntry("k1", "sessionStart", "/old/subfleet hook codex session-start", "sha256:stale"),
			},
			[]HookEntry{
				makeTestHookEntry("k0", "sessionStart", "/bin/subfleet hook codex session-start", "sha256:cur"),
			},
			true,
		)
		require.NoError(t, staleErr)
		require.Equal(t, []ConfigEdit{deleteHookStateEdit("k1")}, staleEdits)
	})
}

// TestBuildInstallHooksStateEdits verifies collision-free re-keying of third-party state when install compacts groups.
func TestBuildInstallHooksStateEdits(t *testing.T) {
	t.Parallel()

	t.Run(
		"re-keys disabled third-party handler from mixed PreToolUse group without key collisions",
		func(t *testing.T) {
			t.Parallel()

			// Arrange mixed PreToolUse group [Subfleet@0:0, third-party@0:1 (disabled)]
			// turning into [third-party@0:0] and [Subfleet@1:0].
			const (
				k00 = "/codex/hooks.json:pre_tool_use:0:0"
				k01 = "/codex/hooks.json:pre_tool_use:0:1"
				k10 = "/codex/hooks.json:pre_tool_use:1:0"
			)
			preHooks := []HookEntry{
				makeTestHookEntry(k00, "preToolUse", "/bin/subfleet hook codex pre-tool", "sha256:sub"),
				makeTestHookEntry(k01, "preToolUse", "echo third-party", "sha256:other"),
			}
			postHooks := []HookEntry{
				makeTestHookEntry(k00, "preToolUse", "echo third-party", "sha256:other"),
				makeTestHookEntry(k10, "preToolUse", "/bin/subfleet hook codex pre-tool", "sha256:sub"),
			}
			thirdPartyState := HookStateEntry{
				Enabled:     false,
				TrustedHash: "sha256:other",
				Raw:         map[string]any{"enabled": false, "trusted_hash": "sha256:other"},
			}
			snap := ConfigSnapshot{
				Existed:           true,
				HasMCP:            true,
				MatchesDesiredMCP: true,
				HooksState: map[string]HookStateEntry{
					k00: {Enabled: true, TrustedHash: "sha256:sub", Raw: nil},
					k01: thirdPartyState,
				},
			}

			// Act: compute install edits for both live and dry-run modes.
			svc := New(nil, nil, testSessionIDEnv)
			liveEdits, err := svc.buildInstallHooksStateEdits(snap, preHooks, postHooks, false)
			require.NoError(t, err)
			dryEdits, err := svc.buildInstallHooksStateEdits(snap, preHooks, postHooks, true)
			require.NoError(t, err)

			// Assert exact edits: k00<-thirdParty(disabled), k01<-delete, k10<-subfleet trust.
			want := []ConfigEdit{
				setHookStateEdit(k00, thirdPartyState),
				deleteHookStateEdit(k01),
				{
					Kind:        ConfigEditSetHookTrust,
					HookKey:     k10,
					MCP:         mo.None[MCPServerSpec](),
					TrustedHash: "sha256:sub",
					HookState:   HookStateEntry{},
				},
			}
			require.Equal(t, want, liveEdits)
			require.Equal(t, want, dryEdits)
		},
	)

	t.Run("deletes old subfleet slot when untrusted third-party shifts into it", func(t *testing.T) {
		t.Parallel()

		// Arrange mixed group where the shifting third-party handler has no persisted hooks.state entry.
		const (
			k00 = "/codex/hooks.json:pre_tool_use:0:0"
			k01 = "/codex/hooks.json:pre_tool_use:0:1"
			k10 = "/codex/hooks.json:pre_tool_use:1:0"
		)
		preHooks := []HookEntry{
			makeTestHookEntry(k00, "preToolUse", "/bin/subfleet hook codex pre-tool", "sha256:sub"),
			makeTestHookEntry(k01, "preToolUse", "echo untrusted", "sha256:untrusted"),
		}
		postHooks := []HookEntry{
			makeTestHookEntry(k00, "preToolUse", "echo untrusted", "sha256:untrusted"),
			makeTestHookEntry(k10, "preToolUse", "/bin/subfleet hook codex pre-tool", "sha256:sub"),
		}
		snap := ConfigSnapshot{
			Existed:           true,
			HasMCP:            true,
			MatchesDesiredMCP: true,
			HooksState: map[string]HookStateEntry{
				k00: {Enabled: true, TrustedHash: "sha256:sub", Raw: nil},
			},
		}

		// Act: compute install edits.
		svc := New(nil, nil, testSessionIDEnv)
		edits, err := svc.buildInstallHooksStateEdits(snap, preHooks, postHooks, false)
		require.NoError(t, err)

		// Assert k00 is deleted so the untrusted handler cannot inherit Subfleet trust, and k10 is trusted.
		require.Equal(t, []ConfigEdit{
			deleteHookStateEdit(k00),
			{
				Kind:        ConfigEditSetHookTrust,
				HookKey:     k10,
				MCP:         mo.None[MCPServerSpec](),
				TrustedHash: "sha256:sub",
				HookState:   HookStateEntry{},
			},
		}, edits)
	})

	t.Run("re-keys trusted third-party group shifted by duplicate subfleet collapse", func(t *testing.T) {
		t.Parallel()

		// Arrange duplicate Subfleet groups [0:0, 1:0] ahead of a trusted third-party group at 2:0.
		const (
			k0 = "/codex/hooks.json:session_start:0:0"
			k1 = "/codex/hooks.json:session_start:1:0"
			k2 = "/codex/hooks.json:session_start:2:0"
		)
		sub0 := makeTestHookEntry(
			k0,
			"sessionStart",
			"/bin/subfleet hook codex session-start --managed-by-hooks",
			"sha256:s0",
		)
		sub0.Trusted = true
		preHooks := []HookEntry{
			sub0,
			makeTestHookEntry(k1, "sessionStart", "/old/subfleet hook codex session-start", "sha256:s1"),
			makeTestHookEntry(k2, "sessionStart", "echo third-party", "sha256:tp"),
		}
		postHooks := []HookEntry{
			sub0,
			makeTestHookEntry(k1, "sessionStart", "echo third-party", "sha256:tp"),
		}
		tpState := HookStateEntry{
			Enabled:     true,
			TrustedHash: "sha256:tp",
			Raw:         map[string]any{"enabled": true, "trusted_hash": "sha256:tp"},
		}
		snap := ConfigSnapshot{
			Existed:           true,
			HasMCP:            true,
			MatchesDesiredMCP: true,
			HooksState: map[string]HookStateEntry{
				k0: {Enabled: true, TrustedHash: "sha256:s0", Raw: nil},
				k1: {Enabled: true, TrustedHash: "sha256:s1", Raw: nil},
				k2: tpState,
			},
		}

		// Act: compute install edits.
		svc := New(nil, nil, testSessionIDEnv)
		edits, err := svc.buildInstallHooksStateEdits(snap, preHooks, postHooks, false)
		require.NoError(t, err)

		// Assert k0 stays untouched, k1 receives third-party state, and vacated k2 is deleted.
		require.Equal(t, []ConfigEdit{
			setHookStateEdit(k1, tpState),
			deleteHookStateEdit(k2),
		}, edits)
	})
}

// TestServiceInstallAndUninstall verifies live install, dry-run, rollback on RPC error, and short-circuit uninstall.
func TestServiceInstallAndUninstall(t *testing.T) {
	t.Parallel()

	t.Run("live install writes hooks, calls batchWrite, writes profile, and returns actions", func(t *testing.T) {
		t.Parallel()

		// Arrange mocked store, app-server, and RPC session for a fresh live install.
		ctrl := gomock.NewController(t)
		store := NewMockStore(ctrl)
		appServer := NewMockAppServer(ctrl)
		session := NewMockRPCSession(ctrl)

		cfgDir := "/tmp/codex"
		cfgPath := filepath.Join(cfgDir, configFileName)
		hooksPath := filepath.Join(cfgDir, hooksConfigFileName)
		profPath := filepath.Join(cfgDir, "subfleet.config.toml")
		desiredMCP := MCPServerSpec{
			Command:        "/bin/subfleet",
			Args:           []string{"mcp", "--managed-by-hooks"},
			EnvVars:        []string{"SUBFLEET_SESSION_ID"},
			ToolTimeoutSec: 3600,
		}
		renderedProf := []byte(profileOwnershipMarker + "\n[agents]\nenabled = false\n")

		store.EXPECT().ResolveConfigDir(cfgDir).Return(cfgDir, nil)
		store.EXPECT().InspectFile(profPath).Return(FileState{
			Exists:  false,
			Regular: false,
			Content: nil,
		}, nil)
		store.EXPECT().RenderProfile(ProfileSpec{
			OwnershipMarker: profileOwnershipMarker,
			Settings: Settings{
				SandboxMode:    mo.None[string](),
				ApprovalPolicy: mo.None[string](),
				WebSearch:      mo.None[string](),
				ShellTool:      mo.None[bool](),
			},
		}).Return(renderedProf, nil)
		store.EXPECT().ReadConfigSnapshot(cfgPath, mo.Some(desiredMCP)).Return(ConfigSnapshot{
			Existed:           false,
			HasMCP:            false,
			MatchesDesiredMCP: false,
			HooksState:        map[string]HookStateEntry{},
		}, nil)
		svc := New(store, appServer, testSessionIDEnv)
		require.Equal(t, client.Codex, svc.Name())

		wantHooksSpec := svc.buildHooksInstallSpec("/bin/subfleet", setupuc.Daemon{})
		require.Len(t, wantHooksSpec.Events, 3)
		require.Equal(t, "SessionStart", wantHooksSpec.Events[0].EventKey)
		require.Equal(t, " hook codex session-start", wantHooksSpec.Events[0].MatchSubcmd)
		require.Equal(
			t,
			[]string{"hook", "codex", "session-start", "--managed-by-hooks"},
			wantHooksSpec.Events[0].Group.Hooks[0].Args,
		)
		require.Equal(t, mo.Some(0), wantHooksSpec.Events[0].Group.Hooks[0].AdditionalContextLimit)
		require.Equal(t, "PostToolUse", wantHooksSpec.Events[1].EventKey)
		require.Equal(t, " hook codex post-tool", wantHooksSpec.Events[1].MatchSubcmd)
		require.Equal(t, "^mcp__subfleet__", wantHooksSpec.Events[1].Group.Matcher)
		require.Equal(t, []string{"hook", "codex", "post-tool"}, wantHooksSpec.Events[1].Group.Hooks[0].Args)
		require.Equal(t, "PreToolUse", wantHooksSpec.Events[2].EventKey)
		require.Equal(t, " hook codex pre-tool", wantHooksSpec.Events[2].MatchSubcmd)
		require.Equal(
			t,
			"^(send_message_to_user_async|request_user_input_async)$",
			wantHooksSpec.Events[2].Group.Matcher,
		)
		require.Equal(t, []string{"hook", "codex", "pre-tool"}, wantHooksSpec.Events[2].Group.Hooks[0].Args)
		require.True(t, wantHooksSpec.Events[2].Group.Hooks[0].AdditionalContextLimit.IsAbsent())

		store.EXPECT().PlanHooksInstall(hooksPath, wantHooksSpec).Return(HooksPlan{
			Path:     hooksPath,
			Original: nil,
			Updated:  []byte(`{"hooks":{}}`),
			Existed:  false,
			Changed:  true,
		}, nil)
		store.EXPECT().EnsureDir(cfgDir).Return(nil)
		appServer.EXPECT().Start(gomock.Any(), cfgDir).Return(session, nil)
		session.EXPECT().HooksList(gomock.Any(), cfgDir).Return(nil, nil)
		store.EXPECT().WriteFile(hooksPath, []byte(`{"hooks":{}}`)).Return(nil)
		session.EXPECT().HooksList(gomock.Any(), cfgDir).Return([]HookEntry{
			makeTestHookEntry(hooksPath+":session_start:0:0", "sessionStart",
				"/bin/subfleet hook codex session-start --managed-by-hooks", "sha256:ss"),
		}, nil)
		session.EXPECT().ConfigBatchWrite(gomock.Any(), []ConfigEdit{
			{
				Kind:        ConfigEditSetMCP,
				HookKey:     "",
				MCP:         mo.Some(desiredMCP),
				TrustedHash: "",
				HookState:   HookStateEntry{},
			},
			{
				Kind:        ConfigEditSetHookTrust,
				HookKey:     hooksPath + ":session_start:0:0",
				MCP:         mo.None[MCPServerSpec](),
				TrustedHash: "sha256:ss",
				HookState:   HookStateEntry{},
			},
		}).Return(nil)
		session.EXPECT().Close().Times(2)
		store.EXPECT().WriteFile(profPath, renderedProf).Return(nil)

		// Act run live install.
		actions, err := svc.Setup(t.Context(), setupuc.Options{
			Daemon:            setupuc.Daemon{},
			BinaryPath:        "/bin/subfleet",
			ConfigDir:         cfgDir,
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
		})

		// Assert all three targets report create.
		require.NoError(t, err)
		require.Equal(t, []setupuc.Action{
			{Kind: setupuc.ActionCreate, Path: cfgPath},
			{Kind: setupuc.ActionCreate, Path: hooksPath},
			{Kind: setupuc.ActionCreate, Path: profPath},
		}, actions)
	})

	t.Run("uninstall restores original hooks.json when config/batchWrite fails", func(t *testing.T) {
		t.Parallel()

		// Arrange mocked store and RPC session where config/batchWrite fails after writing hooks.json.
		ctrl := gomock.NewController(t)
		store := NewMockStore(ctrl)
		appServer := NewMockAppServer(ctrl)
		session := NewMockRPCSession(ctrl)

		cfgDir := "/tmp/codex"
		cfgPath := filepath.Join(cfgDir, configFileName)
		hooksPath := filepath.Join(cfgDir, hooksConfigFileName)
		profPath := filepath.Join(cfgDir, "subfleet.config.toml")
		origHooks := []byte(`{"hooks":{"SessionStart":[]}}`)
		updatedHooks := []byte(`{}`)

		store.EXPECT().ResolveConfigDir(cfgDir).Return(cfgDir, nil)
		store.EXPECT().InspectFile(profPath).Return(FileState{
			Exists:  false,
			Regular: false,
			Content: nil,
		}, nil)
		store.EXPECT().ListProfileFiles(cfgDir).Return(nil, nil)
		store.EXPECT().DirExists(cfgDir).Return(true, nil)
		store.EXPECT().ReadConfigSnapshot(cfgPath, mo.None[MCPServerSpec]()).Return(ConfigSnapshot{
			Existed:           true,
			HasMCP:            true,
			MatchesDesiredMCP: false,
			HooksState:        map[string]HookStateEntry{},
		}, nil)
		svc := New(store, appServer, testSessionIDEnv)
		store.EXPECT().PlanHooksUninstall(hooksPath, svc.buildHooksUninstallSpec()).Return(HooksPlan{
			Path:     hooksPath,
			Original: origHooks,
			Updated:  updatedHooks,
			Existed:  true,
			Changed:  true,
		}, nil)
		appServer.EXPECT().Start(gomock.Any(), cfgDir).Return(session, nil)
		session.EXPECT().HooksList(gomock.Any(), cfgDir).Return(nil, nil)
		store.EXPECT().WriteFile(hooksPath, updatedHooks).Return(nil)
		session.EXPECT().ConfigBatchWrite(gomock.Any(), gomock.Any()).Return(errors.New("rpc failed"))
		store.EXPECT().WriteFile(hooksPath, origHooks).Return(nil)
		session.EXPECT().Close()

		// Act & Assert error propagates after restoring hooks.json.
		_, err := svc.Setup(t.Context(), setupuc.Options{
			Daemon:            setupuc.Daemon{},
			BinaryPath:        "",
			ConfigDir:         cfgDir,
			DryRun:            false,
			Uninstall:         true,
			OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
		})
		require.ErrorContains(t, err, "rpc failed")
	})

	t.Run("uninstall short-circuits without spawning app-server when directory is absent", func(t *testing.T) {
		t.Parallel()

		// Arrange mocked store reporting a missing CODEX_HOME directory.
		ctrl := gomock.NewController(t)
		store := NewMockStore(ctrl)
		appServer := NewMockAppServer(ctrl)

		cfgDir := "/tmp/absent"
		cfgPath := filepath.Join(cfgDir, configFileName)
		hooksPath := filepath.Join(cfgDir, hooksConfigFileName)
		profPath := filepath.Join(cfgDir, "subfleet.config.toml")

		store.EXPECT().ResolveConfigDir(cfgDir).Return(cfgDir, nil)
		store.EXPECT().InspectFile(profPath).Return(FileState{
			Exists:  false,
			Regular: false,
			Content: nil,
		}, nil)
		store.EXPECT().ListProfileFiles(cfgDir).Return(nil, nil)
		store.EXPECT().DirExists(cfgDir).Return(false, nil)

		svc := New(store, appServer, testSessionIDEnv)

		// Act run uninstall on absent dir.
		actions, err := svc.Setup(t.Context(), setupuc.Options{
			Daemon:            setupuc.Daemon{},
			BinaryPath:        "",
			ConfigDir:         cfgDir,
			DryRun:            false,
			Uninstall:         true,
			OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
		})

		// Assert all three targets report unchanged without touching appServer.
		require.NoError(t, err)
		require.Equal(t, []setupuc.Action{
			{Kind: setupuc.ActionUnchanged, Path: cfgPath},
			{Kind: setupuc.ActionUnchanged, Path: hooksPath},
			{Kind: setupuc.ActionUnchanged, Path: profPath},
		}, actions)
	})
}
