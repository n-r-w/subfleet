//go:build integration

package execution_test

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	store "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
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
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES('orch-1','{}',1,0,'released');
 CREATE TRIGGER unchanged_controls BEFORE UPDATE OF controls ON managed_chats
 BEGIN SELECT RAISE(ABORT, 'unexpected rewrite of empty queue controls'); END`,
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
		member := admitted.Members[0]
		stopped := inputUpdate(session)
		stopped.Event = execution.TurnFinished
		stopped.View.State = stopped.View.Stop(execution.Error)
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
		require.ErrorIs(t, repo.ReserveLaunch(ctx, "blocked", target.Task, "late"), branch.ErrFenced)
		require.ErrorIs(t, repo.AdmitAttempt(ctx, stopped.View.Admit(), 2), branch.ErrFenced)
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
}
