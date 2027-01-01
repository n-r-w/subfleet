//go:build integration

package execution_test

import (
	"database/sql"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	execuc "github.com/n-r-w/subfleet/internal/usecase/execution"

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
			IdleTaskIDs:     nil,
			FailedTaskIDs:   nil,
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

	// Arrange a settled stdio session with no runtime descriptor and a reservation in a sibling checkout.
	_, err = writer.ExecContext(ctx, `UPDATE sessions SET status='idle',runtime_json=NULL WHERE id=?`, view.ID)
	require.NoError(t, err)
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

// TestReserveLaunchCheckout admits subagents by their target checkout, not just their owning task.
func TestReserveLaunchCheckout(t *testing.T) {
	t.Parallel()
	// Arrange a root outside the checkout and a checkout still being provisioned.
	ctx := t.Context()
	db, writer := openStores(t)
	repo := store.New(db, nil)
	_, err := writer.ExecContext(ctx, `INSERT INTO projects(key,name,root_path,created_at_ms,updated_at_ms)
 VALUES('project','project','/main',0,0);
 INSERT INTO worktrees(id,project_key,path,ownership,status,created_at_ms,updated_at_ms)
 VALUES('wt','project','/wt','managed','creating',0,0)`)
	require.NoError(t, err)

	// Act and assert that the writer rejects the guarded descendant.
	err = repo.ReserveLaunch(ctx, "new", "orch-1", "child", "/wt/subdirectory")
	require.ErrorIs(t, err, workspace.ErrWorktreeBusy)

	// Arrange for provisioning to complete.
	_, err = writer.ExecContext(ctx, "UPDATE worktrees SET status='ready' WHERE id='wt'")
	require.NoError(t, err)

	// Act and assert that the durable pending launch counts as checkout work.
	require.NoError(t, repo.ReserveLaunch(ctx, "new", "orch-1", "child", "/wt/subdirectory"))
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		work, readErr := repo.InspectCheckoutWork(ctx, tx, "/wt", "wt")
		require.NoError(t, readErr)
		require.Equal(t, 1, work.ActiveSubagents)
		return nil
	}))
}

// TestManagedCheckoutAdmission checks reservation, held-queue edits, and durable binding after removal.
func TestManagedCheckoutAdmission(t *testing.T) {
	t.Parallel()
	// Arrange a worktree and a managed launch targeting a working subdirectory.
	ctx := t.Context()
	db, writer := openStores(t)
	repo := store.New(db, nil)
	_, err := writer.ExecContext(ctx, `DELETE FROM orchestrators WHERE id='orch-1';
 INSERT INTO projects(key,name,root_path,created_at_ms,updated_at_ms) VALUES('project','Project','/main',0,0);
 INSERT INTO worktrees(id,project_key,path,ownership,status,created_at_ms,updated_at_ms)
 VALUES('wt','project','/wt','managed','creating',0,0)`)
	require.NoError(t, err)
	creation := chat.Intent{
		ID:     "create",
		Kind:   chat.Create,
		Target: "",
		Digest: "launch",
	}
	reservation := execuc.Reservation{
		Configuration: "Review",
		Settings:      execuc.ManagedSettings{},
		Run:           mo.None[workflow.Run](),
		Origin: delegation.Origin{
			Initiator:    config.Orchestrator,
			CWD:          "/wt/sub",
			PhysicalCWD:  "/wt/sub",
			GitCommonDir: mo.None[string](),
		},
		Project: workspace.Project{
			MemoryExcluded: false,
			Key:            "project",
			Name:           "Project",
			RootPath:       "/main",
			GitCommonDir:   mo.None[string](),
			Explicit:       true,
			DisplayName:    mo.None[string](),
			SetupScript:    mo.None[string](),
			CreatedAtMs:    0,
			UpdatedAtMs:    0,
		},
		WorktreeID: mo.Some("wt"),
	}

	// Act and assert that creating is rejected before the explicit-project promotion commits.
	_, err = repo.ReserveChat(ctx, creation, reservation, "verifier")
	require.ErrorIs(t, err, workspace.ErrWorktreeBusy)
	var explicit bool
	require.NoError(
		t,
		db.Reader.QueryRowContext(ctx, "SELECT explicit FROM projects WHERE key='project'").Scan(&explicit),
	)
	require.False(t, explicit)

	// Arrange a ready checkout.
	_, err = writer.ExecContext(ctx, "UPDATE worktrees SET status='ready' WHERE id='wt'")
	require.NoError(t, err)
	// Act and assert fresh admission returns the committed conversation.
	created, err := repo.ReserveChat(ctx, creation, reservation, "verifier")
	require.NoError(t, err)
	require.False(t, created.Replayed)
	require.Equal(t, created.Receipt.TaskID, created.State.ID)
	require.Equal(t, int64(1), created.State.Version.Revision)
	// Act and assert replay returns only the receipt and preserves the checkout binding.
	again, err := repo.ReserveChat(ctx, creation, reservation, "unused")
	require.NoError(t, err)
	require.True(t, again.Replayed)
	require.False(t, again.Registered)
	require.Equal(t, created.Receipt.OperationID, again.Receipt.OperationID)
	require.Zero(t, again.State)
	var binding string
	require.NoError(
		t,
		db.Reader.QueryRowContext(ctx, "SELECT worktree_id FROM orchestrators WHERE id=?", created.Receipt.TaskID).
			Scan(&binding),
	)
	require.Equal(t, "wt", binding)

	// Arrange a concurrent removal guard and commands that can dispatch an input.
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "INSERT INTO worktree_removal_guards(worktree_id,path) VALUES('wt','/wt')")
		return err
	}))
	decide := func(r execuc.ManagedRecord) (execuc.ManagedChange, error) {
		r.State.Version.AttemptID++
		return execuc.ManagedChange{
			OutputOnly:          false,
			Record:              r,
			Uploads:             nil,
			Bind:                "",
			Title:               "",
			Revoke:              false,
			Event:               "",
			Item:                chat.Item{},
			FinishOpen:          "",
			FinishInput:         "",
			Following:           mo.None[execuc.ManagedRecord](),
			Pending:             mo.None[chat.Message](),
			Restored:            nil,
			Remove:              false,
			ActionResult:        "",
			ActionError:         "",
			CompactionResult:    "",
			CompactionError:     "",
			Workflow:            mo.None[workflow.Run](),
			NewCorrection:       mo.None[chat.Correction](),
			UpdatedCorrection:   mo.None[chat.Correction](),
			AuthorizeCorrection: "",
			PlaceCorrections:    false,
			ReturnedAttempt:     false,
			SaveDefault:         mo.None[execuc.OrchestratorDefaultUpdate](),
			SaveCatalog:         mo.None[execuc.OrchestratorCatalogUpdate](),
		}, nil
	}

	// Act and assert that resume and queue edits cannot initiate work while removal is admitted.
	for _, kind := range []string{chat.Resume, chat.Edit, chat.CancelEdit} {
		request := chat.Intent{
			ID:     kind,
			Kind:   kind,
			Target: created.Receipt.TaskID,
			Digest: kind,
		}
		_, err = repo.ChangeChat(ctx, created.Receipt.TaskID, mo.Some(request), mo.None[string](), decide)
		require.ErrorIs(t, err, workspace.ErrWorktreeBusy)
	}

	// Arrange an aborted removal, then verify the same cancel-edit ID can still be admitted.
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM worktree_removal_guards WHERE worktree_id='wt'")
		return err
	}))
	noChange := func(execuc.ManagedRecord) (execuc.ManagedChange, error) { return execuc.ManagedChange{}, nil }
	cancel := chat.Intent{
		ID:     chat.CancelEdit,
		Kind:   chat.CancelEdit,
		Target: created.Receipt.TaskID,
		Digest: chat.CancelEdit,
	}
	canceled, err := repo.ChangeChat(ctx, created.Receipt.TaskID, mo.Some(cancel), mo.None[string](), noChange)
	require.NoError(t, err)
	require.False(t, canceled.Replayed)

	// Arrange durable removal without a temporary guard, then assert execution is rejected but reads remain possible.
	_, err = writer.ExecContext(ctx, "UPDATE worktrees SET status='removed',removed_at_ms=1 WHERE id='wt'")
	require.NoError(t, err)
	open := chat.Intent{
		ID:     "open",
		Kind:   chat.Open,
		Target: created.Receipt.TaskID,
		Digest: "open",
	}
	_, err = repo.ChangeChat(ctx, created.Receipt.TaskID, mo.Some(open), mo.None[string](), noChange)
	require.ErrorIs(t, err, workspace.ErrWorktreeRemoved)
	_, err = repo.ChangeChat(ctx, created.Receipt.TaskID, mo.None[chat.Intent](), mo.None[string](), noChange)
	require.NoError(t, err)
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

	// Arrange the durable state after a failed handle close.
	_, err = writer.ExecContext(ctx, `UPDATE managed_conversations SET status='failed' WHERE owner='orch-1'`)
	require.NoError(t, err)

	// Act and assert teardown consults the close fence without classifying the failed chat as active or retained.
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		drain, admitErr := repo.AdmitCheckoutDrain(ctx, tx, "/wt", "wt_test")
		require.NoError(t, admitErr)
		require.Equal(t, []string{"orch-1"}, drain.TaskIDs)
		work, inspectErr := repo.InspectCheckoutWork(ctx, tx, "/wt", "wt_test")
		require.NoError(t, inspectErr)
		require.NoError(t, work.CheckIdle())
		require.Empty(t, work.IdleTaskIDs)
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
