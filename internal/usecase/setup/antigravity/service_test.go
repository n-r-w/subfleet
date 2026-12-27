//go:build !integration

package antigravity

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/client"
	setupuc "github.com/n-r-w/subfleet/internal/usecase/setup"
)

// TestHasOwnershipMarker checks exact line matching for Subfleet ownership markers.
func TestHasOwnershipMarker(t *testing.T) {
	t.Parallel()

	// Arrange inputs with exact marker, CRLF marker, inline mention, and absent marker.
	unixMarked := []byte("---\nname: subfleet\n---\n" + orchestratorOwnershipMarker + "\n")
	crlfMarked := []byte("---\r\nname: subfleet\r\n---\r\n" + orchestratorOwnershipMarker + "\r\n")
	inlineMention := []byte("note: " + orchestratorOwnershipMarker + "\n")
	unmarked := []byte("---\nname: main\n---\nUser authored.\n")

	// Act & Assert only exact standalone marker lines match.
	require.True(t, hasOwnershipMarker(unixMarked))
	require.True(t, hasOwnershipMarker(crlfMarked))
	require.False(t, hasOwnershipMarker(inlineMention))
	require.False(t, hasOwnershipMarker(unmarked))
}

// TestServiceInstall verifies install, dry-run, agent materialization, and pre-flight ownership checks.
func TestServiceInstall(t *testing.T) {
	t.Parallel()

	t.Run("installs MCP, hooks, and materialized agent and reports actions", func(t *testing.T) {
		t.Parallel()

		// Arrange mocked Store for a fresh install with instructions and explicit tools.
		ctrl := gomock.NewController(t)
		store := NewMockStore(ctrl)
		cfgDir := "/tmp/gemini"
		mcpPath := filepath.Join(cfgDir, mcpConfigFileName)
		hooksPath := filepath.Join(cfgDir, hooksConfigFileName)
		agentPath := filepath.Join(cfgDir, agentsSubDir, "subfleet.md")
		renderedAgent := []byte("---\nname: subfleet\n---\n" + orchestratorOwnershipMarker + "\n\nBody\n")

		store.EXPECT().ResolveConfigDir(cfgDir).Return(cfgDir, nil)
		store.EXPECT().DecodeSettings(mo.Some([]byte(`{"tools":["read_file"]}`))).Return(Settings{
			Description: "Custom.",
			Tools:       mo.Some([]string{"read_file"}),
		}, nil)
		store.EXPECT().InspectFile(agentPath).Return(FileState{
			Exists:  false,
			Regular: false,
			Content: nil,
		}, nil)
		store.EXPECT().RenderAgent(AgentSpec{
			Name:            "subfleet",
			Description:     "Custom.",
			Tools:           mo.Some([]string{"read_file"}),
			OwnershipMarker: orchestratorOwnershipMarker,
			Body:            "Body",
		}).Return(renderedAgent, nil)
		svc := New(store)
		require.Equal(t, client.Antigravity, svc.Name())

		wantMCP := svc.buildMCPServerSpec("/bin/subfleet", setupuc.Daemon{})
		wantHooks := svc.buildHooksSpec("/bin/subfleet", setupuc.Daemon{})
		require.Equal(t, "subfleet", wantMCP.ServerKey)
		require.Equal(t, []string{"mcp", "--managed-by-hooks"}, wantMCP.Args)
		require.Equal(t, -1, wantMCP.TimeoutSeconds)
		require.Len(t, wantMCP.Tools, 10)
		require.Equal(t, "subfleet", wantHooks.GroupKey)
		require.Equal(
			t,
			[]string{"hook", "antigravity", "session-start", "--managed-by-hooks"},
			wantHooks.SessionStart[0].Args,
		)
		require.Equal(t, []string{"hook", "antigravity", "post-tool"}, wantHooks.PostToolUse[0].Hooks[0].Args)
		require.Equal(
			t,
			[]string{"hook", "antigravity", "pre-invocation", "--managed-by-hooks"},
			wantHooks.PreInvocation[0].Args,
		)

		store.EXPECT().PlanMCPInstall(mcpPath, wantMCP).Return(ConfigPlan{
			Path:    mcpPath,
			Existed: false,
			Changed: true,
			Updated: []byte(`{"mcp":1}`),
		}, nil)
		store.EXPECT().WriteFile(mcpPath, []byte(`{"mcp":1}`)).Return(nil)
		store.EXPECT().PlanHooksInstall(hooksPath, wantHooks).Return(ConfigPlan{
			Path:    hooksPath,
			Existed: true,
			Changed: true,
			Updated: []byte(`{"hooks":1}`),
		}, nil)
		store.EXPECT().WriteFile(hooksPath, []byte(`{"hooks":1}`)).Return(nil)
		store.EXPECT().WriteFile(agentPath, renderedAgent).Return(nil)

		// Act run live install.
		actions, err := svc.Setup(t.Context(), setupuc.Options{
			Daemon:     setupuc.Daemon{},
			BinaryPath: "/bin/subfleet",
			ConfigDir:  cfgDir,
			DryRun:     false,
			Uninstall:  false,
			OrchestratorAgent: mo.Some(setupuc.OrchestratorAgent{
				Name:            "subfleet",
				HasInstructions: true,
				Body:            "Body",
				ClientSettings:  mo.Some([]byte(`{"tools":["read_file"]}`)),
			}),
		})

		// Assert exact actions in order.
		require.NoError(t, err)
		require.Equal(t, []setupuc.Action{
			{Kind: setupuc.ActionCreate, Path: mcpPath},
			{Kind: setupuc.ActionUpdate, Path: hooksPath},
			{Kind: setupuc.ActionCreate, Path: agentPath},
		}, actions)
	})

	t.Run("dry-run skips writes and grants-only skips agent materialization", func(t *testing.T) {
		t.Parallel()

		// Arrange mocked Store where WriteFile must never be invoked.
		ctrl := gomock.NewController(t)
		store := NewMockStore(ctrl)
		cfgDir := "/tmp/gemini"
		mcpPath := filepath.Join(cfgDir, mcpConfigFileName)
		hooksPath := filepath.Join(cfgDir, hooksConfigFileName)

		store.EXPECT().ResolveConfigDir("").Return(cfgDir, nil)
		store.EXPECT().DecodeSettings(mo.None[[]byte]()).Return(Settings{
			Description: "Default.",
			Tools:       mo.None[[]string](),
		}, nil)
		svc := New(store)
		store.EXPECT().
			PlanMCPInstall(mcpPath, svc.buildMCPServerSpec("/bin/subfleet", setupuc.Daemon{})).
			Return(ConfigPlan{
				Path:    mcpPath,
				Existed: true,
				Changed: false,
				Updated: nil,
			}, nil)
		store.EXPECT().
			PlanHooksInstall(hooksPath, svc.buildHooksSpec("/bin/subfleet", setupuc.Daemon{})).
			Return(ConfigPlan{
				Path:    hooksPath,
				Existed: false,
				Changed: true,
				Updated: []byte(`{}`),
			}, nil)

		// Act run dry-run install with grants-only orchestrator config.
		actions, err := svc.Setup(t.Context(), setupuc.Options{
			Daemon:     setupuc.Daemon{},
			BinaryPath: "/bin/subfleet",
			ConfigDir:  "",
			DryRun:     true,
			Uninstall:  false,
			OrchestratorAgent: mo.Some(setupuc.OrchestratorAgent{
				Name:            "subfleet",
				HasInstructions: false,
				Body:            "",
				ClientSettings:  mo.None[[]byte](),
			}),
		})

		// Assert only MCP and hooks actions are returned without any agent action.
		require.NoError(t, err)
		require.Equal(t, []setupuc.Action{
			{Kind: setupuc.ActionUnchanged, Path: mcpPath},
			{Kind: setupuc.ActionCreate, Path: hooksPath},
		}, actions)
	})

	t.Run("rejects foreign and non-regular agent targets before touching config files", func(t *testing.T) {
		t.Parallel()

		for _, tc := range []struct {
			name      string
			fileState FileState
			wantErr   string
		}{
			{
				name: "unmarked foreign file",
				fileState: FileState{
					Exists:  true,
					Regular: true,
					Content: []byte("hand-written"),
				},
				wantErr: "not managed by Subfleet",
			},
			{
				name: "non-regular symlink or dir",
				fileState: FileState{
					Exists:  true,
					Regular: false,
					Content: nil,
				},
				wantErr: "not a regular file",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				// Arrange mocked Store returning the conflicting target file state.
				ctrl := gomock.NewController(t)
				store := NewMockStore(ctrl)
				cfgDir := "/tmp/gemini"
				agentPath := filepath.Join(cfgDir, agentsSubDir, "main.md")

				store.EXPECT().ResolveConfigDir(cfgDir).Return(cfgDir, nil)
				store.EXPECT().DecodeSettings(mo.None[[]byte]()).Return(Settings{
					Description: "Default.",
					Tools:       mo.None[[]string](),
				}, nil)
				store.EXPECT().InspectFile(agentPath).Return(tc.fileState, nil)

				// Act run install against the conflicting target.
				svc := New(store)
				_, err := svc.Setup(t.Context(), setupuc.Options{
					Daemon:     setupuc.Daemon{},
					BinaryPath: "/bin/subfleet",
					ConfigDir:  cfgDir,
					DryRun:     false,
					Uninstall:  false,
					OrchestratorAgent: mo.Some(setupuc.OrchestratorAgent{
						Name:            "main",
						HasInstructions: true,
						Body:            "Instructions.",
						ClientSettings:  mo.None[[]byte](),
					}),
				})

				// Assert pre-flight rejects the target before touching config files.
				require.ErrorContains(t, err, tc.wantErr)
			})
		}
	})

	t.Run("rejects empty binary path and canceled context", func(t *testing.T) {
		t.Parallel()

		// Arrange mocked Store with a resolved config directory.
		ctrl := gomock.NewController(t)
		store := NewMockStore(ctrl)
		store.EXPECT().ResolveConfigDir("").Return("/tmp/gemini", nil)

		svc := New(store)

		// Act & Assert empty binary path returns an error.
		_, err := svc.Setup(t.Context(), setupuc.Options{
			Daemon:            setupuc.Daemon{},
			BinaryPath:        "   ",
			ConfigDir:         "",
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
		})
		require.ErrorContains(t, err, "binary path")

		// Act & Assert canceled context returns context.Canceled immediately.
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, err = svc.Setup(ctx, setupuc.Options{
			Daemon:            setupuc.Daemon{},
			BinaryPath:        "/bin/subfleet",
			ConfigDir:         "",
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
		})
		require.ErrorIs(t, err, context.Canceled)
	})
}

// TestServiceUninstall verifies ownership filtering, pre-flight checks, dry-run, and configured unchanged reporting.
func TestServiceUninstall(t *testing.T) {
	t.Parallel()

	t.Run("removes only ownership-marked agents and skips foreign files", func(t *testing.T) {
		t.Parallel()

		// Arrange mocked Store with one managed and one foreign agent file.
		ctrl := gomock.NewController(t)
		store := NewMockStore(ctrl)
		cfgDir := "/tmp/gemini"
		mcpPath := filepath.Join(cfgDir, mcpConfigFileName)
		hooksPath := filepath.Join(cfgDir, hooksConfigFileName)
		agentsDir := filepath.Join(cfgDir, agentsSubDir)
		defaultTarget := filepath.Join(agentsDir, "subfleet.md")
		managedPath := filepath.Join(agentsDir, "custom.md")
		foreignPath := filepath.Join(agentsDir, "main.md")

		store.EXPECT().ResolveConfigDir(cfgDir).Return(cfgDir, nil)
		store.EXPECT().InspectFile(defaultTarget).Return(FileState{
			Exists:  false,
			Regular: false,
			Content: nil,
		}, nil)
		store.EXPECT().ListAgentFiles(agentsDir).Return([]AgentFile{
			{Path: managedPath, Content: []byte("---\n---\n" + orchestratorOwnershipMarker + "\n")},
			{Path: foreignPath, Content: []byte("---\n---\nuser file\n")},
		}, nil)
		store.EXPECT().PlanMCPUninstall(mcpPath, client.SubfleetServerKey).Return(ConfigPlan{
			Path:    mcpPath,
			Existed: true,
			Changed: true,
			Updated: []byte(`{"mcpServers":{}}`),
		}, nil)
		store.EXPECT().WriteFile(mcpPath, []byte(`{"mcpServers":{}}`)).Return(nil)
		store.EXPECT().PlanHooksUninstall(hooksPath, client.SubfleetServerKey).Return(ConfigPlan{
			Path:    hooksPath,
			Existed: true,
			Changed: false,
			Updated: nil,
		}, nil)
		store.EXPECT().RemoveFile(managedPath).Return(nil)

		svc := New(store)

		// Act run uninstall.
		actions, err := svc.Setup(t.Context(), setupuc.Options{
			Daemon:            setupuc.Daemon{},
			BinaryPath:        "",
			ConfigDir:         cfgDir,
			DryRun:            false,
			Uninstall:         true,
			OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
		})

		// Assert MCP removed, hooks unchanged, only managed agent removed.
		require.NoError(t, err)
		require.Equal(t, []setupuc.Action{
			{Kind: setupuc.ActionRemove, Path: mcpPath},
			{Kind: setupuc.ActionUnchanged, Path: hooksPath},
			{Kind: setupuc.ActionRemove, Path: managedPath},
		}, actions)
	})

	t.Run("reports unchanged target only when configured and no managed agents exist", func(t *testing.T) {
		t.Parallel()

		// Arrange mocked Store with no managed agents and unchanged MCP/hooks plans.
		ctrl := gomock.NewController(t)
		store := NewMockStore(ctrl)
		cfgDir := "/tmp/gemini"
		mcpPath := filepath.Join(cfgDir, mcpConfigFileName)
		hooksPath := filepath.Join(cfgDir, hooksConfigFileName)
		agentsDir := filepath.Join(cfgDir, agentsSubDir)
		targetPath := filepath.Join(agentsDir, "subfleet.md")

		store.EXPECT().ResolveConfigDir(cfgDir).Return(cfgDir, nil)
		store.EXPECT().DecodeSettings(mo.None[[]byte]()).Return(Settings{
			Description: "Default.",
			Tools:       mo.None[[]string](),
		}, nil)
		store.EXPECT().InspectFile(targetPath).Return(FileState{
			Exists:  false,
			Regular: false,
			Content: nil,
		}, nil)
		store.EXPECT().ListAgentFiles(agentsDir).Return(nil, nil)
		store.EXPECT().PlanMCPUninstall(mcpPath, client.SubfleetServerKey).Return(ConfigPlan{
			Path:    mcpPath,
			Existed: false,
			Changed: false,
			Updated: nil,
		}, nil)
		store.EXPECT().PlanHooksUninstall(hooksPath, client.SubfleetServerKey).Return(ConfigPlan{
			Path:    hooksPath,
			Existed: false,
			Changed: false,
			Updated: nil,
		}, nil)

		// Act run dry-run uninstall with configured orchestrator instructions.
		svc := New(store)
		actions, err := svc.Setup(t.Context(), setupuc.Options{
			Daemon:     setupuc.Daemon{},
			BinaryPath: "",
			ConfigDir:  cfgDir,
			DryRun:     true,
			Uninstall:  true,
			OrchestratorAgent: mo.Some(setupuc.OrchestratorAgent{
				Name:            "subfleet",
				HasInstructions: true,
				Body:            "",
				ClientSettings:  mo.None[[]byte](),
			}),
		})

		// Assert all three targets report unchanged.
		require.NoError(t, err)
		require.Equal(t, []setupuc.Action{
			{Kind: setupuc.ActionUnchanged, Path: mcpPath},
			{Kind: setupuc.ActionUnchanged, Path: hooksPath},
			{Kind: setupuc.ActionUnchanged, Path: targetPath},
		}, actions)
	})

	t.Run("refuses uninstall on unmarked foreign target before touching MCP or hooks", func(t *testing.T) {
		t.Parallel()

		// Arrange mocked Store with an unmarked foreign agent file at the target path.
		ctrl := gomock.NewController(t)
		store := NewMockStore(ctrl)
		cfgDir := "/tmp/gemini"
		targetPath := filepath.Join(cfgDir, agentsSubDir, "main.md")

		store.EXPECT().ResolveConfigDir(cfgDir).Return(cfgDir, nil)
		store.EXPECT().DecodeSettings(mo.None[[]byte]()).Return(Settings{
			Description: "Default.",
			Tools:       mo.None[[]string](),
		}, nil)
		store.EXPECT().InspectFile(targetPath).Return(FileState{
			Exists:  true,
			Regular: true,
			Content: []byte("foreign content"),
		}, nil)

		// Act run uninstall against the foreign target.
		svc := New(store)
		_, err := svc.Setup(t.Context(), setupuc.Options{
			Daemon:     setupuc.Daemon{},
			BinaryPath: "",
			ConfigDir:  cfgDir,
			DryRun:     false,
			Uninstall:  true,
			OrchestratorAgent: mo.Some(setupuc.OrchestratorAgent{
				Name:            "main",
				HasInstructions: true,
				Body:            "",
				ClientSettings:  mo.None[[]byte](),
			}),
		})

		// Assert uninstall refuses removal before planning MCP or hooks.
		require.ErrorContains(t, err, "refusing to remove")
	})
}
