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
		BinaryPath:        "",
		ConfigDir:         "",
		DryRun:            false,
		Uninstall:         false,
		OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
	}))
	require.Equal(t, "custom_orch-1", resolveTargetProfileName(setupuc.Options{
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

		svc := New(nil, nil, testSessionIDEnv)
		_, err := svc.buildUninstallHooksStateEdits(
			[]HookEntry{makeTestHookEntry("k0", "sessionStart", "echo a", "")},
			nil,
			map[string]HookStateEntry{},
		)
		require.ErrorContains(t, err, "unexpected non-Subfleet hook count")

		require.False(t, commandHasSubcommand("echo hook codex post-tool-extra", svc.postToolSubcmd()))
		require.True(
			t,
			commandHasSubcommand(
				"/tmp/ hook codex post-tool-dir/subfleet hook codex post-tool",
				svc.postToolSubcmd(),
			),
		)
		require.False(t, commandHasSubcommand("echo hook codex pre-tool-extra", svc.preToolSubcmd()))
		require.True(t, svc.isSubfleetCommand("/bin/subfleet hook codex pre-tool"))
		require.Equal(t, "unmatched:key", extractHookKeySuffix("unmatched:key", "/other/path"))

		staleChanged := dryRunConfigWillChange(
			ConfigSnapshot{
				Existed:           true,
				HasMCP:            true,
				MatchesDesiredMCP: true,
				HooksState: map[string]HookStateEntry{
					"k0": {Enabled: true, TrustedHash: "sha256:cur", Raw: nil},
					"k1": {Enabled: true, TrustedHash: "sha256:stale", Raw: nil},
				},
			},
			map[string]struct{}{"k0": {}, "k1": {}},
			[]HookEntry{makeTestHookEntry("k0", "sessionStart", "", "sha256:cur")},
		)
		require.True(t, staleChanged)
	})
}

// TestServiceInstallAndUninstall verifies live install, dry-run, rollback on RPC error, and short-circuit uninstall.
func TestServiceInstallAndUninstall(t *testing.T) {
	t.Parallel()

	t.Run("live install writes hooks, calls batchWrite, writes profile, and returns actions", func(t *testing.T) {
		t.Parallel()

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

		wantHooksSpec := svc.buildHooksInstallSpec("/bin/subfleet")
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
