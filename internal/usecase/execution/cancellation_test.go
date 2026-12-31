//go:build !integration

package execution

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
)

// TestShutdownDuringPreparation checks that Close cancels and joins even an unreserved Start.
func TestShutdownDuringPreparation(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a probe that returns late after observing cancellation.
		ctrl := gomock.NewController(t)
		catalog, dirs := NewMockCatalogPolicy(ctrl), NewMockProjectDirResolver(ctrl)
		repo, adapter := NewMockSessionRepository(ctrl), NewMockDriver(ctrl)
		s := New(repo, nil, dirs, catalog, nil, newPublisher(t), map[driver.Kind]Driver{driver.PiRPC: adapter})
		req := mcp.StartRequest{
			Agent:       "worker",
			CWD:         "/project",
			Description: "work",
			Prompt:      "start",
		}
		settings := testLaunchSettings()
		catalog.EXPECT().SelectLaunch(testActor(), req.Agent).Return(settings, mo.None[workflow.Definition](), nil)
		dirs.EXPECT().ResolveWorkingDirectory(req.CWD).Return(req.CWD, nil)
		entered, unblock := make(chan context.Context, 1), make(chan struct{})
		defer close(unblock)
		adapter.EXPECT().PrepareLaunch(gomock.Any(), settings, req.CWD).DoAndReturn(
			func(ctx context.Context, _ LaunchSettings, _ string) (PreparedLaunch, error) {
				entered <- ctx
				<-unblock
				return PreparedLaunch{}, ctx.Err()
			})
		repo.EXPECT().ReadRecovery(gomock.Any()).Return(nil, nil)
		started, closed := make(chan error, 1), make(chan error, 1)
		go func() {
			_, err := s.Start(t.Context(), mcp.SessionCall{
				Owner: "owner",
				ID:    mo.None[string](),
			}, testActor(), req)
			started <- err
		}()
		probe := <-entered

		// Act while the worker is still preparing the launch.
		go func() { closed <- s.Close(t.Context()) }()
		synctest.Wait()

		// Assert shutdown cancels the probe but does not close storage under it.
		require.ErrorIs(t, probe.Err(), context.Canceled)
		require.Empty(t, closed)
		unblock <- struct{}{}
		require.ErrorIs(t, <-started, context.Canceled)
		require.NoError(t, <-closed)
		_, err := s.Start(t.Context(), mcp.SessionCall{
			Owner: "owner",
			ID:    mo.None[string](),
		}, testActor(), req)
		require.ErrorIs(t, err, errClosing)
	})
}

// TestStopDuringPreparation joins a denied probe's pending reload or cancels an admitted probe by identity.
func TestStopDuringPreparation(t *testing.T) {
	t.Parallel()
	for _, denied := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			// Arrange a start that cannot complete eligibility until released.
			ctrl := gomock.NewController(t)
			catalog, dirs := NewMockCatalogPolicy(ctrl), NewMockProjectDirResolver(ctrl)
			repo, adapter := NewMockSessionRepository(ctrl), NewMockDriver(ctrl)
			stops := NewMockStopRepository(ctrl)
			s := New(repo, nil, dirs, catalog, nil, newPublisher(t), map[driver.Kind]Driver{driver.PiRPC: adapter})
			s.managed.services.Stops = stops
			req := mcp.StartRequest{
				Agent:       "worker",
				CWD:         "/project",
				Description: "work",
				Prompt:      "start",
			}
			settings := testLaunchSettings()
			catalog.EXPECT().SelectLaunch(testActor(), req.Agent).Return(settings, mo.None[workflow.Definition](), nil)
			entered := make(chan string, 1)
			release := make(chan struct{})
			dirs.EXPECT().ResolveWorkingDirectory(req.CWD).Return(req.CWD, nil)
			stops.EXPECT().ReserveLaunch(gomock.Any(), gomock.Any(), "owner", "work", req.CWD).DoAndReturn(
				func(_ context.Context, id, _, _, _ string) error {
					entered <- id
					<-release
					if denied {
						return branch.ErrFenced
					}
					return nil
				})
			started := make(chan error, 1)
			go func() {
				_, err := s.Start(t.Context(), mcp.SessionCall{
					Owner: "owner",
					ID:    mo.None[string](),
				}, testActor(), req)
				started <- err
			}()
			id := <-entered
			if denied {
				// Act while a reload has already captured this pending start.
				repo.EXPECT().ReadSavedAgentReferences(gomock.Any(), driver.PiRPC).Return(nil, nil)
				swept := make(chan error, 1)
				go func() {
					prune := func(context.Context, []driver.AgentReference) error { return nil }
					swept <- s.SweepManagedAgents(t.Context(), driver.PiRPC, prune)
				}()
				synctest.Wait()
				close(release)
				// Assert a rejected reservation does not strand a reload.
				require.ErrorIs(t, <-started, branch.ErrFenced)
				synctest.Wait()
				require.Len(t, swept, 1)
				require.NoError(t, <-swept)
				return
			}
			adapter.EXPECT().PrepareLaunch(gomock.Any(), settings, req.CWD).DoAndReturn(
				func(ctx context.Context, _ LaunchSettings, _ string) (PreparedLaunch, error) {
					<-ctx.Done()
					return PreparedLaunch{}, ctx.Err()
				})
			stops.EXPECT().ForgetLaunch(gomock.Any(), id)
			var n branch.Node
			n.ID = id
			n.Owner = "owner"
			n.Preparing = true
			complete := make(chan struct{}, 1)
			stops.EXPECT().FinishMember(gomock.Any(), n, gomock.Cond(func(r branch.Result) bool {
				return r.StoppedBy.OrEmpty() == branch.User && r.Disposition == branch.Stopped
			})).Do(func(context.Context, branch.Node, branch.Result) { complete <- struct{}{} })
			// Act after admission but before the version probe completes.
			close(release)
			synctest.Wait()
			s.InterruptMember(t.Context(), n)
			synctest.Wait()
			// Assert there is neither launch nor session allocation.
			require.ErrorIs(t, <-started, context.Canceled)
			require.Len(t, complete, 1)
		})
	}
}

// TestStartCancellationAfterReservation distinguishes a disconnected caller from explicit cancellation.
func TestStartCancellationAfterReservation(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"Stop", "shutdown", "fenced"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) { checkLateStart(t, name) })
		})
	}
}

// checkLateStart exercises cancellation both before and after the launch worker returns.
func checkLateStart(t *testing.T, name string) {
	t.Helper()
	shutdown := name == "shutdown"
	// Arrange an initial launch that overlaps cancellation.
	ctrl := gomock.NewController(t)
	catalog, dirs := NewMockCatalogPolicy(ctrl), NewMockProjectDirResolver(ctrl)
	repo, queries := NewMockSessionRepository(ctrl), NewMockViewReader(ctrl)
	adapter, handle := NewMockDriver(ctrl), NewMockAgentHandle(ctrl)
	s := New(repo, queries, dirs, catalog, nil, newPublisher(t), map[driver.Kind]Driver{driver.PiRPC: adapter})
	req := mcp.StartRequest{
		Agent:       "worker",
		CWD:         "/project",
		Description: "work",
		Prompt:      "start",
	}
	view := delegation.View{
		Delivered:          false,
		CandidateDelivered: false,
		ResultAttempt:      mo.None[int64](),

		State:       execution.Reserve("global"),
		LocalID:     "local",
		Agent:       req.Agent,
		Description: req.Description,
	}
	settings, prepared := testLaunchSettings(), testPreparedLaunch()
	catalog.EXPECT().SelectLaunch(testActor(), req.Agent).Return(settings, mo.None[workflow.Definition](), nil)
	dirs.EXPECT().ResolveWorkingDirectory(req.CWD).Return(req.CWD, nil)
	adapter.EXPECT().PrepareLaunch(gomock.Any(), settings, req.CWD).Return(prepared, nil)
	dirs.EXPECT().ResolveGitCommonDir(gomock.Any(), req.CWD).Return(mo.None[string](), nil)
	repo.EXPECT().CreateSession(gomock.Any(), gomock.Any()).Return(view, nil)
	entered, unblock := make(chan context.Context, 1), make(chan struct{})
	defer close(unblock)
	adapter.EXPECT().Launch(gomock.Any(), prepared, gomock.Cond(func(req LaunchRequest) bool {
		return req.AttemptID == 1 && req.Epoch != 0
	}), gomock.Any()).DoAndReturn(
		func(ctx context.Context, _ PreparedLaunch, _ LaunchRequest, _ chan<- DriverEvent) (AgentHandle, error) {
			entered <- ctx
			<-unblock
			if name == "fenced" {
				return nil, branch.ErrFenced
			}
			return handle, nil
		})
	outcome := execution.Stopped
	if shutdown {
		outcome = execution.Failed
		repo.EXPECT().ReadRecovery(gomock.Any()).Return(nil, nil)
	} else {
		queries.EXPECT().ReadSessions(gomock.Any(), "owner", view.LocalID).Return([]delegation.View{view}, nil)
	}
	if name != "fenced" {
		handle.EXPECT().Close()
	}
	repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
		return u.Event == execution.TurnFinished && u.View.Version.AttemptID == 1 &&
			u.View.Attempt == execution.Canceled && u.View.Outcome.OrEmpty() == outcome
	}))

	// Act by disconnecting just the Start caller after reservation.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan error, 1)
	go func() {
		_, err := s.Start(ctx, mcp.SessionCall{
			Owner: "owner",
			ID:    mo.None[string](),
		}, testActor(), req)
		started <- err
	}()
	lifetime := <-entered
	if name == "fenced" {
		// Act after the worker observed the exclusion but before any handle existed.
		unblock <- struct{}{}
		synctest.Wait()
		result, err := s.Stop(t.Context(), "owner", view.LocalID)
		synctest.Wait()
		// Assert the reservation was neither evicted nor left without a reply.
		require.NoError(t, err)
		require.Equal(t, execution.Stopped, result)
		require.Len(t, started, 1)
		require.Error(t, <-started)
		return
	}
	cancel()

	// Assert the caller has an unknown outcome and the launch is still active.
	require.Equal(t, delegation.StartOutcomeUnknown.WithCause(context.Canceled), <-started)
	require.NoError(t, lifetime.Err())

	// Act by stopping the conversation or draining the daemon.
	done := make(chan error, 1)
	go func() {
		if shutdown {
			done <- s.Close(t.Context())
		} else {
			_, err := s.Stop(t.Context(), "owner", view.LocalID)
			done <- err
		}
	}()
	synctest.Wait()

	// Assert the late handle is closed exactly once, with no attempt to submit or interrupt.
	require.ErrorIs(t, lifetime.Err(), context.Canceled)
	require.Empty(t, done)
	unblock <- struct{}{}
	require.NoError(t, <-done)
}

// testLaunchSettings supplies an authorized selection before the driver probe.
func testLaunchSettings() LaunchSettings {
	return LaunchSettings{
		Initiator:      "owner",
		Agent:          "worker",
		Depth:          1,
		IdleTTLSeconds: 0,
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
}

// testPreparedLaunch supplies a fully resolved selection.
func testPreparedLaunch() PreparedLaunch {
	return PreparedLaunch{
		Driver:           driver.PiRPC,
		HandlerID:        "handler",
		InstalledVersion: "1",
		Snapshot:         []byte("launch"),
		ManagedAgent:     "",
	}
}

// coldView represents a completed conversation without a resident handle.
func coldView() delegation.View {
	state := execution.Reserve("global").BeginTurn().Settle(execution.Settlement{})
	state.Status = execution.Suspended
	return delegation.View{
		Delivered:          false,
		CandidateDelivered: false,
		ResultAttempt:      mo.None[int64](),

		State:       state,
		LocalID:     "local",
		Agent:       "worker",
		Description: "task",
	}
}

// TestStopDuringColdRead cancels eligibility work before an unadmitted command can start a worker.
func TestStopDuringColdRead(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a cold conversation whose saved launch has not been loaded yet.
		ctrl := gomock.NewController(t)
		repo, queries := NewMockSessionRepository(ctrl), NewMockViewReader(ctrl)
		s := New(repo, queries, nil, nil, nil, newPublisher(t), nil)
		view := coldView()
		view.Outcome = mo.Some(execution.Failed)
		view.Response = mo.None[string]()
		view.ResultAttempt = mo.Some[int64](1)
		queries.EXPECT().ReadSessions(gomock.Any(), "owner", view.LocalID).Return([]delegation.View{view}, nil).Times(2)
		repo.EXPECT().ConsumeDelivery(gomock.Any(), view.ID, int64(1), gomock.Any()).DoAndReturn(
			func(context.Context, string, int64, time.Time) error {
				// The write must not hold the actor registry lock.
				s.registrySnapshot()
				return nil
			},
		)
		read, unblock := make(chan context.Context, 1), make(chan struct{})
		defer close(unblock)
		repo.EXPECT().ReadLaunch(gomock.Any(), view.ID).DoAndReturn(
			func(ctx context.Context, _ string) (SavedLaunch, string, error) {
				read <- ctx
				<-unblock
				// Return success late to prove the actor also checks its load lifetime.
				return SavedLaunch{}, "", nil
			})
		sent := make(chan error, 1)
		go func() {
			sent <- s.Send(t.Context(), mcp.SessionCall{
				Owner: "owner",
				ID:    mo.None[string](),
			}, view.LocalID, "follow-up")
		}()
		load := <-read

		// Act before the actor has enough information to admit the candidate.
		stopped := make(chan commandResult, 1)
		go func() {
			outcome, err := s.Stop(t.Context(), "owner", view.LocalID)
			stopped <- commandResult{
				outcome: outcome,
				err:     err,
			}
		}()
		synctest.Wait()

		// Assert Stop only needs the prior result and the canceled read cannot dispatch.
		require.ErrorIs(t, load.Err(), context.Canceled)
		require.Len(t, stopped, 1)
		result := <-stopped
		require.NoError(t, result.err)
		require.Equal(t, execution.Failed, result.outcome)
		unblock <- struct{}{}
		require.ErrorIs(t, <-sent, context.Canceled)
	})
}

// TestStopDuringColdLaunch fences a late handle and overtakes waiting, unadmitted sends.
func TestStopDuringColdLaunch(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a suspended conversation and a launch that ignores cancellation until released.
		ctrl := gomock.NewController(t)
		repo, queries := NewMockSessionRepository(ctrl), NewMockViewReader(ctrl)
		adapter, handle := NewMockDriver(ctrl), NewMockAgentHandle(ctrl)
		flows := NewMockWorkflowSupport(ctrl)
		s := New(repo, queries, nil, nil, flows, newPublisher(t), map[driver.Kind]Driver{driver.PiRPC: adapter})
		view := coldView()
		saved := SavedLaunch{
			Accepted:       true,
			PromptNumber:   1,
			GitCommonDir:   mo.None[string](),
			CleanupBlocked: false,
			Backend:        "",
			Initiator:      "",
			Model:          "",
			Thinking:       "",
			IdleTTLSeconds: 0,
			Request: LaunchRequest{
				ID:           view.ID,
				BackendID:    "native",
				PhysicalCWD:  "",
				Agent:        view.Agent,
				Depth:        1,
				Epoch:        0,
				AttemptID:    0,
				Observation:  "",
				SessionUsage: mo.None[execution.SessionUsage](),
			},
			Prepared: testPreparedLaunch(),
		}
		queries.EXPECT().ReadSessions(gomock.Any(), "owner", view.LocalID).Return([]delegation.View{view}, nil).Times(3)
		repo.EXPECT().ReadLaunch(gomock.Any(), view.ID).Return(saved, "", nil)
		launch, unblock := make(chan context.Context, 1), make(chan struct{})
		grants := make(chan error, 2)
		defer close(unblock)
		gomock.InOrder(
			repo.EXPECT().AdmitAttempt(gomock.Any(), view.Admit(), int64(2), mo.None[string]()),
			flows.EXPECT().Guidance(gomock.Any(), view.ID, saved.origin(), mo.None[workflow.Run]()),
			adapter.EXPECT().PrepareResume(gomock.Any(), saved.Prepared, "").Return(saved.Prepared, nil),
			repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
				return u.Event == execution.LaunchBound && u.View.Version.AttemptID == 2
			})),
			adapter.EXPECT().Launch(gomock.Any(), saved.Prepared, gomock.Cond(func(req LaunchRequest) bool {
				return req.AttemptID == 2 && req.Epoch != 0
			}), gomock.Any()).DoAndReturn(
				func(ctx context.Context, _ PreparedLaunch, req LaunchRequest, events chan<- DriverEvent) (AgentHandle, error) {
					setup := NewBarrierEvent(PrepareEffect, req.Epoch).ForAttempt(req.AttemptID)
					grants <- setup.Publish(ctx, events)
					launch <- ctx
					<-unblock
					late := NewBarrierEvent(RuntimeBound, req.Epoch).ForAttempt(req.AttemptID)
					grants <- late.Publish(context.WithoutCancel(ctx), events)
					return handle, nil
				}),
		)
		repo.EXPECT().CommitTurn(gomock.Any(), gomock.Cond(func(u TurnUpdate) bool {
			return u.Event == execution.SubmissionFailed && u.View.Version.AttemptID == 2 &&
				u.View.Attempt == execution.Canceled && !u.SubmissionFailure.OrEmpty().Uncertain &&
				u.ConsumeDelivery && u.View.Current().InactiveForWait()
		}))
		handle.EXPECT().Close()
		first, next := make(chan error, 1), make(chan error, 1)
		go func() {
			first <- s.Send(t.Context(), mcp.SessionCall{
				Owner: "owner",
				ID:    mo.None[string](),
			}, view.LocalID, "first")
		}()
		lifetime := <-launch
		require.NoError(t, <-grants)

		// Act by queueing another send, followed by an explicit Stop.
		go func() {
			next <- s.Send(t.Context(), mcp.SessionCall{
				Owner: "owner",
				ID:    mo.None[string](),
			}, view.LocalID, "second")
		}()
		synctest.Wait()
		stopped := make(chan commandResult, 1)
		go func() {
			outcome, err := s.Stop(t.Context(), "owner", view.LocalID)
			stopped <- commandResult{
				outcome: outcome,
				err:     err,
			}
		}()
		synctest.Wait()

		// Assert cancellation reaches Launch before it returns. No confirmation or submission follows.
		require.ErrorIs(t, lifetime.Err(), context.Canceled)
		unblock <- struct{}{}
		require.ErrorIs(t, <-grants, ErrStaleHandle)
		require.ErrorIs(t, <-first, context.Canceled)
		require.ErrorIs(t, <-next, context.Canceled)
		result := <-stopped
		require.NoError(t, result.err)
		require.Equal(t, execution.Stopped, result.outcome)
	})
}
