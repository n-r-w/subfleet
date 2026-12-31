//go:build integration

package execution_test

import (
	"context"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	store "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
	"github.com/n-r-w/subfleet/internal/usecase/live"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
	"github.com/n-r-w/subfleet/internal/usecase/status"
)

// TestOverlappingWaitsRollBackPartialBatch checks that the losing batch can retry its exclusive target.
func TestOverlappingWaitsRollBackPartialBatch(t *testing.T) {
	t.Parallel()
	// Arrange three settled turns, with one target overlapping between two waiters.
	db, _ := openStores(t)
	repo := store.New(db, nil)
	parent := status.New(inspection.New(db.Reader), repo, live.New(), nil, time.Now)
	a := reserveSession(t, repo)
	b := reserveSession(t, repo)
	c := reserveSession(t, repo)
	for _, view := range []delegation.View{a, b, c} {
		answerFirstPrompt(t, repo, view, execution.Suspended)
	}
	const timeout = 20 * time.Second
	var winner mcp.WaitResult
	var winnerErr error

	// Act by completing the competing wait after the first snapshot but before its claim.
	first, err := parent.Wait(t.Context(), "orch-1", mcp.WaitRequest{
		LocalIDs: []string{a.LocalID, b.LocalID, a.LocalID},
		Timeout:  timeout,
	}, func(_ context.Context, progress mcp.WaitProgress) {
		if progress.Settled == 2 {
			winner, winnerErr = parent.Wait(t.Context(), "orch-1", mcp.WaitRequest{
				LocalIDs: []string{b.LocalID, c.LocalID},
				Timeout:  timeout,
			}, nil)
		}
	})

	// Assert the first update of the contended batch rolled back, so it could claim A after refreshing.
	require.NoError(t, winnerErr)
	require.Len(t, winner.Results, 2)
	require.Equal(t, b.LocalID, winner.Results[0].LocalID)
	require.Equal(t, c.LocalID, winner.Results[1].LocalID)
	require.NoError(t, err)
	require.Len(t, first.Results, 1)
	require.Equal(t, a.LocalID, first.Results[0].LocalID)
	require.Equal(t, []string{b.LocalID}, first.InactiveLocalIDs)

	// Act with all previously delivered targets in a new order and a tiny deadline.
	again, err := parent.Wait(t.Context(), "orch-1", mcp.WaitRequest{
		LocalIDs: []string{c.LocalID, a.LocalID, c.LocalID, b.LocalID},
		Timeout:  time.Nanosecond,
	}, nil)

	// Assert there are no duplicate deliveries or inactive IDs, and no timeout.
	require.NoError(t, err)
	require.False(t, again.TimedOut)
	require.Empty(t, again.Results)
	require.Equal(t, []string{c.LocalID, a.LocalID, b.LocalID}, again.InactiveLocalIDs)
}

// TestLiveFaultDeliverySurvivesRecovery checks that each recovered fault settles on the attempt already claimed.
func TestLiveFaultDeliverySurvivesRecovery(t *testing.T) {
	t.Parallel()
	for _, phase := range []execution.Attempt{execution.Refused, execution.Queued} {
		t.Run(string(phase), func(t *testing.T) {
			t.Parallel()
			// Arrange an accepted turn and a later steer that either queued or was refused.
			ctx := t.Context()
			dir := t.TempDir()
			db := store.OpenSeededTestDB(t, dir)
			writer := openMigrationDB(t, dir)
			seedOrchestrator(t, writer, "orch-1", mo.None[string]())
			repo := store.New(db, nil)
			view := reserveSession(t, repo)
			input, accepted := firstPrompt(view)
			_, err := repo.CommitTurn(ctx, input, accepted)
			require.NoError(t, err)
			admitted := accepted.View
			admitted.State = admitted.Admit()
			require.NoError(t, repo.AdmitAttempt(ctx, admitted.State, 2, mo.None[string]()))
			steer := inputUpdate(admitted)
			steer.Event = execution.InputQueued
			if phase == execution.Refused {
				steer.Event = execution.SubmissionFailed
			}
			steer.BackendID = accepted.BackendID
			steer.View.Attempt = phase
			steer.EventPromptNumber = 2
			_, err = repo.CommitTurn(ctx, steer)
			require.NoError(t, err)
			reads := inspection.New(db.Reader)
			observations := live.New()
			parent := status.New(reads, repo, observations, nil, time.Now)
			fault := steer.View
			fault.Status = execution.Error
			observations.PublishFault(fault)
			request := mcp.WaitRequest{
				LocalIDs: []string{view.LocalID},
				Timeout:  time.Second,
			}

			// Act by claiming the live fault before any durable turn settlement.
			wait, err := parent.Wait(ctx, "orch-1", request, nil)
			// Assert the claim follows the refused steer predecessor or the queued steer candidate.
			require.NoError(t, err)
			require.Len(t, wait.Results, 1)
			owner := accepted.View.Version.AttemptID
			if phase == execution.Queued {
				owner = admitted.Version.AttemptID
			}
			require.Equal(t, mo.Some(owner), wait.Results[0].ResultAttempt)
			require.Equal(t, mo.Some(execution.Failed), wait.Results[0].Outcome)

			// Act by reopening SQLite with a fresh actor registry and recovering unfinished work.
			require.NoError(t, writer.Close())
			require.NoError(t, db.Close())
			reopened, err := sqlite.New(ctx, dir)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, reopened.Close()) })
			repo = store.New(reopened, nil)
			reads = inspection.New(reopened.Reader)
			observations = live.New()
			svc := uc.New(repo, reads, nil, nil, nil, observations, nil)
			require.NoError(t, svc.Restore(ctx))
			t.Cleanup(func() { require.NoError(t, svc.Close()) })
			parent = status.New(reads, repo, observations, svc.Shutdown(), time.Now)
			wait, err = parent.Wait(ctx, "orch-1", request, nil)

			// Assert recovery did not replay the failure under a different owner.
			require.NoError(t, err)
			require.False(t, wait.TimedOut)
			require.Empty(t, wait.Results)
			require.Equal(t, request.LocalIDs, wait.InactiveLocalIDs)
		})
	}
}

// TestSavedAnswerSurvivesDriverRemoval checks that recovery preserves results and does not replay a lost handle.
func TestSavedAnswerSurvivesDriverRemoval(t *testing.T) {
	t.Parallel()
	// Arrange a completed turn with a persisted runtime and no registered driver.
	ctx := t.Context()
	db, writer := openStores(t)
	repo, reads := store.New(db, nil), inspection.New(db.Reader)
	view := reserveSession(t, repo)
	done, _ := answerFirstPrompt(t, repo, view, execution.Idle)
	const seedRetained = `UPDATE sessions SET driver='tmux_session',runtime_json='retained' WHERE id=?`
	_, err := writer.ExecContext(ctx, seedRetained, view.ID)
	require.NoError(t, err)

	// Act across two daemon starts with the same SQLite database.
	var previous delegation.View
	for range 2 {
		svc := uc.New(repo, reads, nil, nil, nil, live.New(), nil)
		require.NoError(t, svc.Restore(ctx))
		require.NoError(t, svc.Close())
		views, readErr := reads.ReadSessions(ctx, "orch-1", view.LocalID)
		require.NoError(t, readErr)

		// Assert the answer remains readable and subsequent starts leave its history alone.
		require.Len(t, views, 1)
		require.Equal(t, done.View.Response, views[0].Response)
		require.Equal(t, done.View.Outcome, views[0].Outcome)
		if previous.ID != "" {
			require.Equal(t, previous.Version, views[0].Version)
		}
		previous = views[0]
	}
}

// TestClaimStorageFailureRollsBack checks that a failed SQLite commit exposes no partial delivery.
func TestClaimStorageFailureRollsBack(t *testing.T) {
	t.Parallel()
	// Arrange a pair of settled results and a constraint checked only when delivery commits.
	db, writer := openStores(t)
	repo := store.New(db, nil)
	reads := inspection.New(db.Reader)
	parent := status.New(reads, repo, live.New(), nil, time.Now)
	a := reserveSession(t, repo)
	b := reserveSession(t, repo)
	answerFirstPrompt(t, repo, a, execution.Suspended)
	answerFirstPrompt(t, repo, b, execution.Suspended)
	_, err := writer.ExecContext(t.Context(), `CREATE TABLE delivery_guard(
 session_id TEXT NOT NULL REFERENCES sessions(id) DEFERRABLE INITIALLY DEFERRED);
 CREATE TRIGGER reject_delivery AFTER UPDATE OF delivered_at_ms ON execution_attempts
 BEGIN INSERT INTO delivery_guard VALUES ('missing'); END`)
	require.NoError(t, err)
	req := mcp.WaitRequest{
		LocalIDs: []string{a.LocalID, b.LocalID},
		Timeout:  time.Second,
	}

	// Act by waiting on both settled turns while the writer rejects the durable claim.
	result, err := parent.Wait(t.Context(), "orch-1", req, nil)
	// Assert no result is exposed and both delivery markers are still unset.
	require.ErrorContains(t, err, "FOREIGN KEY constraint failed")
	require.Empty(t, result.Results)
	views, err := reads.ReadSessions(t.Context(), "orch-1", "")
	require.NoError(t, err)
	require.Len(t, views, 2)
	require.False(t, views[0].Delivered)
	require.False(t, views[1].Delivered)
}

// TestWaitCancellationBeforeClaim checks that a canceled progress callback leaves the result eligible.
func TestWaitCancellationBeforeClaim(t *testing.T) {
	t.Parallel()
	// Arrange an unread completed result and an observation with cancelable progress.
	db, _ := openStores(t)
	repo := store.New(db, nil)
	parent := status.New(inspection.New(db.Reader), repo, live.New(), nil, time.Now)
	view := reserveSession(t, repo)
	answerFirstPrompt(t, repo, view, execution.Suspended)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	request := mcp.WaitRequest{
		LocalIDs: []string{view.LocalID},
		Timeout:  time.Second,
	}

	// Act by canceling as the candidate snapshot is reported.
	_, err := parent.Wait(ctx, "orch-1", request, func(context.Context, mcp.WaitProgress) { cancel() })
	// Assert cancellation did not consume the result.
	require.ErrorIs(t, err, context.Canceled)

	// Act again without cancellation.
	result, err := parent.Wait(t.Context(), "orch-1", request, nil)
	// Assert the original result can still be claimed.
	require.NoError(t, err)
	require.Len(t, result.Results, 1)
	require.Equal(t, "prior", result.Results[0].WaitResponse().OrEmpty())
}
