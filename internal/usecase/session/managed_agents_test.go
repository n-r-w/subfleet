//go:build !integration

package session

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/mcp"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// TestSweepRetainsSelectedAndDurableDefinitions checks the protected handoff to session persistence.
func TestSweepRetainsSelectedAndDurableDefinitions(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"generated", "native"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			checkSweepRetainsSelection(t, name == "generated")
		})
	}
}

// checkSweepRetainsSelection exercises identical handoff ordering for both kinds of references.
func checkSweepRetainsSelection(t *testing.T, generated bool) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a start that pauses in preparation and then pauses again before the database write resolves.
		ctrl := gomock.NewController(t)
		catalog, dirs := NewMockCatalogPolicy(ctrl), NewMockProjectDirResolver(ctrl)
		repo, adapter := NewMockSessionRepository(ctrl), NewMockDriver(ctrl)
		service := New(repo, dirs, catalog, nil, map[driver.Kind]Driver{driver.TmuxSession: adapter})
		settings := LaunchSettings{
			Initiator:      "reader",
			Agent:          "worker",
			Depth:          1,
			IdleTTLSeconds: 10,
			Role:           config.Agent{},
			Backend: config.Backend{
				Driver:    driver.TmuxSession,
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
			Driver:           driver.TmuxSession,
			Snapshot:         []byte("native selection"),
			HandlerID:        "",
			InstalledVersion: "",
			ManagedAgent:     "",
		}
		selected := driver.AgentReference{
			Driver:     driver.TmuxSession,
			Definition: "",
			Launch:     string(prepared.Snapshot),
		}
		if generated {
			prepared.ManagedAgent = "selected definition"
			selected.Definition = prepared.ManagedAgent
		}
		req := mcp.StartRequest{
			Credentials: testCredentials("owner-token"),
			Agent:       "worker",

			CWD:         "/project",
			Description: "select a managed role",
			Prompt:      "do the work",
		}
		prepareEntered, finishPrepare := make(chan struct{}), make(chan struct{})
		writeEntered, finishWrite := make(chan struct{}, 1), make(chan struct{})
		releasePrepare := sync.OnceFunc(func() { close(finishPrepare) })
		releaseWrite := sync.OnceFunc(func() { close(finishWrite) })
		defer releasePrepare()
		defer releaseWrite()
		writeErr := errors.New("original database failure")
		gomock.InOrder(
			repo.EXPECT().
				OrchestratorID(gomock.Any(), tokenVerifier(req.Credentials.Token), mo.None[string]()).
				Return("owner", nil),
			catalog.EXPECT().SelectLaunch(testActor(), req.Agent).Return(settings, mo.None[workflow.Definition](), nil),
			dirs.EXPECT().ResolveWorkingDirectory(req.CWD).Return(req.CWD, nil),
			adapter.EXPECT().PrepareLaunch(gomock.Any(), settings, req.CWD).DoAndReturn(
				func(context.Context, LaunchSettings, string) (PreparedLaunch, error) {
					close(prepareEntered)
					<-finishPrepare
					return prepared, nil
				},
			),
			dirs.EXPECT().ResolveGitCommonDir(gomock.Any(), req.CWD).Return(mo.None[string](), nil),
			repo.EXPECT().CreateSession(gomock.Any(), gomock.Cond(func(reservation NewSession) bool {
				return reservation.Prepared.Driver == selected.Driver &&
					reservation.Prepared.ManagedAgent == selected.Definition &&
					string(reservation.Prepared.Snapshot) == selected.Launch
			})).DoAndReturn(
				func(context.Context, NewSession) (state.View, error) {
					writeEntered <- struct{}{}
					<-finishWrite
					return state.View{}, writeErr
				},
			),
		)
		durable := driver.AgentReference{
			Driver:     driver.TmuxSession,
			Definition: "durable definition",
			Launch:     "durable launch",
		}
		repo.EXPECT().ReadSavedAgentReferences(gomock.Any(), driver.TmuxSession).
			Return([]driver.AgentReference{durable}, nil).Times(2)
		repo.EXPECT().ReadSavedAgentReferences(gomock.Any(), driver.PiRPC).Return(nil, nil)
		pruned := make(chan []driver.AgentReference, 1)
		swept, started := make(chan error, 1), make(chan error, 1)

		// Act by sweeping while preparation is pending, then let preparation reach the blocked reservation.
		go func() { _, err := service.Start(t.Context(), req); started <- err }()
		<-prepareEntered
		go func() {
			collect := func(_ context.Context, retained []driver.AgentReference) error {
				pruned <- retained
				return nil
			}
			swept <- service.SweepManagedAgents(t.Context(), driver.TmuxSession, collect)
		}()
		synctest.Wait()

		// Assert the sweep cannot run early and delivers only the selected driver's bindings.
		require.Empty(t, pruned)
		releasePrepare()
		synctest.Wait()
		require.Len(t, writeEntered, 1, "start did not reach the blocked reservation")
		require.Len(t, swept, 1, "sweep did not finish during the blocked reservation")
		require.NoError(t, <-swept)
		require.Len(t, pruned, 1)
		require.ElementsMatch(t, []driver.AgentReference{selected, durable}, <-pruned)
		require.NoError(t, service.SweepManagedAgents(t.Context(), driver.PiRPC,
			func(_ context.Context, retained []driver.AgentReference) error {
				require.Empty(t, retained)
				return nil
			},
		))

		// Assert a failed reservation releases the selected reference.
		releaseWrite()
		require.ErrorIs(t, <-started, writeErr)
		require.NoError(
			t,
			service.SweepManagedAgents(
				t.Context(),
				driver.TmuxSession,
				func(_ context.Context, retained []driver.AgentReference) error {
					require.Equal(t, []driver.AgentReference{durable}, retained)
					return nil
				},
			),
		)
	})
}
