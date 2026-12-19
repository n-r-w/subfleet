//go:build !integration

package execution

import (
	"context"
	"errors"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
)

// TestStartGitCommonDirHandling verifies recording, non-fatal Git errors, and cancellation outside the selection lock.
func TestStartGitCommonDirHandling(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		gitDir    mo.Option[string]
		gitErr    error
		cancelCtx bool
		wantGit   mo.Option[string]
	}{
		{
			name:      "records resolved Git common directory",
			gitDir:    mo.Some("/repo/.git"),
			gitErr:    nil,
			cancelCtx: false,
			wantGit:   mo.Some("/repo/.git"),
		},
		{
			name:      "proceeds with None on non-canceled Git error",
			gitDir:    mo.None[string](),
			gitErr:    errors.New("git unavailable"),
			cancelCtx: false,
			wantGit:   mo.None[string](),
		},
		{
			name:      "aborts and releases selection on context cancellation",
			gitDir:    mo.None[string](),
			gitErr:    context.Canceled,
			cancelCtx: true,
			wantGit:   mo.None[string](),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a session service with mocked dependencies and a valid launch request.
			ctrl := gomock.NewController(t)
			catalog, dirs := NewMockCatalogPolicy(ctrl), NewMockProjectDirResolver(ctrl)
			repo, adapter := NewMockSessionRepository(ctrl), NewMockDriver(ctrl)
			service := New(
				repo,
				nil,
				dirs,
				catalog,
				nil,
				newPublisher(t),
				map[driver.Kind]Driver{driver.PiRPC: adapter},
			)
			settings := LaunchSettings{
				Initiator:      "reader",
				Agent:          "worker",
				Depth:          1,
				IdleTTLSeconds: 10,
				Role:           config.Agent{},
				Backend: config.Backend{
					Driver:    driver.PiRPC,
					Profile:   "",
					Bin:       "",
					ExtraArgs: nil,
					Env:       nil,
					Settings:  nil,
				},
				ServerSettings: nil,
				ManagedAgent:   "",
			}
			prepared := PreparedLaunch{
				Driver:           driver.PiRPC,
				Snapshot:         []byte("launch"),
				HandlerID:        "",
				InstalledVersion: "",
				ManagedAgent:     "managed-def",
			}
			req := mcp.StartRequest{
				Agent:       "worker",
				CWD:         "/project",
				Description: "work",
				Prompt:      "hello",
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			catalog.EXPECT().SelectLaunch(testActor(), req.Agent).Return(settings, mo.None[workflow.Definition](), nil)
			dirs.EXPECT().ResolveWorkingDirectory(req.CWD).Return("/physical/project", nil)
			adapter.EXPECT().PrepareLaunch(gomock.Any(), settings, "/physical/project").Return(prepared, nil)
			repo.EXPECT().ReadSavedAgentReferences(gomock.Any(), driver.PiRPC).Return(nil, nil).Times(2)
			dirs.EXPECT().ResolveGitCommonDir(gomock.Any(), "/physical/project").DoAndReturn(
				func(_ context.Context, _ string) (mo.Option[string], error) {
					// Assert pruning can proceed during Git I/O but must retain the selected artifact.
					require.NoError(t, service.SweepManagedAgents(t.Context(), driver.PiRPC,
						func(_ context.Context, retained []driver.AgentReference) error {
							require.Equal(t, []driver.AgentReference{prepared.agentReference()}, retained)
							return nil
						},
					))
					if tc.cancelCtx {
						cancel()
					}
					return tc.gitDir, tc.gitErr
				},
			)
			createErr := errors.New("stop after create check")
			if !tc.cancelCtx {
				repo.EXPECT().CreateSession(gomock.Any(), gomock.Cond(func(ns NewSession) bool {
					return ns.PhysicalCWD == "/physical/project" && ns.GitCommonDir == tc.wantGit
				})).Return(delegation.View{}, createErr)
			}

			// Act by starting the session.
			_, err := service.Start(ctx, mcp.SessionCall{
				Owner: "orch-1",
				ID:    mo.None[string](),
			}, testActor(), req)

			// Assert cancellation releases in-flight state without CreateSession, and non-canceled starts pass wantGit.
			if tc.cancelCtx {
				require.ErrorIs(t, err, context.Canceled)
			} else {
				require.ErrorIs(t, err, createErr)
			}
			require.NoError(t, service.SweepManagedAgents(t.Context(), driver.PiRPC,
				func(_ context.Context, retained []driver.AgentReference) error {
					require.Empty(t, retained)
					return nil
				},
			))
		})
	}
}
