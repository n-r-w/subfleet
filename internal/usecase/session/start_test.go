//go:build !integration

package session

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/mcp"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// TestLaunchRejectionKeepsCatalogCause checks that translating a launch rejection preserves the whole catalog error.
func TestLaunchRejectionKeepsCatalogCause(t *testing.T) {
	t.Parallel()
	// Arrange a catalog rejection with an original nested cause.
	cause := errors.New("original policy failure")
	diagnostic := fmt.Errorf("select launch: %w", cause)
	launch := LaunchRoleUnavailable.WithCause(diagnostic)

	// Act by translating the rejection for the delegation consumer.
	err := classifyLaunchRejection(launch)

	// Assert the launch and original cause both remain available with the unchanged diagnostic.
	require.Equal(t, mcp.UnavailableRole.WithCause(launch), err)
	require.EqualError(t, err, diagnostic.Error())
	require.ErrorIs(t, err, launch)
	require.ErrorIs(t, err, cause)
}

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
			service := New(repo, dirs, catalog, nil, map[driver.Kind]Driver{driver.PiRPC: adapter})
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
				Credentials: testCredentials("owner-token"),
				Agent:       "worker",

				CWD:         "/project",
				Description: "work",
				Prompt:      "hello",
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			repo.EXPECT().
				OrchestratorID(gomock.Any(), tokenVerifier(req.Credentials.Token), mo.None[string]()).
				Return("orch-1", nil)
			catalog.EXPECT().SelectLaunch(testActor(), req.Agent).Return(settings, mo.None[workflow.Definition](), nil)
			dirs.EXPECT().ResolveWorkingDirectory(req.CWD).Return("/physical/project", nil)
			adapter.EXPECT().PrepareLaunch(gomock.Any(), settings, "/physical/project").Return(prepared, nil)
			dirs.EXPECT().ResolveGitCommonDir(gomock.Any(), "/physical/project").DoAndReturn(
				func(_ context.Context, _ string) (mo.Option[string], error) {
					// Assert s.selection is not held while ResolveGitCommonDir runs.
					require.Empty(t, service.selection)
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
				})).Return(state.View{}, createErr)
			}

			// Act by starting the session.
			_, err := service.Start(ctx, req)

			// Assert cancellation releases in-flight state without CreateSession, and non-canceled starts pass wantGit.
			if tc.cancelCtx {
				require.ErrorIs(t, err, context.Canceled)
			} else {
				require.ErrorIs(t, err, createErr)
			}
			service.mu.Lock()
			inFlightCount := len(service.inFlight)
			service.mu.Unlock()
			require.Zero(t, inFlightCount)
		})
	}
}
