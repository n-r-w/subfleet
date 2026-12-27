//go:build !integration

package claude

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/client"
	setupuc "github.com/n-r-w/subfleet/internal/usecase/setup"
)

func testResolvedPaths() ResolvedPaths {
	return ResolvedPaths{
		ConfigDir:     "/home/user/.claude",
		MCPConfigPath: "/home/user/.claude.json",
		SettingsPath:  "/home/user/.claude/settings.json",
		AgentsDir:     "/home/user/.claude/agents",
	}
}

// TestServiceName verifies that the Claude setup installer reports the claude client identifier.
func TestServiceName(t *testing.T) {
	t.Parallel()

	// Arrange a service with a mock store.
	ctrl := gomock.NewController(t)
	svc := New(NewMockStore(ctrl))

	// Act & Assert Name returns client.Claude.
	require.Equal(t, client.Claude, svc.Name())
}

// TestServiceInstallWithoutOrchestratorAgent verifies clean install materializes default subfleet.md
// alongside .claude.json and settings.json even when OrchestratorAgent is absent.
func TestServiceInstallWithoutOrchestratorAgent(t *testing.T) {
	t.Parallel()

	// Arrange mock expectations for a clean install with default agent settings.
	ctrl := gomock.NewController(t)
	store := NewMockStore(ctrl)
	paths := testResolvedPaths()
	agentPath := filepath.Join(paths.AgentsDir, "subfleet.md")
	renderedAgent := []byte("---\nname: subfleet\n---\n<!-- managed by subfleet setup; do not edit manually -->\n")

	store.EXPECT().ResolvePaths("").Return(paths, nil)
	store.EXPECT().DecodeSettings(mo.None[[]byte]()).Return(AgentSettings{
		Description:     "Subfleet orchestrator agent.",
		Tools:           mo.None[[]string](),
		DisallowedTools: mo.None[[]string](),
		Model:           mo.None[string](),
		Effort:          mo.None[string](),
		PermissionMode:  mo.None[string](),
	}, nil)
	store.EXPECT().InspectFile(agentPath).Return(FileInspection{
		Exists:  false,
		Regular: false,
		Content: nil,
	}, nil)
	store.EXPECT().RenderAgent(AgentRenderSpec{
		Name:            "subfleet",
		Description:     "Subfleet orchestrator agent.",
		Tools:           mo.None[[]string](),
		DisallowedTools: mo.None[[]string](),
		Model:           mo.None[string](),
		Effort:          mo.None[string](),
		PermissionMode:  mo.None[string](),
		OwnershipMarker: orchestratorOwnershipMarker,
		Body:            "",
	}).Return(renderedAgent, nil)
	store.EXPECT().PlanMCPInstall(paths.MCPConfigPath, MCPServerSpec{
		Transport:  mcpTransportStdio,
		Command:    "/usr/local/bin/subfleet",
		Args:       []string{"mcp", "--managed-by-hooks"},
		TimeoutMs:  3600000,
		AlwaysLoad: true,
	}).Return(FilePlan{
		Path:    paths.MCPConfigPath,
		Existed: false,
		Changed: true,
		Updated: []byte(`{"mcpServers":{}}`),
	}, nil)
	store.EXPECT().PlanHooksInstall(paths.SettingsPath, HooksInstallSpec{
		Hooks: []HookSpec{
			{
				EventKey:    "SessionStart",
				Matcher:     "",
				BinaryPath:  "/usr/local/bin/subfleet",
				Args:        []string{"hook", "claude", "session-start", "--managed-by-hooks"},
				Timeout:     10,
				MatchSubcmd: " hook claude session-start",
			},
			{
				EventKey:    "PostToolUse",
				Matcher:     "^mcp__subfleet__.*",
				BinaryPath:  "/usr/local/bin/subfleet",
				Args:        []string{"hook", "claude", "post-tool"},
				Timeout:     10,
				MatchSubcmd: " hook claude post-tool",
			},
		},
	}).Return(FilePlan{
		Path:    paths.SettingsPath,
		Existed: false,
		Changed: true,
		Updated: []byte(`{"hooks":{}}`),
	}, nil)
	store.EXPECT().WriteFile(paths.MCPConfigPath, []byte(`{"mcpServers":{}}`)).Return(nil)
	store.EXPECT().WriteFile(paths.SettingsPath, []byte(`{"hooks":{}}`)).Return(nil)
	store.EXPECT().WriteFile(agentPath, renderedAgent).Return(nil)

	// Act by running Setup install.
	actions, err := New(store).Setup(t.Context(), setupuc.Options{
		Daemon:            setupuc.Daemon{},
		BinaryPath:        "/usr/local/bin/subfleet",
		ConfigDir:         "",
		DryRun:            false,
		Uninstall:         false,
		OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
	})

	// Assert all three files are created in order.
	require.NoError(t, err)
	require.Equal(t, []setupuc.Action{
		{Kind: setupuc.ActionCreate, Path: paths.MCPConfigPath},
		{Kind: setupuc.ActionCreate, Path: paths.SettingsPath},
		{Kind: setupuc.ActionCreate, Path: agentPath},
	}, actions)
}

// TestServiceInstallWithOrchestratorAgentAndIdempotency verifies custom agent settings pass through
// and an identical existing state skips all writes.
func TestServiceInstallWithOrchestratorAgentAndIdempotency(t *testing.T) {
	t.Parallel()

	// Arrange mock expectations where all three files already match desired bytes.
	ctrl := gomock.NewController(t)
	store := NewMockStore(ctrl)
	paths := testResolvedPaths()
	agentPath := filepath.Join(paths.AgentsDir, "lead.md")
	rawSettings := []byte(`{"description":"Lead"}`)
	renderedAgent := []byte(
		"---\nname: lead\n---\n" + orchestratorOwnershipMarker + "\n\nFollow rules.\n",
	)

	store.EXPECT().ResolvePaths("/custom/claude").Return(paths, nil)
	store.EXPECT().DecodeSettings(mo.Some(rawSettings)).Return(AgentSettings{
		Description:     "Lead",
		Tools:           mo.Some([]string{"Read"}),
		DisallowedTools: mo.Some([]string{"Bash"}),
		Model:           mo.Some("sonnet"),
		Effort:          mo.Some("high"),
		PermissionMode:  mo.Some("acceptEdits"),
	}, nil)
	store.EXPECT().InspectFile(agentPath).Return(FileInspection{
		Exists:  true,
		Regular: true,
		Content: renderedAgent,
	}, nil)
	store.EXPECT().RenderAgent(AgentRenderSpec{
		Name:            "lead",
		Description:     "Lead",
		Tools:           mo.Some([]string{"Read"}),
		DisallowedTools: mo.Some([]string{"Bash"}),
		Model:           mo.Some("sonnet"),
		Effort:          mo.Some("high"),
		PermissionMode:  mo.Some("acceptEdits"),
		OwnershipMarker: orchestratorOwnershipMarker,
		Body:            "Follow rules.",
	}).Return(renderedAgent, nil)
	store.EXPECT().PlanMCPInstall(paths.MCPConfigPath, gomock.Any()).Return(FilePlan{
		Path:    paths.MCPConfigPath,
		Existed: true,
		Changed: false,
		Updated: []byte(`{}`),
	}, nil)
	store.EXPECT().PlanHooksInstall(paths.SettingsPath, gomock.Any()).Return(FilePlan{
		Path:    paths.SettingsPath,
		Existed: true,
		Changed: false,
		Updated: []byte(`{}`),
	}, nil)

	// Act by running Setup install on already-configured files.
	actions, err := New(store).Setup(t.Context(), setupuc.Options{
		Daemon:     setupuc.Daemon{},
		BinaryPath: "/usr/local/bin/subfleet",
		ConfigDir:  "/custom/claude",
		DryRun:     false,
		Uninstall:  false,
		OrchestratorAgent: mo.Some(setupuc.OrchestratorAgent{
			Name:            "lead",
			HasInstructions: true,
			Body:            "  Follow rules.  ",
			ClientSettings:  mo.Some(rawSettings),
		}),
	})

	// Assert all actions are unchanged and WriteFile was never called.
	require.NoError(t, err)
	require.Equal(t, []setupuc.Action{
		{Kind: setupuc.ActionUnchanged, Path: paths.MCPConfigPath},
		{Kind: setupuc.ActionUnchanged, Path: paths.SettingsPath},
		{Kind: setupuc.ActionUnchanged, Path: agentPath},
	}, actions)
}

// TestServiceInstallDryRun verifies dry-run reports planned create/update/unchanged actions without writing.
func TestServiceInstallDryRun(t *testing.T) {
	t.Parallel()

	// Arrange mock expectations with one create, one update, and one unchanged file.
	ctrl := gomock.NewController(t)
	store := NewMockStore(ctrl)
	paths := testResolvedPaths()
	agentPath := filepath.Join(paths.AgentsDir, "subfleet.md")
	existingAgent := []byte("---\nname: subfleet\n---\n" + orchestratorOwnershipMarker + "\n")
	updatedAgent := []byte("---\nname: subfleet\n---\n" + orchestratorOwnershipMarker + "\n\nNew body.\n")

	store.EXPECT().ResolvePaths("").Return(paths, nil)
	store.EXPECT().DecodeSettings(mo.None[[]byte]()).Return(AgentSettings{
		Description:     "Subfleet orchestrator agent.",
		Tools:           mo.None[[]string](),
		DisallowedTools: mo.None[[]string](),
		Model:           mo.None[string](),
		Effort:          mo.None[string](),
		PermissionMode:  mo.None[string](),
	}, nil)
	store.EXPECT().InspectFile(agentPath).Return(FileInspection{
		Exists:  true,
		Regular: true,
		Content: existingAgent,
	}, nil)
	store.EXPECT().RenderAgent(gomock.Any()).Return(updatedAgent, nil)
	store.EXPECT().PlanMCPInstall(paths.MCPConfigPath, gomock.Any()).Return(FilePlan{
		Path:    paths.MCPConfigPath,
		Existed: false,
		Changed: true,
		Updated: []byte(`{"mcpServers":{}}`),
	}, nil)
	store.EXPECT().PlanHooksInstall(paths.SettingsPath, gomock.Any()).Return(FilePlan{
		Path:    paths.SettingsPath,
		Existed: true,
		Changed: false,
		Updated: []byte(`{"hooks":{}}`),
	}, nil)

	// Act by running Setup with DryRun enabled.
	actions, err := New(store).Setup(t.Context(), setupuc.Options{
		Daemon:            setupuc.Daemon{},
		BinaryPath:        "/usr/local/bin/subfleet",
		ConfigDir:         "",
		DryRun:            true,
		Uninstall:         false,
		OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
	})

	// Assert planned actions are returned without any WriteFile calls.
	require.NoError(t, err)
	require.Equal(t, []setupuc.Action{
		{Kind: setupuc.ActionCreate, Path: paths.MCPConfigPath},
		{Kind: setupuc.ActionUnchanged, Path: paths.SettingsPath},
		{Kind: setupuc.ActionUpdate, Path: agentPath},
	}, actions)
}

// TestServiceUninstall verifies uninstall updates shared files, removes all managed agents (including renamed),
// preserves foreign agents, and reports unchanged when nothing was managed.
func TestServiceUninstall(t *testing.T) {
	t.Parallel()

	t.Run("removes renamed managed agents and updates shared configs", func(t *testing.T) {
		t.Parallel()

		// Arrange existing shared files and two managed agents plus one foreign agent.
		ctrl := gomock.NewController(t)
		store := NewMockStore(ctrl)
		paths := testResolvedPaths()
		targetPath := filepath.Join(paths.AgentsDir, "subfleet.md")
		renamedPath := filepath.Join(paths.AgentsDir, "old-lead.md")
		foreignPath := filepath.Join(paths.AgentsDir, "user-agent.md")

		store.EXPECT().ResolvePaths("").Return(paths, nil)
		store.EXPECT().InspectFile(targetPath).Return(FileInspection{
			Exists:  false,
			Regular: false,
			Content: nil,
		}, nil)
		store.EXPECT().ListAgentFiles(paths.AgentsDir).Return([]ManagedAgentFile{
			{Path: renamedPath, Content: []byte("---\nname: old-lead\n---\n" + orchestratorOwnershipMarker + "\n")},
			{Path: foreignPath, Content: []byte("---\nname: user-agent\n---\nCustom agent\n")},
		}, nil)
		store.EXPECT().PlanMCPUninstall(paths.MCPConfigPath).Return(FilePlan{
			Path:    paths.MCPConfigPath,
			Existed: true,
			Changed: true,
			Updated: []byte(`{"mcpServers":{}}`),
		}, nil)
		store.EXPECT().PlanHooksUninstall(paths.SettingsPath, HooksUninstallSpec{
			Events: []HookEventMatch{
				{EventKey: "SessionStart", MatchSubcmd: " hook claude session-start"},
				{EventKey: "PostToolUse", MatchSubcmd: " hook claude post-tool"},
			},
		}).Return(FilePlan{
			Path:    paths.SettingsPath,
			Existed: true,
			Changed: true,
			Updated: []byte(`{}`),
		}, nil)
		store.EXPECT().WriteFile(paths.MCPConfigPath, []byte(`{"mcpServers":{}}`)).Return(nil)
		store.EXPECT().WriteFile(paths.SettingsPath, []byte(`{}`)).Return(nil)
		store.EXPECT().RemoveFile(renamedPath).Return(nil)

		// Act by running Setup uninstall.
		actions, err := New(store).Setup(t.Context(), setupuc.Options{
			Daemon:            setupuc.Daemon{},
			BinaryPath:        "",
			ConfigDir:         "",
			DryRun:            false,
			Uninstall:         true,
			OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
		})

		// Assert shared files report update and renamed managed agent reports remove.
		require.NoError(t, err)
		require.Equal(t, []setupuc.Action{
			{Kind: setupuc.ActionUpdate, Path: paths.MCPConfigPath},
			{Kind: setupuc.ActionUpdate, Path: paths.SettingsPath},
			{Kind: setupuc.ActionRemove, Path: renamedPath},
		}, actions)
	})

	t.Run("missing files and no managed agents report unchanged", func(t *testing.T) {
		t.Parallel()

		// Arrange absent files and empty agents directory.
		ctrl := gomock.NewController(t)
		store := NewMockStore(ctrl)
		paths := testResolvedPaths()
		targetPath := filepath.Join(paths.AgentsDir, "subfleet.md")

		store.EXPECT().ResolvePaths("").Return(paths, nil)
		store.EXPECT().InspectFile(targetPath).Return(FileInspection{
			Exists:  false,
			Regular: false,
			Content: nil,
		}, nil)
		store.EXPECT().ListAgentFiles(paths.AgentsDir).Return(nil, nil)
		store.EXPECT().PlanMCPUninstall(paths.MCPConfigPath).Return(FilePlan{
			Path:    paths.MCPConfigPath,
			Existed: false,
			Changed: false,
			Updated: nil,
		}, nil)
		store.EXPECT().PlanHooksUninstall(paths.SettingsPath, gomock.Any()).Return(FilePlan{
			Path:    paths.SettingsPath,
			Existed: false,
			Changed: false,
			Updated: nil,
		}, nil)

		// Act by running Setup uninstall.
		actions, err := New(store).Setup(t.Context(), setupuc.Options{
			Daemon:            setupuc.Daemon{},
			BinaryPath:        "",
			ConfigDir:         "",
			DryRun:            false,
			Uninstall:         true,
			OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
		})

		// Assert all three targets report unchanged without writes or deletes.
		require.NoError(t, err)
		require.Equal(t, []setupuc.Action{
			{Kind: setupuc.ActionUnchanged, Path: paths.MCPConfigPath},
			{Kind: setupuc.ActionUnchanged, Path: paths.SettingsPath},
			{Kind: setupuc.ActionUnchanged, Path: targetPath},
		}, actions)
	})

	t.Run("dry-run uninstall performs no writes or removals", func(t *testing.T) {
		t.Parallel()

		// Arrange managed files and changed shared configs.
		ctrl := gomock.NewController(t)
		store := NewMockStore(ctrl)
		paths := testResolvedPaths()
		targetPath := filepath.Join(paths.AgentsDir, "subfleet.md")

		store.EXPECT().ResolvePaths("").Return(paths, nil)
		store.EXPECT().InspectFile(targetPath).Return(FileInspection{
			Exists:  true,
			Regular: true,
			Content: []byte(orchestratorOwnershipMarker + "\n"),
		}, nil)
		store.EXPECT().ListAgentFiles(paths.AgentsDir).Return([]ManagedAgentFile{
			{Path: targetPath, Content: []byte(orchestratorOwnershipMarker + "\n")},
		}, nil)
		store.EXPECT().PlanMCPUninstall(paths.MCPConfigPath).Return(FilePlan{
			Path:    paths.MCPConfigPath,
			Existed: true,
			Changed: true,
			Updated: []byte(`{}`),
		}, nil)
		store.EXPECT().PlanHooksUninstall(paths.SettingsPath, gomock.Any()).Return(FilePlan{
			Path:    paths.SettingsPath,
			Existed: true,
			Changed: false,
			Updated: nil,
		}, nil)

		// Act by running Setup uninstall with DryRun enabled.
		actions, err := New(store).Setup(t.Context(), setupuc.Options{
			Daemon:            setupuc.Daemon{},
			BinaryPath:        "",
			ConfigDir:         "",
			DryRun:            true,
			Uninstall:         true,
			OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
		})

		// Assert planned actions match without calling WriteFile or RemoveFile.
		require.NoError(t, err)
		require.Equal(t, []setupuc.Action{
			{Kind: setupuc.ActionUpdate, Path: paths.MCPConfigPath},
			{Kind: setupuc.ActionUnchanged, Path: paths.SettingsPath},
			{Kind: setupuc.ActionRemove, Path: targetPath},
		}, actions)
	})
}

// TestServiceForeignAndSymlinkProtection verifies pre-flight rejects unmanaged or non-regular target agent files
// before planning or mutating .claude.json or settings.json on both install and uninstall.
func TestServiceForeignAndSymlinkProtection(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		uninstall  bool
		inspection FileInspection
	}{
		{
			name:      "install rejects foreign regular file",
			uninstall: false,
			inspection: FileInspection{
				Exists:  true,
				Regular: true,
				Content: []byte("---\nname: subfleet\n---\nUser owned\n"),
			},
		},
		{
			name:      "install rejects non-regular file",
			uninstall: false,
			inspection: FileInspection{
				Exists:  true,
				Regular: false,
				Content: nil,
			},
		},
		{
			name:      "uninstall rejects foreign regular file",
			uninstall: true,
			inspection: FileInspection{
				Exists:  true,
				Regular: true,
				Content: []byte("---\nname: subfleet\n---\nUser owned\n"),
			},
		},
		{
			name:      "uninstall rejects non-regular file",
			uninstall: true,
			inspection: FileInspection{
				Exists:  true,
				Regular: false,
				Content: nil,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange mock expectations stopping at InspectFile without planning or writing.
			ctrl := gomock.NewController(t)
			store := NewMockStore(ctrl)
			paths := testResolvedPaths()
			agentPath := filepath.Join(paths.AgentsDir, "subfleet.md")

			store.EXPECT().ResolvePaths("").Return(paths, nil)
			if !tc.uninstall {
				store.EXPECT().DecodeSettings(mo.None[[]byte]()).Return(AgentSettings{
					Description:     "Subfleet orchestrator agent.",
					Tools:           mo.None[[]string](),
					DisallowedTools: mo.None[[]string](),
					Model:           mo.None[string](),
					Effort:          mo.None[string](),
					PermissionMode:  mo.None[string](),
				}, nil)
			}
			store.EXPECT().InspectFile(agentPath).Return(tc.inspection, nil)

			// Act by running Setup.
			_, err := New(store).Setup(t.Context(), setupuc.Options{
				Daemon:            setupuc.Daemon{},
				BinaryPath:        "/usr/local/bin/subfleet",
				ConfigDir:         "",
				DryRun:            false,
				Uninstall:         tc.uninstall,
				OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
			})

			// Assert setup fails naming the offending target path.
			require.Error(t, err)
			require.ErrorContains(t, err, agentPath)
		})
	}
}

// TestServiceInvalidAgentNamePreFlight verifies Claude Code's agent_name rules are enforced
// before touching any store planning or write methods on both install and uninstall.
func TestServiceInvalidAgentNamePreFlight(t *testing.T) {
	t.Parallel()

	invalidNames := []struct {
		label string
		name  string
	}{
		{label: "leading dash", name: "-bad"},
		{label: "colon", name: "bad:name"},
		{label: "forward slash", name: "a/b"},
		{label: "backslash", name: `a\b`},
		{label: "exceeds 256 bytes", name: strings.Repeat("a", maxClaudeAgentNameLen+1)},
		{label: "whitespace", name: "bad name"},
		{label: "control character", name: "bad\x1bname"},
		{label: "nul byte", name: "bad\x00name"},
		{label: "single dot", name: "."},
		{label: "double dot", name: ".."},
		{label: "invalid utf8", name: string([]byte{0xff, 0xfe})},
	}

	for _, tc := range invalidNames {
		for _, uninstall := range []bool{false, true} {
			mode := "install"
			if uninstall {
				mode = "uninstall"
			}
			t.Run(mode+"/"+tc.label, func(t *testing.T) {
				t.Parallel()

				// Arrange store expecting only ResolvePaths before name validation fails.
				ctrl := gomock.NewController(t)
				store := NewMockStore(ctrl)
				store.EXPECT().ResolvePaths("").Return(testResolvedPaths(), nil)

				// Act by invoking Setup with the invalid agent name.
				_, err := New(store).Setup(t.Context(), setupuc.Options{
					Daemon:     setupuc.Daemon{},
					BinaryPath: "/usr/local/bin/subfleet",
					ConfigDir:  "",
					DryRun:     false,
					Uninstall:  uninstall,
					OrchestratorAgent: mo.Some(setupuc.OrchestratorAgent{
						Name:            tc.name,
						HasInstructions: false,
						Body:            "",
						ClientSettings:  mo.None[[]byte](),
					}),
				})

				// Assert setup rejects the invalid agent name.
				require.Error(t, err)
			})
		}
	}
}

// TestServiceErrorPropagation verifies context cancellation, missing binary path, decode errors, and plan errors.
func TestServiceErrorPropagation(t *testing.T) {
	t.Parallel()

	t.Run("canceled context", func(t *testing.T) {
		t.Parallel()

		// Arrange canceled context.
		ctrl := gomock.NewController(t)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		// Act & Assert Setup returns context.Canceled immediately.
		_, err := New(NewMockStore(ctrl)).Setup(ctx, setupuc.Options{
			Daemon:            setupuc.Daemon{},
			BinaryPath:        "/usr/local/bin/subfleet",
			ConfigDir:         "",
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
		})
		require.ErrorIs(t, err, context.Canceled)
	})

	t.Run("missing binary path on install", func(t *testing.T) {
		t.Parallel()

		// Arrange store with resolved paths.
		ctrl := gomock.NewController(t)
		store := NewMockStore(ctrl)
		store.EXPECT().ResolvePaths("").Return(testResolvedPaths(), nil)

		// Act & Assert empty binary path returns an error.
		_, err := New(store).Setup(t.Context(), setupuc.Options{
			Daemon:            setupuc.Daemon{},
			BinaryPath:        "   ",
			ConfigDir:         "",
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
		})
		require.Error(t, err)
	})

	t.Run("settings decode error", func(t *testing.T) {
		t.Parallel()

		// Arrange store failing on DecodeSettings.
		ctrl := gomock.NewController(t)
		store := NewMockStore(ctrl)
		store.EXPECT().ResolvePaths("").Return(testResolvedPaths(), nil)
		store.EXPECT().DecodeSettings(mo.None[[]byte]()).Return(AgentSettings{}, errors.New("bad settings"))

		// Act & Assert decode error is propagated.
		_, err := New(store).Setup(t.Context(), setupuc.Options{
			Daemon:            setupuc.Daemon{},
			BinaryPath:        "/usr/local/bin/subfleet",
			ConfigDir:         "",
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
		})
		require.ErrorContains(t, err, "bad settings")
	})

	t.Run("hooks plan error prevents writing .claude.json", func(t *testing.T) {
		t.Parallel()

		// Arrange store where MCP plan succeeds but hooks plan fails.
		ctrl := gomock.NewController(t)
		store := NewMockStore(ctrl)
		paths := testResolvedPaths()
		agentPath := filepath.Join(paths.AgentsDir, "subfleet.md")

		store.EXPECT().ResolvePaths("").Return(paths, nil)
		store.EXPECT().DecodeSettings(mo.None[[]byte]()).Return(AgentSettings{
			Description:     "Subfleet orchestrator agent.",
			Tools:           mo.None[[]string](),
			DisallowedTools: mo.None[[]string](),
			Model:           mo.None[string](),
			Effort:          mo.None[string](),
			PermissionMode:  mo.None[string](),
		}, nil)
		store.EXPECT().InspectFile(agentPath).Return(FileInspection{
			Exists:  false,
			Regular: false,
			Content: nil,
		}, nil)
		store.EXPECT().RenderAgent(gomock.Any()).Return([]byte(orchestratorOwnershipMarker+"\n"), nil)
		store.EXPECT().PlanMCPInstall(paths.MCPConfigPath, gomock.Any()).Return(FilePlan{
			Path:    paths.MCPConfigPath,
			Existed: false,
			Changed: true,
			Updated: []byte(`{}`),
		}, nil)
		store.EXPECT().
			PlanHooksInstall(paths.SettingsPath, gomock.Any()).
			Return(FilePlan{}, errors.New("bad settings.json"))

		// Act & Assert error is returned and WriteFile is never invoked.
		_, err := New(store).Setup(t.Context(), setupuc.Options{
			Daemon:            setupuc.Daemon{},
			BinaryPath:        "/usr/local/bin/subfleet",
			ConfigDir:         "",
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
		})
		require.ErrorContains(t, err, "bad settings.json")
	})
}
