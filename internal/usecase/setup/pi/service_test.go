//go:build !integration

package pi

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	domainclient "github.com/n-r-w/subfleet/internal/domain/client"
	domainconfig "github.com/n-r-w/subfleet/internal/domain/config"
	setupuc "github.com/n-r-w/subfleet/internal/usecase/setup"
)

// TestHasOwnershipMarker verifies that only an exact match on line 1 satisfies ownership verification.
func TestHasOwnershipMarker(t *testing.T) {
	t.Parallel()

	// Act & Assert ownership marker detection on line 1 with LF, CRLF, and non-matching positions.
	require.True(t, hasOwnershipMarker([]byte(extensionOwnershipMarker+"\nexport default function() {}\n")))
	require.True(t, hasOwnershipMarker([]byte(extensionOwnershipMarker+"\r\nexport default function() {}\r\n")))
	require.True(t, hasOwnershipMarker([]byte(extensionOwnershipMarker)))
	require.False(t, hasOwnershipMarker([]byte("// user header\n"+extensionOwnershipMarker+"\n")))
	require.False(t, hasOwnershipMarker([]byte(" "+extensionOwnershipMarker+"\n")))
	require.False(t, hasOwnershipMarker([]byte("export default function() {}\n")))
	require.False(t, hasOwnershipMarker(nil))
}

// TestServiceInstall verifies Pi setup install planning, pre-flight validation, dry-run, and idempotency.
func TestServiceInstall(t *testing.T) {
	t.Parallel()

	const (
		configDir  = "/tmp/pi-agent"
		binaryPath = "/usr/local/bin/subfleet"
	)
	mcpPath := filepath.Join(configDir, mcpConfigFileName)
	extPath := filepath.Join(configDir, extensionsSubDir, extensionFileName)
	renderedExt := []byte(extensionOwnershipMarker + "\nexport default function() {}\n")
	mcpBytes := []byte("{\"mcpServers\":{\"subfleet\":{}}}\n")

	t.Run("install without orchestrator config uses default flag and writes both files", func(t *testing.T) {
		t.Parallel()

		// Arrange mock store for fresh install without orchestrator settings.
		ctrl := gomock.NewController(t)
		store := NewMockStore(ctrl)
		svc := New(store)
		require.Equal(t, domainclient.Pi, svc.Name())

		store.EXPECT().ResolveConfigDir("").Return(configDir, nil)
		store.EXPECT().InspectFile(extPath).Return(FileState{
			Exists:  false,
			Regular: false,
			Content: nil,
		}, nil)
		store.EXPECT().RenderExtension(ExtensionSpec{
			HookArgs:            nil,
			BinaryPath:          binaryPath,
			ClientName:          domainclient.Pi,
			FlagName:            domainconfig.DefaultOrchestratorAgentName,
			OwnershipMarker:     extensionOwnershipMarker,
			Instructions:        "",
			ReplaceSystemPrompt: false,
			Tools:               mo.None[[]string](),
			ExcludeTools:        mo.None[[]string](),
		}).Return(renderedExt, nil)
		store.EXPECT().PlanMCPInstall(mcpPath, MCPServerSpec{
			ServerKey:      subfleetServerKey,
			Command:        binaryPath,
			Args:           []string{mcpCommandArg, managedByHooksFlag},
			Exposure:       mcpExposureDirect,
			ToolExposure:   map[string]string{mcpMemoryToolsPattern: mcpExposureDeferred},
			TimeoutSeconds: mcpTimeoutSeconds,
		}).Return(PlannedWrite{
			Action:  setupuc.ActionCreate,
			Content: mcpBytes,
		}, nil)
		store.EXPECT().WriteFile(mcpPath, mcpBytes).Return(nil)
		store.EXPECT().WriteFile(extPath, renderedExt).Return(nil)

		// Act: run install.
		actions, err := svc.Setup(t.Context(), setupuc.Options{
			Daemon:            setupuc.Daemon{},
			BinaryPath:        binaryPath,
			ConfigDir:         "",
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
		})

		// Assert both files are reported as created.
		require.NoError(t, err)
		require.Equal(t, []setupuc.Action{
			{Kind: setupuc.ActionCreate, Path: mcpPath},
			{Kind: setupuc.ActionCreate, Path: extPath},
		}, actions)
	})

	t.Run("install with orchestrator config decodes settings and updates owned extension", func(t *testing.T) {
		t.Parallel()

		// Arrange mock store with custom agent name, decoded Pi settings, and existing owned extension.
		ctrl := gomock.NewController(t)
		store := NewMockStore(ctrl)
		svc := New(store)

		rawSettings := mo.Some([]byte(`{"tools":["read"],"exclude_tools":["bash"],"replace_system_prompt":true}`))
		decoded := Settings{
			Tools:               mo.Some([]string{"read"}),
			ExcludeTools:        mo.Some([]string{"bash"}),
			ReplaceSystemPrompt: true,
		}
		oldExt := []byte(extensionOwnershipMarker + "\n// older\n")

		store.EXPECT().ResolveConfigDir(configDir).Return(configDir, nil)
		store.EXPECT().DecodeSettings(rawSettings).Return(decoded, nil)
		store.EXPECT().InspectFile(extPath).Return(FileState{
			Exists:  true,
			Regular: true,
			Content: oldExt,
		}, nil)
		store.EXPECT().RenderExtension(ExtensionSpec{
			HookArgs:            nil,
			BinaryPath:          binaryPath,
			ClientName:          domainclient.Pi,
			FlagName:            "orchestrator_v2",
			OwnershipMarker:     extensionOwnershipMarker,
			Instructions:        "Coordinate subagents.",
			ReplaceSystemPrompt: true,
			Tools:               decoded.Tools,
			ExcludeTools:        decoded.ExcludeTools,
		}).Return(renderedExt, nil)
		store.EXPECT().PlanMCPInstall(mcpPath, gomock.Any()).Return(
			PlannedWrite{
				Action:  setupuc.ActionUpdate,
				Content: mcpBytes,
			},
			nil,
		)
		store.EXPECT().WriteFile(mcpPath, mcpBytes).Return(nil)
		store.EXPECT().WriteFile(extPath, renderedExt).Return(nil)

		// Act: run install with orchestrator agent.
		actions, err := svc.Setup(t.Context(), setupuc.Options{
			Daemon:     setupuc.Daemon{},
			BinaryPath: binaryPath,
			ConfigDir:  configDir,
			DryRun:     false,
			Uninstall:  false,
			OrchestratorAgent: mo.Some(setupuc.OrchestratorAgent{
				Name:            "orchestrator_v2",
				HasInstructions: true,
				Body:            "  Coordinate subagents.\n",
				ClientSettings:  rawSettings,
			}),
		})

		// Assert both files are reported as updated.
		require.NoError(t, err)
		require.Equal(t, []setupuc.Action{
			{Kind: setupuc.ActionUpdate, Path: mcpPath},
			{Kind: setupuc.ActionUpdate, Path: extPath},
		}, actions)
	})

	t.Run("no-write install cases (unchanged and dry-run)", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			name      string
			dryRun    bool
			extState  FileState
			mcpPlan   PlannedWrite
			wantKinds []setupuc.ActionKind
		}{
			{
				name:   "unchanged install performs no writes",
				dryRun: false,
				extState: FileState{
					Exists:  true,
					Regular: true,
					Content: renderedExt,
				},
				mcpPlan: PlannedWrite{
					Action:  setupuc.ActionUnchanged,
					Content: nil,
				},
				wantKinds: []setupuc.ActionKind{setupuc.ActionUnchanged, setupuc.ActionUnchanged},
			},
			{
				name:   "dry-run plans install without writing files",
				dryRun: true,
				extState: FileState{
					Exists:  false,
					Regular: false,
					Content: nil,
				},
				mcpPlan: PlannedWrite{
					Action:  setupuc.ActionCreate,
					Content: mcpBytes,
				},
				wantKinds: []setupuc.ActionKind{setupuc.ActionCreate, setupuc.ActionCreate},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				// Arrange store expecting no WriteFile calls.
				ctrl := gomock.NewController(t)
				store := NewMockStore(ctrl)
				svc := New(store)

				store.EXPECT().ResolveConfigDir("").Return(configDir, nil)
				store.EXPECT().InspectFile(extPath).Return(tc.extState, nil)
				store.EXPECT().RenderExtension(gomock.Any()).Return(renderedExt, nil)
				store.EXPECT().PlanMCPInstall(mcpPath, gomock.Any()).Return(tc.mcpPlan, nil)

				// Act: run install.
				actions, err := svc.Setup(t.Context(), setupuc.Options{
					Daemon:            setupuc.Daemon{},
					BinaryPath:        binaryPath,
					ConfigDir:         "",
					DryRun:            tc.dryRun,
					Uninstall:         false,
					OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
				})

				// Assert expected actions without disk mutation.
				require.NoError(t, err)
				require.Equal(t, []setupuc.Action{
					{Kind: tc.wantKinds[0], Path: mcpPath},
					{Kind: tc.wantKinds[1], Path: extPath},
				}, actions)
			})
		}
	})

	t.Run("invalid flag syntax fails before inspecting or writing files", func(t *testing.T) {
		t.Parallel()

		for _, badName := range []string{"-leading-dash", "_leading-underscore", "has space", "dot.name", "   "} {
			// Arrange store expecting only ResolveConfigDir.
			ctrl := gomock.NewController(t)
			store := NewMockStore(ctrl)
			svc := New(store)
			store.EXPECT().ResolveConfigDir("").Return(configDir, nil)

			// Act: run install with invalid flag name.
			_, err := svc.Setup(t.Context(), setupuc.Options{
				Daemon:     setupuc.Daemon{},
				BinaryPath: binaryPath,
				ConfigDir:  "",
				DryRun:     false,
				Uninstall:  false,
				OrchestratorAgent: mo.Some(setupuc.OrchestratorAgent{
					Name:            badName,
					HasInstructions: false,
					Body:            "",
					ClientSettings:  mo.None[[]byte](),
				}),
			})

			// Assert descriptive error without touching store.
			require.Error(t, err)
			require.ErrorContains(t, err, "agent_name")
		}
	})

	t.Run(
		"reserved flag error from RenderExtension fails pre-flight before MCP planning or writes",
		func(t *testing.T) {
			t.Parallel()

			// Arrange store where RenderExtension rejects a reserved Pi CLI flag.
			ctrl := gomock.NewController(t)
			store := NewMockStore(ctrl)
			svc := New(store)

			store.EXPECT().ResolveConfigDir("").Return(configDir, nil)
			store.EXPECT().DecodeSettings(mo.None[[]byte]()).Return(Settings{
				Tools:               mo.None[[]string](),
				ExcludeTools:        mo.None[[]string](),
				ReplaceSystemPrompt: false,
			}, nil)
			store.EXPECT().InspectFile(extPath).Return(FileState{
				Exists:  false,
				Regular: false,
				Content: nil,
			}, nil)
			store.EXPECT().
				RenderExtension(gomock.Any()).
				Return(nil, errors.New("conflicts with reserved Pi CLI flag --tools"))

			// Act: run install with reserved flag name.
			_, err := svc.Setup(t.Context(), setupuc.Options{
				Daemon:     setupuc.Daemon{},
				BinaryPath: binaryPath,
				ConfigDir:  "",
				DryRun:     false,
				Uninstall:  false,
				OrchestratorAgent: mo.Some(setupuc.OrchestratorAgent{
					Name:            "tools",
					HasInstructions: false,
					Body:            "",
					ClientSettings:  mo.None[[]byte](),
				}),
			})

			// Assert error returned and neither PlanMCPInstall nor WriteFile was invoked.
			require.ErrorContains(t, err, "--tools")
		},
	)

	t.Run("foreign extension file fails pre-flight without mutating mcp.json", func(t *testing.T) {
		t.Parallel()

		// Arrange store returning an existing regular file without the line-1 ownership marker.
		ctrl := gomock.NewController(t)
		store := NewMockStore(ctrl)
		svc := New(store)

		store.EXPECT().ResolveConfigDir("").Return(configDir, nil)
		store.EXPECT().InspectFile(extPath).Return(FileState{
			Exists:  true,
			Regular: true,
			Content: []byte("// user-authored extension\n" + extensionOwnershipMarker + "\n"),
		}, nil)

		// Act: run install.
		_, err := svc.Setup(t.Context(), setupuc.Options{
			Daemon:            setupuc.Daemon{},
			BinaryPath:        binaryPath,
			ConfigDir:         "",
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
		})

		// Assert pre-flight rejection without any writes.
		require.ErrorContains(t, err, "not managed by Subfleet")
	})

	t.Run("non-regular extension path fails pre-flight without mutating mcp.json", func(t *testing.T) {
		t.Parallel()

		// Arrange store returning a symlink / non-regular path.
		ctrl := gomock.NewController(t)
		store := NewMockStore(ctrl)
		svc := New(store)

		store.EXPECT().ResolveConfigDir("").Return(configDir, nil)
		store.EXPECT().InspectFile(extPath).Return(FileState{
			Exists:  true,
			Regular: false,
			Content: nil,
		}, nil)

		// Act: run install.
		_, err := svc.Setup(t.Context(), setupuc.Options{
			Daemon:            setupuc.Daemon{},
			BinaryPath:        binaryPath,
			ConfigDir:         "",
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
		})

		// Assert pre-flight rejection.
		require.ErrorContains(t, err, "not a regular file")
	})

	t.Run("empty binary path and canceled context return errors", func(t *testing.T) {
		t.Parallel()

		ctrl := gomock.NewController(t)
		store := NewMockStore(ctrl)
		svc := New(store)

		// Act & Assert canceled context returns context error immediately.
		canceledCtx, cancel := context.WithCancel(t.Context())
		cancel()
		_, err := svc.Setup(canceledCtx, setupuc.Options{
			Daemon:            setupuc.Daemon{},
			BinaryPath:        binaryPath,
			ConfigDir:         "",
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
		})
		require.ErrorIs(t, err, context.Canceled)

		// Act & Assert blank binary path fails after resolving config dir.
		store.EXPECT().ResolveConfigDir("").Return(configDir, nil)
		_, err = svc.Setup(t.Context(), setupuc.Options{
			Daemon:            setupuc.Daemon{},
			BinaryPath:        "   ",
			ConfigDir:         "",
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
		})
		require.ErrorContains(t, err, "binary path")
	})
}

// TestServiceUninstall verifies Pi setup uninstall ownership checks, resilience to edited config, and dry-run.
func TestServiceUninstall(t *testing.T) {
	t.Parallel()

	const configDir = "/tmp/pi-agent"
	mcpPath := filepath.Join(configDir, mcpConfigFileName)
	extPath := filepath.Join(configDir, extensionsSubDir, extensionFileName)
	ownedExt := []byte(extensionOwnershipMarker + "\nexport default function() {}\n")
	updatedMCP := []byte("{\"mcpServers\":{}}\n")

	t.Run(
		"removes owned extension and updates mcp.json while ignoring bad agent_name and settings",
		func(t *testing.T) {
			t.Parallel()

			// Arrange store with owned extension and MCP removal; DecodeSettings must NOT be called.
			ctrl := gomock.NewController(t)
			store := NewMockStore(ctrl)
			svc := New(store)

			store.EXPECT().ResolveConfigDir(configDir).Return(configDir, nil)
			store.EXPECT().InspectFile(extPath).Return(FileState{
				Exists:  true,
				Regular: true,
				Content: ownedExt,
			}, nil)
			store.EXPECT().PlanMCPUninstall(mcpPath, subfleetServerKey).Return(
				PlannedWrite{
					Action:  setupuc.ActionUpdate,
					Content: updatedMCP,
				},
				nil,
			)
			store.EXPECT().WriteFile(mcpPath, updatedMCP).Return(nil)
			store.EXPECT().RemoveFile(extPath).Return(nil)

			// Act: run uninstall with invalid agent_name and malformed client settings.
			actions, err := svc.Setup(t.Context(), setupuc.Options{
				Daemon:     setupuc.Daemon{},
				BinaryPath: "",
				ConfigDir:  configDir,
				DryRun:     false,
				Uninstall:  true,
				OrchestratorAgent: mo.Some(setupuc.OrchestratorAgent{
					Name:            "--invalid flag!",
					HasInstructions: false,
					Body:            "",
					ClientSettings:  mo.Some([]byte(`{invalid-json`)),
				}),
			})

			// Assert mcp.json updated and extension removed.
			require.NoError(t, err)
			require.Equal(t, []setupuc.Action{
				{Kind: setupuc.ActionUpdate, Path: mcpPath},
				{Kind: setupuc.ActionRemove, Path: extPath},
			}, actions)
		},
	)

	t.Run("no-mutation uninstall cases (absent and dry-run)", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			name      string
			dryRun    bool
			extState  FileState
			mcpPlan   PlannedWrite
			wantKinds []setupuc.ActionKind
		}{
			{
				name:   "absent extension and unchanged mcp.json report unchanged",
				dryRun: false,
				extState: FileState{
					Exists:  false,
					Regular: false,
					Content: nil,
				},
				mcpPlan: PlannedWrite{
					Action:  setupuc.ActionUnchanged,
					Content: nil,
				},
				wantKinds: []setupuc.ActionKind{setupuc.ActionUnchanged, setupuc.ActionUnchanged},
			},
			{
				name:   "dry-run uninstall reports actions without writing or removing files",
				dryRun: true,
				extState: FileState{
					Exists:  true,
					Regular: true,
					Content: ownedExt,
				},
				mcpPlan: PlannedWrite{
					Action:  setupuc.ActionUpdate,
					Content: updatedMCP,
				},
				wantKinds: []setupuc.ActionKind{setupuc.ActionUpdate, setupuc.ActionRemove},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				// Arrange store expecting no WriteFile or RemoveFile calls.
				ctrl := gomock.NewController(t)
				store := NewMockStore(ctrl)
				svc := New(store)

				store.EXPECT().ResolveConfigDir("").Return(configDir, nil)
				store.EXPECT().InspectFile(extPath).Return(tc.extState, nil)
				store.EXPECT().PlanMCPUninstall(mcpPath, subfleetServerKey).Return(tc.mcpPlan, nil)

				// Act: run uninstall.
				actions, err := svc.Setup(t.Context(), setupuc.Options{
					Daemon:            setupuc.Daemon{},
					BinaryPath:        "",
					ConfigDir:         "",
					DryRun:            tc.dryRun,
					Uninstall:         true,
					OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
				})

				// Assert expected actions without disk mutation.
				require.NoError(t, err)
				require.Equal(t, []setupuc.Action{
					{Kind: tc.wantKinds[0], Path: mcpPath},
					{Kind: tc.wantKinds[1], Path: extPath},
				}, actions)
			})
		}
	})

	t.Run("foreign extension file fails pre-flight without planning or modifying mcp.json", func(t *testing.T) {
		t.Parallel()

		// Arrange store returning a user-authored extension file.
		ctrl := gomock.NewController(t)
		store := NewMockStore(ctrl)
		svc := New(store)

		store.EXPECT().ResolveConfigDir("").Return(configDir, nil)
		store.EXPECT().InspectFile(extPath).Return(FileState{
			Exists:  true,
			Regular: true,
			Content: []byte("export default function() {}\n"),
		}, nil)

		// Act: run uninstall.
		_, err := svc.Setup(t.Context(), setupuc.Options{
			Daemon:            setupuc.Daemon{},
			BinaryPath:        "",
			ConfigDir:         "",
			DryRun:            false,
			Uninstall:         true,
			OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
		})

		// Assert pre-flight refusal.
		require.ErrorContains(t, err, "not managed by Subfleet")
	})

	t.Run("non-regular extension file fails pre-flight on uninstall", func(t *testing.T) {
		t.Parallel()

		// Arrange store returning a non-regular file (symlink).
		ctrl := gomock.NewController(t)
		store := NewMockStore(ctrl)
		svc := New(store)

		store.EXPECT().ResolveConfigDir("").Return(configDir, nil)
		store.EXPECT().InspectFile(extPath).Return(FileState{
			Exists:  true,
			Regular: false,
			Content: nil,
		}, nil)

		// Act: run uninstall.
		_, err := svc.Setup(t.Context(), setupuc.Options{
			Daemon:            setupuc.Daemon{},
			BinaryPath:        "",
			ConfigDir:         "",
			DryRun:            false,
			Uninstall:         true,
			OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
		})

		// Assert pre-flight refusal.
		require.ErrorContains(t, err, "not a regular file")
	})
}
