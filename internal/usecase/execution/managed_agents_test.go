//go:build !integration

package execution

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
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
		service := New(
			repo,
			nil,
			dirs,
			catalog,
			nil,
			newPublisher(t),
			map[driver.Kind]Driver{driver.ACP: adapter},
		)
		settings := LaunchSettings{
			Initiator:      "reader",
			Agent:          "worker",
			Depth:          1,
			IdleTTLSeconds: 10,
			Role:           config.Agent{},
			Backend: config.Backend{
				Driver:    driver.ACP,
				Profile:   "",
				Bin:       "",
				ExtraArgs: nil,
				Env:       nil,
				Settings:  nil,
			},
			ManagedAgent: "",
		}
		prepared := PreparedLaunch{
			Driver:           driver.ACP,
			Snapshot:         []byte("native selection"),
			HandlerID:        "",
			InstalledVersion: "",
			ManagedAgent:     "",
		}
		selected := driver.AgentReference{
			Driver:     driver.ACP,
			Definition: "",
			Launch:     string(prepared.Snapshot),
		}
		if generated {
			prepared.ManagedAgent = "selected definition"
			selected.Definition = prepared.ManagedAgent
		}
		req := mcp.StartRequest{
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
				func(context.Context, NewSession) (delegation.View, error) {
					writeEntered <- struct{}{}
					<-finishWrite
					return delegation.View{}, writeErr
				},
			),
		)
		durable := driver.AgentReference{
			Driver:     driver.ACP,
			Definition: "durable definition",
			Launch:     "durable launch",
		}
		repo.EXPECT().ReadSavedAgentReferences(gomock.Any(), driver.ACP).
			Return([]driver.AgentReference{durable}, nil).Times(2)
		repo.EXPECT().ReadSavedAgentReferences(gomock.Any(), driver.PiRPC).Return(nil, nil)
		pruned := make(chan []driver.AgentReference, 1)
		swept, started := make(chan error, 1), make(chan error, 1)

		// Act by sweeping while preparation is pending, then let preparation reach the blocked reservation.
		go func() {
			_, err := service.Start(t.Context(), mcp.SessionCall{
				Owner: "owner",
				ID:    mo.None[string](),
			}, testActor(), req)
			started <- err
		}()
		<-prepareEntered
		go func() {
			collect := func(_ context.Context, retained []driver.AgentReference) error {
				pruned <- retained
				return nil
			}
			swept <- service.SweepManagedAgents(t.Context(), driver.ACP, collect)
		}()
		synctest.Wait()

		// Act while the original probe and its sweep are still waiting: a second start
		// must be able to select and probe the same role independently.
		otherErr := errors.New("independent probe")
		catalog.EXPECT().SelectLaunch(testActor(), req.Agent).Return(settings, mo.None[workflow.Definition](), nil)
		dirs.EXPECT().ResolveWorkingDirectory(req.CWD).Return(req.CWD, nil)
		adapter.EXPECT().PrepareLaunch(gomock.Any(), settings, req.CWD).Return(PreparedLaunch{}, otherErr)
		other := make(chan error, 1)
		go func() {
			_, err := service.Start(t.Context(), mcp.SessionCall{
				Owner: "other",
				ID:    mo.None[string](),
			}, testActor(), req)
			other <- err
		}()
		synctest.Wait()

		// Assert the second start finished independently and the sweep cannot run early.
		require.Len(t, other, 1)
		require.ErrorIs(t, <-other, otherErr)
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
				driver.ACP,
				func(_ context.Context, retained []driver.AgentReference) error {
					require.Equal(t, []driver.AgentReference{durable}, retained)
					return nil
				},
			),
		)
	})
}

// TestSweepWaitsForInFlightCreateChat checks that SweepManagedAgents does not read durable references
// before a concurrent CreateChat finishes committing its reserved managed chat.
func TestSweepWaitsForInFlightCreateChat(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a CreateChat blocked inside ReserveChat after selecting a managed orchestrator definition.
		ctrl := gomock.NewController(t)
		repo := NewMockSessionRepository(ctrl)
		store := NewMockManagedRepository(ctrl)
		mcat := NewMockManagedCatalog(ctrl)
		bindings := NewMockBindingIssuer(ctrl)
		service := New(repo, nil, nil, nil, nil, newPublisher(t), nil)
		service.ConfigureManaged(ManagedServices{
			Stops:     nil,
			DaemonURL: "http://127.0.0.1:1",
			Signals:   nil,
			Bindings:  bindings,
			Store:     store,
			Catalog:   mcat,
			Workflows: nil,
		})

		selectedDef := `{"name":"subfleet-acp-orch-daily-12345678"}`
		settings := ManagedSettings{
			Choice: config.ManagedOrchestrator{},
			Backend: config.Backend{
				Driver:    driver.ACP,
				Profile:   driver.Antigravity,
				Bin:       "/bin/agy",
				ExtraArgs: nil,
				Env:       nil,
				Settings:  nil,
			},
			IdleTTLSeconds: 0,
			ManagedAgent:   selectedDef,
			LaunchOverride: mo.None[chat.Selection](),
		}
		var original, got chat.Receipt
		original.OperationID, original.TaskID, original.Epoch = "op-1", "chat-1", 2
		retired := false
		reserveEntered, finishReserve := make(chan struct{}), make(chan struct{})
		releaseReserve := sync.OnceFunc(func() { close(finishReserve) })
		defer releaseReserve()

		mcat.EXPECT().ManagedLaunch("daily", "rev-1", "").Return(settings, mo.None[workflow.Definition](), nil)
		bindings.EXPECT().IssueBinding().Return(ManagedProof{
			Proof:                "p",
			Verifier:             "v",
			Retire:               func() { retired = true },
			RetryProof:           nil,
			Ready:                nil,
			ListedTools:          nil,
			SetWaitLimit:         nil,
			SetAutomaticDelivery: nil,
		})
		store.EXPECT().ReserveChat(gomock.Any(), gomock.Any(), gomock.Any(), "v").DoAndReturn(
			func(context.Context, chat.Intent, Reservation, string) (ReserveResult, error) {
				close(reserveEntered)
				<-finishReserve
				return ReserveResult{
					Receipt:    original,
					State:      chat.State{},
					Replayed:   true,
					Registered: false,
				}, nil
			},
		)

		durableRef := driver.AgentReference{
			Driver:     driver.ACP,
			Definition: selectedDef,
			Launch:     "",
		}
		readCalled := make(chan struct{}, 1)
		repo.EXPECT().ReadSavedAgentReferences(gomock.Any(), driver.ACP).DoAndReturn(
			func(context.Context, driver.Kind) ([]driver.AgentReference, error) {
				readCalled <- struct{}{}
				return []driver.AgentReference{durableRef}, nil
			},
		)

		// Act by starting CreateChat until it blocks inside ReserveChat, then invoking SweepManagedAgents.
		created := make(chan error, 1)
		go func() {
			var err error
			got, err = service.CreateChat(t.Context(), chat.Intent{
				ID:     "op-1",
				Kind:   chat.Create,
				Target: "",
				Digest: "d",
			}, workbench.Create{
				Configuration:  "daily",
				Revision:       "rev-1",
				Workflow:       "",
				Origin:         NewSession{}.Origin(),
				Project:        Reservation{}.Project,
				WorktreeID:     mo.None[string](),
				LaunchOverride: mo.None[chat.Selection](),
			})
			created <- err
		}()
		<-reserveEntered

		swept := make(chan []driver.AgentReference, 1)
		sweepErr := make(chan error, 1)
		go func() {
			collect := func(_ context.Context, refs []driver.AgentReference) error {
				swept <- refs
				return nil
			}
			sweepErr <- service.SweepManagedAgents(t.Context(), driver.ACP, collect)
		}()
		synctest.Wait()

		// Assert SweepManagedAgents waited for CreateChat before querying saved references.
		require.Empty(t, readCalled, "sweep queried durable references before in-flight CreateChat finished")

		// Act by releasing ReserveChat and letting both operations finish.
		releaseReserve()
		synctest.Wait()

		// Assert CreateChat finished and SweepManagedAgents queried durable references afterward.
		require.NoError(t, <-created)
		require.Equal(t, original, got)
		require.True(t, retired)
		require.Empty(t, service.managed.handles)
		require.NoError(t, <-sweepErr)
		require.Len(t, readCalled, 1)
		require.Equal(t, []driver.AgentReference{durableRef}, <-swept)
	})
}
