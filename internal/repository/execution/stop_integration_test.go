//go:build integration

package execution_test

import (
	"context"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/infra/projectdir"
	store "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	"github.com/n-r-w/subfleet/internal/usecase/catalog"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
	"github.com/n-r-w/subfleet/internal/usecase/fleet"
	"github.com/n-r-w/subfleet/internal/usecase/live"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
	"github.com/n-r-w/subfleet/internal/usecase/status"
	"github.com/n-r-w/subfleet/internal/usecase/workflow"
)

// TestRetainedStop separates failed progress from admission, explicit retry and startup cleanup.
func TestRetainedStop(t *testing.T) {
	t.Parallel()
	// Arrange a root stop covering a delegated attempt that fails to release its resource.
	ctx := t.Context()
	db, writer := openStores(t)
	repo, reads := store.New(db, nil), inspection.New(db.Reader)
	_, err := writer.ExecContext(
		ctx,
		`UPDATE orchestrators SET physical_cwd='/project',managed_epoch=1 WHERE id='orch-1';
 INSERT INTO managed_chats(orchestrator_id,configuration) VALUES('orch-1','Review');
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES('orch-1','{}',1,0,'released');`,
	)
	require.NoError(t, err)
	target := branch.Target{
		Task:    "orch-1",
		Session: "",
	}
	preview := func() branch.Scope {
		t.Helper()
		scope, e := repo.InspectBranch(ctx, target)
		require.NoError(t, e)
		return scope
	}
	var steeringRevision int64
	for _, mode := range []string{"retry", "unverified", "recovery"} {
		session := reserveSession(t, repo)
		intent := chat.Intent{
			ID:     mode,
			Kind:   branch.Stop,
			Target: target.Task,
			Digest: mode,
		}
		_, admitted, e := repo.Fence(ctx, intent, preview())
		require.NoError(t, e)
		require.Len(t, admitted.Members, 1)
		require.True(t, preview().Stopping)
		// The Stop fence advances Steering without changing empty Queue membership.
		var nextSteering, queueRevision int64
		const revisions = `SELECT json_extract(controls,'$.SteeringRevision'),json_extract(controls,'$.QueueRevision')
 FROM managed_chats WHERE orchestrator_id='orch-1'`
		require.NoError(t, db.Reader.QueryRowContext(ctx, revisions).Scan(&nextSteering, &queueRevision))
		require.Greater(t, nextSteering, steeringRevision)
		require.Zero(t, queueRevision)
		steeringRevision = nextSteering
		member := admitted.Members[0]
		stopped := inputUpdate(session)
		stopped.Event = execution.TurnFinished
		stopped.View = stopped.View.Stop(execution.Error)
		stopped.View.StoppedBy = mo.Some(branch.User)
		if mode != "unverified" {
			stopped.DriverState.Runtime = mo.Some(`{"resource":"retained"}`)
		}
		_, e = repo.CommitTurn(ctx, stopped)
		require.NoError(t, e)
		var failure branch.Result
		failure.Disposition, failure.Diagnostic, failure.Retained = branch.Failed, mo.Some("cleanup failed"), true
		require.NoError(t, repo.FinishMember(ctx, member, failure))

		// Act at startup while the resource is still present.
		if mode != "unverified" {
			pending, startupErr := repo.Outstanding(ctx)
			require.NoError(t, startupErr)
			require.Empty(t, pending)
		}
		current := preview()
		// Assert no automatic interruption, but a new operator review remains actionable.
		require.False(t, current.Stopping)
		require.Equal(t, []string{mode}, current.Operations)
		require.Equal(t, []branch.Node{member}, current.Members)
		require.ErrorIs(t, repo.ReserveLaunch(ctx, "blocked", target.Task, "late", "/work"), branch.ErrFenced)
		require.ErrorIs(t, repo.AdmitAttempt(ctx, stopped.View.Admit(), 2, mo.None[string]()), branch.ErrFenced)
		_, progress, e := reads.ReadReceipt(ctx, mode)
		require.NoError(t, e)
		require.Equal(t, branch.Failed, progress.Disposition)
		require.True(t, progress.Members[0].Retained)

		// Act with either a fresh Stop or verified cleanup before Fleet startup.
		if mode == "retry" {
			intent.ID = "explicit"
			_, retry, retryErr := repo.Fence(ctx, intent, current)
			require.NoError(t, retryErr)
			require.Equal(t, current.Members, retry.Members)
			require.True(t, preview().Stopping)
		}
		released := stopped
		released.View.Version.Revision++
		released.Event = execution.RuntimeReleased
		released.DriverState.Runtime = mo.Some("")
		_, e = repo.CommitTurn(ctx, released)
		require.NoError(t, e)
		if mode == "retry" {
			var result branch.Result
			result.Disposition, result.StoppedBy = branch.Stopped, mo.Some(branch.User)
			require.NoError(t, repo.FinishMember(ctx, member, result))
			_, retried, readErr := reads.ReadReceipt(ctx, intent.ID)
			require.NoError(t, readErr)
			require.Equal(t, branch.Completed, retried.Disposition)
		} else {
			pending, startupErr := repo.Outstanding(ctx)
			require.NoError(t, startupErr)
			require.Empty(t, pending)
		}
		// Assert admission reopens without rewriting the failed operation as a success.
		require.NoError(t, repo.Fenced(ctx, target.Task))
		require.NoError(t, repo.Fenced(ctx, session.ID))
		require.Empty(t, preview().Operations)
		_, progress, e = reads.ReadReceipt(ctx, mode)
		require.NoError(t, e)
		require.Equal(t, branch.Failed, progress.Disposition)
		require.Equal(t, failure.Diagnostic, progress.Members[0].Diagnostic)
		require.False(t, progress.Members[0].Retained)
	}
	// Restore scans the entire store, so each crash must finish before the next admission.
	for _, phase := range []execution.Attempt{execution.Preparing, execution.Dispatching} {
		checkInterruptedCandidate(t, repo, reads, phase, false)
		checkInterruptedCandidate(t, repo, reads, phase, true)
	}
}

// checkInterruptedCandidate recovers a fenced follow-up or steer before actor cancellation.
func checkInterruptedCandidate(
	t *testing.T,
	repo *store.Service,
	reads *inspection.Service,
	phase execution.Attempt,
	steer bool,
) {
	t.Helper()
	ctx := t.Context()
	// Arrange a pending B over a running A without a handle or a completed A with a retained resource.
	dirs := projectdir.New(hostfile.New())
	cwd, err := dirs.ResolveWorkingDirectory(t.TempDir())
	require.NoError(t, err)
	view := reserveSessionAt(t, repo, cwd)
	if steer {
		input, accepted := firstPrompt(view, mo.None[string]())
		_, err := repo.CommitTurn(ctx, input, accepted)
		require.NoError(t, err)
		view = accepted.View
	} else {
		done, _ := answerFirstPrompt(t, repo, view, mo.Some(`{"resource":"retained"}`))
		require.NoError(t, repo.ConsumeDelivery(ctx, view.ID, 1, time.Now()))
		view = done.View
	}
	view.State = view.Admit()
	require.NoError(t, repo.AdmitAttempt(ctx, view.State, 2, mo.None[string]()))
	if phase == execution.Dispatching {
		input := inputUpdate(view)
		input.EventPromptNumber = 2
		_, err := repo.CommitTurn(ctx, input)
		require.NoError(t, err)
	}
	target := branch.Target{
		Task:    "orch-1",
		Session: view.ID,
	}
	scope, err := repo.InspectBranch(ctx, target)
	require.NoError(t, err)
	intent := chat.Intent{
		ID:     view.ID,
		Kind:   branch.Stop,
		Target: view.ID,
		Digest: "reviewed",
	}
	_, admitted, err := repo.Fence(ctx, intent, scope)
	require.NoError(t, err)
	require.Len(t, admitted.Members, 1)

	ctrl := gomock.NewController(t)
	adapter := NewMockDriver(ctrl)
	retained := NewMockRetainedDriver(ctrl)
	handle := NewMockAgentHandle(ctrl)
	adapter.EXPECT().ValidateSaved(gomock.Any())
	recovered := uc.RecoveredHandle{
		Handle:           handle,
		Activate:         nil,
		Observations:     nil,
		LossProgress:     nil,
		InspectionFailed: false,
		Gone:             false,
		PaneScreen:       "",
		Exited:           false,
	}
	inspect := gomock.Cond(func(r uc.RecoveryRequest) bool {
		return r.Operation == uc.InspectRetained && r.Resource.Runtime != "" && r.BackendID == "native"
	})
	if !steer {
		retained.EXPECT().Recover(gomock.Any(), inspect, gomock.Any()).Return(recovered, nil)
		handle.EXPECT().Close()
	}
	signals := live.New()
	flows := workflow.New(nil, signals, nil, catalog.New(config.Config{}, nil), workflow.ActivationText{})
	svc := uc.New(repo, reads, dirs, nil, flows, signals, map[driver.Kind]uc.Driver{
		driver.ACP: struct {
			*MockDriver
			*MockRetainedDriver
		}{
			MockDriver:         adapter,
			MockRetainedDriver: retained,
		},
	})
	svc.ConfigureManaged(uc.ManagedServices{
		Stops:     repo,
		Store:     repo,
		Signals:   signals,
		DaemonURL: "",
		Bindings:  nil,
		Catalog:   nil,
		Workflows: nil,
	})
	// Act in daemon startup order, with no live command or backend resubmission.
	require.NoError(t, svc.Restore(ctx))
	wake := signals.SubscribeChanges()
	require.NoError(t, fleet.New(svc).Restore(ctx))
	select {
	case <-wake:
	case <-time.After(20 * time.Second):
		t.Fatal("stop did not finish")
	}
	// Assert a steer leaves cancellation on A, whereas a follow-up shadows A's completed answer.
	views, err := reads.ReadSessions(ctx, target.Task, view.LocalID)
	require.NoError(t, err)
	require.Len(t, views, 1)
	current := views[0]
	require.False(t, current.HasRuntime)
	require.Equal(t, execution.Canceled, current.Attempt, phase)
	if steer {
		require.True(t, current.CandidateStop.IsNone())
		require.Equal(t, execution.Stopped, current.Outcome.MustGet())
		require.Equal(t, mo.Some(branch.User), current.StoppedBy)
		require.EqualValues(t, 1, current.ResultAttempt.MustGet())
	} else {
		require.Equal(t, execution.Completed, current.Outcome.MustGet())
		require.Equal(t, "prior", current.Response.MustGet())
		require.Equal(t, mo.Some(branch.User), current.CandidateStop, phase)
	}
	_, progress, err := reads.ReadReceipt(ctx, intent.ID)
	require.NoError(t, err)
	require.Equal(t, branch.Completed, progress.Disposition)
	member := progress.Members[0]
	require.EqualValues(t, 2, member.Attempt)
	require.Equal(t, branch.Stopped, member.Disposition)
	require.Equal(t, mo.Some(branch.User), member.StoppedBy)
	require.False(t, member.Retained)
	parent := status.New(reads, repo, signals, svc.Shutdown(), time.Now)
	state, err := parent.Status(ctx, target.Task, view.LocalID)
	require.NoError(t, err)
	wait, err := parent.Wait(ctx, target.Task, mcp.WaitRequest{
		LocalIDs: []string{view.LocalID},
		Timeout:  time.Second,
	}, nil)
	require.NoError(t, err)
	require.False(t, wait.TimedOut)
	require.Len(t, state, 1)
	require.Equal(t, state, wait.Results)
	require.Equal(t, execution.Stopped, state[0].Outcome.MustGet())
	require.Equal(t, branch.User, state[0].StoppedBy.MustGet())
	require.True(t, state[0].WaitResponse().IsNone())
	if steer {
		// Act with an explicit continuation after Fleet releases the fence.
		saved, _, readErr := repo.ReadLaunch(ctx, view.ID)
		require.NoError(t, readErr)
		adapter.EXPECT().PrepareResume(gomock.Any(), saved.Prepared, cwd).Return(saved.Prepared, nil)
		var launch uc.LaunchRequest
		var events chan<- uc.DriverEvent
		adapter.EXPECT().Launch(gomock.Any(), saved.Prepared, gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, _ uc.PreparedLaunch, req uc.LaunchRequest,
				ch chan<- uc.DriverEvent,
			) (uc.AgentHandle, error) {
				launch, events = req, ch
				return handle, nil
			})
		handle.EXPECT().ConfirmResume(gomock.Any(), gomock.Any())
		handle.EXPECT().Submit(gomock.Any(), gomock.Any(), false).DoAndReturn(
			func(ctx context.Context, in uc.Input, _ bool) error {
				for _, kind := range []uc.DriverEventKind{uc.InputSent, uc.TurnAccepted} {
					if e := uc.NewBarrierEvent(kind, launch.Epoch).
						ForAttempt(in.AttemptID).
						Publish(ctx, events); e != nil {
						return e
					}
				}
				return nil
			})
		handle.EXPECT().Close()
		err = svc.Send(ctx, mcp.SessionCall{
			Owner: target.Task,
			ID:    mo.None[string](),
		}, view.LocalID, "continue")
		// Assert only the new instruction reaches the same conversation.
		require.NoError(t, err)
		require.Equal(t, "native", launch.BackendID)
		require.EqualValues(t, 3, launch.AttemptID)
	}
	require.NoError(t, svc.Close(ctx))
}
