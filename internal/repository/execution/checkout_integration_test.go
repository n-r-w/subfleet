//go:build integration

package execution_test

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
	store "github.com/n-r-w/subfleet/internal/repository/execution"
	wsrepo "github.com/n-r-w/subfleet/internal/repository/workspace"
)

// TestCheckoutWork keeps delegated inspection independent of the owning root's checkout.
func TestCheckoutWork(t *testing.T) {
	t.Parallel()
	// Arrange a main-checkout owner, a subdirectory session, and a sibling-prefix reservation.
	ctx := t.Context()
	db, writer := openStores(t)
	repo := store.New(db, nil)
	view := reserveSession(t, repo)
	_, err := writer.ExecContext(ctx, `UPDATE orchestrators SET physical_cwd='/main' WHERE id='orch-1';
 UPDATE sessions SET physical_cwd='/wt/subdirectory';
 INSERT INTO launch_reservations(id, owner, name, physical_cwd) VALUES('sibling','orch-1','sibling','/wt-2');`)
	require.NoError(t, err)

	// Act and assert that only the session targeting the checkout independently blocks removal.
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		work, readErr := repo.InspectCheckoutWork(ctx, tx, "/wt", "wt_test")
		require.NoError(t, readErr)
		require.Equal(t, wsrepo.CheckoutWork{
			RunningChats:    0,
			ActiveSubagents: 1,
			AffectedTaskIDs: []string{"orch-1"},
			IdleTaskIDs:     nil,
			IdleSessionIDs:  nil,
		}, work)
		_, drainErr := repo.AdmitCheckoutDrain(ctx, tx, "/wt", "wt_test")
		require.ErrorIs(t, drainErr, workspace.ErrWorktreeActiveWork)
		return nil
	}))

	// Arrange an inactive but retained session and a reservation hitting the exact root path.
	_, err = writer.ExecContext(ctx, `UPDATE sessions SET status='error',runtime_json='{}' WHERE id=?`, view.ID)
	require.NoError(t, err)
	_, err = writer.ExecContext(ctx, `UPDATE execution_attempts SET phase='sent' WHERE session_id=?`, view.ID)
	require.NoError(t, err)
	_, err = writer.ExecContext(ctx, `UPDATE launch_reservations SET physical_cwd='/wt' WHERE id='sibling'`)
	require.NoError(t, err)

	// Act and assert the reservation alone is active while the session is a release candidate.
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		work, readErr := repo.InspectCheckoutWork(ctx, tx, "/wt", "wt_test")
		require.NoError(t, readErr)
		require.Equal(t, 1, work.ActiveSubagents)
		require.Equal(t, []string{view.ID}, work.IdleSessionIDs)
		return nil
	}))

	// Arrange an idle checkout with a sibling reservation that must not be drained.
	_, err = writer.ExecContext(ctx, `UPDATE launch_reservations SET physical_cwd='/wt-2' WHERE id='sibling'`)
	require.NoError(t, err)

	// Act and assert that the admitted drain identifies only the retained session.
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		drain, admitErr := repo.AdmitCheckoutDrain(ctx, tx, "/wt", "wt_test")
		require.NoError(t, admitErr)
		require.Empty(t, drain.TaskIDs)
		require.Len(t, drain.Sessions, 1)
		require.Equal(t, view.ID, drain.Sessions[0].ID)
		return nil
	}))
}

// TestCheckoutManagedWork distinguishes a starting chat, an idle open chat, and a lifecycle guard.
func TestCheckoutManagedWork(t *testing.T) {
	t.Parallel()
	// Arrange a starting managed chat inside the checkout.
	ctx := t.Context()
	db, writer := openStores(t)
	repo := store.New(db, nil)
	_, err := writer.ExecContext(ctx, `UPDATE orchestrators SET physical_cwd='/wt',managed_epoch=1 WHERE id='orch-1';
 INSERT INTO managed_chats(orchestrator_id,configuration) VALUES('orch-1','Review');
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES('orch-1','{}',1,0,'starting');`)
	require.NoError(t, err)

	// Act and assert that a starting chat blocks admission as active work.
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		work, inspectErr := repo.InspectCheckoutWork(ctx, tx, "/wt", "wt_test")
		require.NoError(t, inspectErr)
		require.Equal(t, 1, work.RunningChats)
		require.Empty(t, work.IdleTaskIDs)
		return nil
	}))

	// Arrange the same chat after its handle has reached idle readiness.
	_, err = writer.ExecContext(ctx, `UPDATE managed_conversations SET status='ready' WHERE owner='orch-1'`)
	require.NoError(t, err)

	// Act and assert that the idle drain contains this root only.
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		drain, admitErr := repo.AdmitCheckoutDrain(ctx, tx, "/wt", "wt_test")
		require.NoError(t, admitErr)
		require.Equal(t, []string{"orch-1"}, drain.TaskIDs)
		require.Empty(t, drain.Sessions)
		return nil
	}))

	// Act with a competing lifecycle guard and assert removal cannot claim the chat.
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		_, guardErr := tx.ExecContext(ctx, `INSERT INTO task_lifecycle_guards(id) VALUES('orch-1')`)
		require.NoError(t, guardErr)
		_, inspectErr := repo.InspectCheckoutWork(ctx, tx, "/wt", "wt_test")
		require.ErrorIs(t, inspectErr, workspace.ErrWorktreeBusy)
		return nil
	}))
}
