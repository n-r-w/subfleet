//go:build !integration

package setup

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// TestServiceRun verifies CLI validation, usecase delegation, action formatting, and dry-run output.
func TestServiceRun(t *testing.T) {
	t.Parallel()

	t.Run("formats actions for live and dry-run runs and tolerates nil writer", func(t *testing.T) {
		t.Parallel()

		// Arrange a mock usecase returning all four action kinds.
		ctrl := gomock.NewController(t)
		uc := NewMockUsecase(ctrl)
		uc.EXPECT().Names().Return([]string{"antigravity", "codex"})

		liveReq := Request{
			Client:            "antigravity",
			BinaryPath:        "/usr/local/bin/subfleet",
			ConfigDir:         "/tmp/cfg",
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[OrchestratorAgent](),
		}
		actions := []Action{
			{Kind: ActionCreate, Path: "/tmp/cfg/a"},
			{Kind: ActionUpdate, Path: "/tmp/cfg/b"},
			{Kind: ActionRemove, Path: "/tmp/cfg/c"},
			{Kind: ActionUnchanged, Path: "/tmp/cfg/d"},
		}
		uc.EXPECT().Setup(gomock.Any(), liveReq).Return(actions, nil)

		dryReq := liveReq
		dryReq.DryRun = true
		uc.EXPECT().Setup(gomock.Any(), dryReq).Return(actions[:2], nil)
		uc.EXPECT().Setup(gomock.Any(), liveReq).Return(actions[:1], nil)

		svc := New(uc)
		require.Equal(t, []string{"antigravity", "codex"}, svc.Names())

		// Act & Assert live run formats each action without a dry-run suffix.
		var out bytes.Buffer
		require.NoError(t, svc.Run(t.Context(), liveReq, &out))
		require.Equal(
			t,
			"create: /tmp/cfg/a\nupdate: /tmp/cfg/b\nremove: /tmp/cfg/c\nunchanged: /tmp/cfg/d\n",
			out.String(),
		)

		// Act & Assert dry-run appends " (dry-run)" to every reported line.
		out.Reset()
		require.NoError(t, svc.Run(t.Context(), dryReq, &out))
		require.Equal(t, "create: /tmp/cfg/a (dry-run)\nupdate: /tmp/cfg/b (dry-run)\n", out.String())

		// Act & Assert nil output writer succeeds without panicking.
		require.NoError(t, svc.Run(t.Context(), liveReq, nil))
	})

	t.Run("rejects blank client, canceled context, and propagates usecase errors", func(t *testing.T) {
		t.Parallel()

		// Arrange a mock usecase for blank client listing and error propagation.
		ctrl := gomock.NewController(t)
		uc := NewMockUsecase(ctrl)
		uc.EXPECT().Names().Return([]string{"antigravity", "codex"})
		uc.EXPECT().Setup(gomock.Any(), gomock.Any()).Return(nil, errors.New("boom"))

		svc := New(uc)

		// Act & Assert blank client fails before calling Setup.
		var out bytes.Buffer
		err := svc.Run(t.Context(), Request{
			Client:            "   ",
			BinaryPath:        "/bin/subfleet",
			ConfigDir:         "",
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[OrchestratorAgent](),
		}, &out)
		require.ErrorContains(t, err, "antigravity, codex")
		require.Empty(t, out.String())

		// Act & Assert canceled context fails immediately.
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		err = svc.Run(ctx, Request{
			Client:            "antigravity",
			BinaryPath:        "/bin/subfleet",
			ConfigDir:         "",
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[OrchestratorAgent](),
		}, &out)
		require.ErrorIs(t, err, context.Canceled)

		// Act & Assert usecase error propagates unchanged without writing actions.
		err = svc.Run(t.Context(), Request{
			Client:            "antigravity",
			BinaryPath:        "/bin/subfleet",
			ConfigDir:         "",
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[OrchestratorAgent](),
		}, &out)
		require.ErrorContains(t, err, "boom")
		require.Empty(t, out.String())
	})
}

// TestServiceRunCommand verifies orchestrator config resolution, client-settings lookup, and uninstall skipping body.
func TestServiceRunCommand(t *testing.T) {
	t.Parallel()

	t.Run("resolves instruction body and client settings on install", func(t *testing.T) {
		t.Parallel()

		// Arrange a mock usecase expecting resolved body and normalized client settings.
		ctrl := gomock.NewController(t)
		uc := NewMockUsecase(ctrl)
		uc.EXPECT().Setup(gomock.Any(), Request{
			Client:     "  Antigravity ",
			BinaryPath: "",
			ConfigDir:  "/tmp/ag",
			DryRun:     true,
			Uninstall:  false,
			OrchestratorAgent: mo.Some(OrchestratorAgent{
				Name:            "orch",
				HasInstructions: true,
				Body:            "Lead carefully.",
				ClientSettings:  mo.Some([]byte(`{"description":"desc"}`)),
			}),
		}).Return([]Action{{Kind: ActionCreate, Path: "/tmp/ag/mcp_config.json"}}, nil)

		svc := New(uc)
		var out bytes.Buffer

		// Act by running setup command with orchestrator config.
		err := svc.RunCommand(t.Context(), Command{
			Client:    "  Antigravity ",
			ConfigDir: "/tmp/ag",
			DryRun:    true,
			Uninstall: false,
			Orchestrator: mo.Some(OrchestratorConfig{
				Name:            "orch",
				HasInstructions: true,
				ResolveBody:     func() (string, error) { return "Lead carefully.", nil },
				Clients:         map[string][]byte{"antigravity": []byte(`{"description":"desc"}`)},
			}),
		}, &out)

		// Assert formatted dry-run output is written.
		require.NoError(t, err)
		require.Equal(t, "create: /tmp/ag/mcp_config.json (dry-run)\n", out.String())
	})

	t.Run("skips instruction body resolution on uninstall and propagates body errors on install", func(t *testing.T) {
		t.Parallel()

		// Arrange a mock usecase expecting empty body on uninstall even if ResolveBody would fail.
		ctrl := gomock.NewController(t)
		uc := NewMockUsecase(ctrl)
		uc.EXPECT().Setup(gomock.Any(), Request{
			Client:     "codex",
			BinaryPath: "",
			ConfigDir:  "",
			DryRun:     false,
			Uninstall:  true,
			OrchestratorAgent: mo.Some(OrchestratorAgent{
				Name:            "orch",
				HasInstructions: true,
				Body:            "",
				ClientSettings:  mo.None[[]byte](),
			}),
		}).Return(nil, nil)

		svc := New(uc)
		bodyErrCfg := mo.Some(OrchestratorConfig{
			Name:            "orch",
			HasInstructions: true,
			ResolveBody:     func() (string, error) { return "", errors.New("missing file") },
			Clients:         map[string][]byte{"antigravity": []byte(`{}`)},
		})

		// Act uninstall does not invoke ResolveBody.
		require.NoError(t, svc.RunCommand(t.Context(), Command{
			Client:       "codex",
			ConfigDir:    "",
			DryRun:       false,
			Uninstall:    true,
			Orchestrator: bodyErrCfg,
		}, nil))

		// Act install propagates the wrapped instruction resolution error before calling usecase.
		err := svc.RunCommand(t.Context(), Command{
			Client:       "codex",
			ConfigDir:    "",
			DryRun:       false,
			Uninstall:    false,
			Orchestrator: bodyErrCfg,
		}, nil)
		require.ErrorContains(t, err, "resolve orchestrator instructions")
		require.ErrorContains(t, err, "missing file")
	})
}
