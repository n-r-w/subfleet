//go:build integration

package workspace_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
	"github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	store "github.com/n-r-w/subfleet/internal/repository/workspace"
	wsuc "github.com/n-r-w/subfleet/internal/usecase/workspace"
)

// registry opens real reader and writer connections guarded by the daemon migration.
func registry(t *testing.T) (*store.Service, *sqlite.Service, workspace.Project) {
	t.Helper()
	db, err := sqlite.New(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	p := workspace.Project{
		MemoryExcluded: false,
		Key:            projectid.Key("/repo/.git", "/repo"),
		Name:           "repo",
		RootPath:       "/repo",
		GitCommonDir:   mo.Some("/repo/.git"),
		Explicit:       false,
		DisplayName:    mo.None[string](),
		SetupScript:    mo.None[string](),
		CreatedAtMs:    100,
		UpdatedAtMs:    100,
	}
	return store.New(db, execution.New(db, nil)), db, p
}

// worktreeFixture supplies a creating registry row before observing Git.
func worktreeFixture(p workspace.Project, id, path string) workspace.Worktree {
	return workspace.Worktree{
		ID:                id,
		ProjectKey:        p.Key,
		Path:              path,
		Ownership:         workspace.OwnershipManaged,
		BaseRef:           mo.Some("refs/heads/main"),
		LastKnownBranch:   mo.None[string](),
		Status:            workspace.WorktreeStatusCreating,
		CreatedBranch:     mo.None[string](),
		CreatedBranchOID:  mo.None[string](),
		CleanupDiagnostic: mo.None[string](),
		CreatedAtMs:       101,
		UpdatedAtMs:       101,
		RemovedAtMs:       mo.None[int64](),
	}
}

// TestProjectLabel preserves an implicit project's override across registry refreshes.
func TestProjectLabel(t *testing.T) {
	t.Parallel()
	// Arrange an active project without an explicit registration.
	repo, _, p := registry(t)
	ctx := t.Context()
	// Act by naming the implicit project and refreshing its canonical facts.
	saved, groups, err := repo.UpdateProjectGeneral(ctx, p, mo.Some("Custom"), mo.None[[]string]())
	require.NoError(t, err)
	require.Empty(t, groups)
	require.NoError(t, repo.BackfillProjects(ctx, []wsuc.BackfillProject{{Project: p, ResolvedMain: true}}))
	current, err := repo.GetProject(ctx, p.Key)
	// Assert the label survives and naming alone does not pin the project.
	require.NoError(t, err)
	require.False(t, saved.Explicit)
	require.Equal(t, "Custom", current.Label())
	require.Equal(t, p.Name, current.Name)
}

// TestRegistryRemoval verifies exclusion, cleanup intent, and durable history after teardown.
func TestRegistryRemoval(t *testing.T) {
	t.Parallel()
	// Arrange a provision registry row in a project that has no chats.
	ctx := t.Context()
	repo, db, p := registry(t)
	tree := worktreeFixture(p, "wt_fixture", "/storage/wt")
	require.NoError(t, repo.InsertCreatingWorktree(ctx, p, tree))

	// Act and assert that creating paths reserve their checkout and are not removable yet.
	paths, err := repo.ListActiveWorktreePaths(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{tree.Path}, paths)
	guarded, err := repo.CheckoutGuarded(ctx, tree.Path)
	require.NoError(t, err)
	require.True(t, guarded)
	_, err = repo.AdmitWorktreeRemoval(ctx, p.Key, tree.ID)
	require.ErrorIs(t, err, workspace.ErrWorktreeBusy)
	collision := worktreeFixture(p, "wt_collision", tree.Path)
	require.ErrorIs(t, repo.InsertExternalWorktree(ctx, p, collision), workspace.ErrWorktreeBusy)

	// Act by recording interrupted creation intent, then marking the checkout ready.
	require.NoError(t, repo.UpdateCreatingBranchIntent(ctx, tree.ID, "topic", "oid"))
	require.NoError(t, repo.SetWorktreeCleanupDiagnostic(ctx, tree.ID, "interrupted"))
	ready, err := repo.MarkWorktreeReady(ctx, tree.ID, "topic")
	// Assert ready rows carry no rollback intent.
	require.NoError(t, err)
	require.True(t, ready.CreatedBranch.IsNone())
	require.True(t, ready.CreatedBranchOID.IsNone())
	require.True(t, ready.CleanupDiagnostic.IsNone())

	// Arrange a historical task durably associated by ID even though its path differs.
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(
			ctx,
			`INSERT INTO orchestrators(id,token_hash,initialized_at_ms,physical_cwd,worktree_id)
 VALUES('task','fixture',1,'/original',?)`,
			tree.ID,
		)
		return err
	}))

	// Act concurrently against the single writer and assert only one admission owns the guard.
	outcomes := make(chan error, 2)
	for range 2 {
		go func() { _, err := repo.AdmitWorktreeRemoval(ctx, p.Key, tree.ID); outcomes <- err }()
	}
	first, second := <-outcomes, <-outcomes
	require.True(t, (first == nil && errors.Is(second, workspace.ErrWorktreeBusy)) ||
		(second == nil && errors.Is(first, workspace.ErrWorktreeBusy)))
	guarded, err = repo.CheckoutGuarded(ctx, tree.Path+"/sub")
	require.NoError(t, err)
	require.True(t, guarded)
	guarded, err = repo.CheckoutGuarded(ctx, tree.Path+"-sibling")
	require.NoError(t, err)
	require.False(t, guarded)

	// Arrange durable activity changing after admission to exercise the writer's final recheck.
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		const seed = `UPDATE orchestrators SET managed_epoch=1 WHERE id='task';
 INSERT INTO managed_chats(orchestrator_id,configuration) VALUES('task','Review');
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES('task','{}',1,0,'starting');`
		_, err := tx.ExecContext(ctx, seed)
		return err
	}))
	// Act and assert neither active work nor an idle open handle can pass final reverification.
	require.ErrorIs(t, repo.VerifyCheckoutIdle(ctx, tree.ID, tree.Path), workspace.ErrWorktreeActiveWork)
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE managed_conversations SET status='ready' WHERE owner='task'`)
		return err
	}))
	require.ErrorIs(t, repo.VerifyCheckoutIdle(ctx, tree.ID, tree.Path), workspace.ErrWorktreeBusy)

	// Arrange the checkout after release of its last handle.
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE managed_conversations SET status='released' WHERE owner='task'`)
		return err
	}))

	// Act through drain verification and finalization.
	drain, err := repo.AdmitCheckoutDrain(ctx, tree.ID, tree.Path)
	require.NoError(t, err)
	require.Empty(t, drain.TaskIDs)
	require.NoError(t, repo.VerifyCheckoutIdle(ctx, tree.ID, tree.Path))
	affected, err := repo.FinalizeWorktreeRemoval(ctx, tree.ID, "latest")
	// Assert the transition leaves the historical binding and releases the path.
	require.NoError(t, err)
	require.Equal(t, []string{"task"}, affected)
	require.NoError(t, repo.UpdateLastKnownBranch(ctx, tree.ID, "stale"))
	removed, err := repo.GetWorktree(ctx, tree.ID)
	require.NoError(t, err)
	require.Equal(t, workspace.WorktreeStatusRemoved, removed.Status)
	require.True(t, removed.RemovedAtMs.IsSome())
	require.Equal(t, "latest", removed.LastKnownBranch.OrEmpty())
	guarded, err = repo.CheckoutGuarded(ctx, tree.Path+"/sub")
	require.NoError(t, err)
	require.False(t, guarded)
	paths, err = repo.ListActiveWorktreePaths(ctx)
	require.NoError(t, err)
	require.Empty(t, paths)
}

// TestRegistryBackfillAndForget preserves project settings and removes only an external association.
func TestRegistryBackfillAndForget(t *testing.T) {
	t.Parallel()
	// Arrange an implicitly backfilled project promoted by a setup mutation.
	ctx := t.Context()
	repo, db, p := registry(t)
	require.NoError(t, repo.BackfillProjects(ctx, []wsuc.BackfillProject{{Project: p, ResolvedMain: false}}))
	saved, _, err := repo.UpdateSetupScript(ctx, p, mo.Some("echo setup"))
	require.NoError(t, err)
	excluded, err := repo.UpdateMemoryExclusion(ctx, p, true)
	require.NoError(t, err)
	// Assert updating only the memory policy preserves existing explicit registration and settings.
	require.True(t, excluded.MemoryExcluded)
	require.True(t, excluded.Explicit)
	require.Equal(t, saved.SetupScript, excluded.SetupScript)
	require.Equal(t, saved.CreatedAtMs, excluded.CreatedAtMs)
	saved = excluded

	// Act by replaying a fallback, then recovering a verified main checkout.
	main := p
	main.RootPath, main.Name = "/verified", "verified"
	main.UpdatedAtMs = saved.UpdatedAtMs + 1
	require.NoError(t, repo.BackfillProjects(ctx, []wsuc.BackfillProject{
		{Project: main, ResolvedMain: false},
		{Project: main, ResolvedMain: true},
		{Project: p, ResolvedMain: false},
	}))
	_, _, err = repo.UpsertExplicitProject(ctx, p, nil, false)
	// Assert the verified identity replaces the fallback without clobbering settings or creation time.
	require.ErrorIs(t, err, workspace.ErrProjectAlreadyExists)
	var duplicate *workspace.ProjectAlreadyExistsError
	require.ErrorAs(t, err, &duplicate)
	require.ErrorContains(t, err, p.Key)
	saved.RootPath, saved.Name, saved.UpdatedAtMs = main.RootPath, main.Name, main.UpdatedAtMs
	require.Equal(t, saved, duplicate.Project)

	// Arrange a project deletion guard on the primary writer.
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO project_deletion_guards(project_key) VALUES(?)`, p.Key)
		return err
	}))
	tree := worktreeFixture(p, "wt_external", "/external")

	// Act and assert the guard prevents pinning the project as part of import.
	require.ErrorIs(t, repo.InsertExternalWorktree(ctx, p, tree), workspace.ErrProjectDeleting)
	_, _, err = repo.UpsertExplicitProject(ctx, p, nil, false)
	require.ErrorIs(t, err, workspace.ErrProjectDeleting)
	_, _, err = repo.UpdateSetupScript(ctx, p, mo.None[string]())
	require.ErrorIs(t, err, workspace.ErrProjectDeleting)
	_, err = repo.UpdateMemoryExclusion(ctx, p, true)
	require.ErrorIs(t, err, workspace.ErrProjectDeleting)
	require.ErrorIs(
		t,
		repo.BackfillProjects(ctx, []wsuc.BackfillProject{{Project: p, ResolvedMain: false}}),
		workspace.ErrProjectDeleting,
	)

	// Arrange an imported worktree with an associated root after releasing the guard.
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM project_deletion_guards WHERE project_key=?`, p.Key)
		return err
	}))
	require.NoError(t, repo.InsertExternalWorktree(ctx, p, tree))
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(
			ctx,
			`INSERT INTO orchestrators(id,token_hash,initialized_at_ms,physical_cwd,worktree_id)
 VALUES('task','fixture',1,?,?)`,
			tree.Path,
			tree.ID,
		)
		return err
	}))

	// Act on Forget.
	affected, orphaned, err := repo.DeleteExternalWorktree(ctx, p.Key, tree.ID)
	// Assert the invisible registration is preserved but no longer owns the forgotten directory.
	require.NoError(t, err)
	require.Equal(t, []string{"task"}, affected)
	require.Equal(t, mo.Some(tree.Path), orphaned)
	var cleared bool
	require.NoError(
		t,
		db.Reader.QueryRowContext(ctx, `SELECT worktree_id IS NULL FROM orchestrators WHERE id='task'`).Scan(&cleared),
	)
	require.True(t, cleared)
	_, err = repo.GetWorktree(ctx, tree.ID)
	require.ErrorIs(t, err, workspace.ErrWorktreeNotFound)
	// Act and assert retries cannot forget a different checkout after the original row is gone.
	_, _, err = repo.DeleteExternalWorktree(ctx, p.Key, tree.ID)
	require.ErrorIs(t, err, workspace.ErrWorktreeNotFound)

	// Arrange the external checkout again, this time with a visible owner of the same directory.
	require.NoError(t, repo.InsertExternalWorktree(ctx, p, tree))
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(
			ctx,
			`INSERT INTO managed_chats(orchestrator_id,configuration) VALUES('task','fixture')`,
		)
		return err
	}))
	// Act on Forget and assert the live directory owner prevents orphaning.
	_, orphaned, err = repo.DeleteExternalWorktree(ctx, p.Key, tree.ID)
	require.NoError(t, err)
	require.True(t, orphaned.IsNone())
}

// TestRegistryNavigationQueries includes archived origins in backfill without treating them as live work.
func TestRegistryNavigationQueries(t *testing.T) {
	t.Parallel()
	// Arrange an archived external origin and a live managed chat in the same project.
	ctx := t.Context()
	repo, db, p := registry(t)
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		const seed = `INSERT INTO orchestrators(id,token_hash,initialized_at_ms,physical_cwd,git_common_dir,archived_at_ms)
 VALUES('archived','token-archived',1,'/repo/archived','/repo/.git',5),
       ('active','token-active',2,'/repo','/repo/.git',NULL);
 INSERT INTO sessions(id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,description,
 status,prompt_number,last_event_seq,handler_id,installed_version,created_at_ms,updated_at_ms,last_activity_at_ms,
 launch_settings_json,driver_launch_json)
 VALUES('session','archived','local','reviewer','local','pi_rpc','fixture','/repo/archived','/repo/archived','',
 'suspended',0,0,'h','1',1,1,1,'{}','{}');
 UPDATE orchestrators SET managed_epoch=1 WHERE id='active';
 INSERT INTO managed_chats(orchestrator_id,configuration) VALUES('active','Review');
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES('active','{}',1,0,'starting');`
		_, err := tx.ExecContext(ctx, seed)
		return err
	}))

	// Act and assert active origin lookup and archived-inclusive backfill use the same project key.
	origin, err := repo.FindProjectOrigin(ctx, p.Key)
	require.NoError(t, err)
	require.Equal(t, "/repo", origin.PhysicalCWD)
	require.True(t, origin.Managed)
	all, err := repo.ListNavigationOriginsForBackfill(ctx)
	require.NoError(t, err)
	require.Len(t, all, 2)
	_, err = repo.FindProjectOrigin(ctx, "missing")
	require.ErrorIs(t, err, workspace.ErrProjectNotFound)

	// Act on the chat count inputs and assert running status is preserved only for the live chat.
	chats, err := repo.ListProjectChats(ctx, p.Key)
	require.NoError(t, err)
	require.ElementsMatch(t, []wsuc.ProjectChat{
		{
			ID:          "active",
			ProjectKey:  p.Key,
			PhysicalCWD: "/repo",
			WorktreeID:  mo.None[string](),
			Archived:    false,
			Running:     true,
		},
		{
			ID:          "archived",
			ProjectKey:  p.Key,
			PhysicalCWD: "/repo/archived",
			WorktreeID:  mo.None[string](),
			Archived:    true,
			Running:     false,
		},
	}, chats)
	bound, err := repo.TaskCheckout(ctx, "archived")
	require.NoError(t, err)
	require.False(t, bound.Removed)
	require.Equal(t, "/repo/archived", bound.PhysicalCWD)

	// Arrange a backfilled project and promote it explicitly.
	require.NoError(t, repo.BackfillProjects(ctx, []wsuc.BackfillProject{{Project: p, ResolvedMain: false}}))
	result, _, err := repo.UpsertExplicitProject(ctx, p, nil, false)
	require.NoError(t, err)
	require.True(t, result.Explicit)
	// Act and assert every registry reader returns the visible project.
	listed, err := repo.ListProjects(ctx)
	require.NoError(t, err)
	require.Equal(t, []workspace.Project{result}, listed)
	read, err := repo.GetProject(ctx, p.Key)
	require.NoError(t, err)
	require.Equal(t, result, read)
}

// TestRegistryCleanupRetry verifies failed creation is removable and clean rollback drops its reservation.
func TestRegistryCleanupRetry(t *testing.T) {
	t.Parallel()
	// Arrange a failed creating row carrying an actionable diagnostic.
	ctx := t.Context()
	repo, _, p := registry(t)
	tree := worktreeFixture(p, "wt_retry", "/managed")
	require.NoError(t, repo.InsertCreatingWorktree(ctx, p, tree))
	require.NoError(t, repo.SetWorktreeCleanupDiagnostic(ctx, tree.ID, "fixture cleanup blocked"))

	// Act and assert failed work is visible in the sweep partition but cannot launch as ready.
	creating, err := repo.ListCreatingWorktrees(ctx)
	require.NoError(t, err)
	require.Len(t, creating, 1)
	require.Equal(t, tree.ID, creating[0].ID)
	ready, err := repo.ListAllReadyWorktrees(ctx)
	require.NoError(t, err)
	require.Empty(t, ready)
	all, err := repo.ListProjectWorktrees(ctx, p.Key)
	require.NoError(t, err)
	require.Equal(t, creating, all)

	// Act by admitting cleanup and then aborting its reversible guard.
	_, err = repo.AdmitWorktreeRemoval(ctx, p.Key, tree.ID)
	require.NoError(t, err)
	require.NoError(t, repo.ReleaseWorktreeRemovalGuard(ctx, tree.ID))
	// Assert irreversible verification is no longer permitted, and verified cleanup can clear the row.
	require.ErrorIs(t, repo.VerifyCheckoutIdle(ctx, tree.ID, tree.Path), workspace.ErrWorktreeBusy)
	require.NoError(t, repo.DeleteCreatingWorktree(ctx, tree.ID))
	// Act on a late worker result and assert it cannot resurrect a reconciled creating row.
	_, err = repo.MarkWorktreeReady(ctx, tree.ID, "late-result")
	require.ErrorIs(t, err, workspace.ErrWorktreeBusy)
	_, err = repo.GetWorktree(ctx, tree.ID)
	require.ErrorIs(t, err, workspace.ErrWorktreeNotFound)
}

// TestRegistryRejectsInvalidRemoval does not let wrong identities, external ownership, or live work claim a guard.
func TestRegistryRejectsInvalidRemoval(t *testing.T) {
	t.Parallel()
	// Arrange active managed and external worktrees with a starting chat in the managed checkout.
	ctx := t.Context()
	repo, db, p := registry(t)
	managed := worktreeFixture(p, "wt_managed", "/managed")
	external := worktreeFixture(p, "wt_external", "/external")
	require.NoError(t, repo.InsertCreatingWorktree(ctx, p, managed))
	_, err := repo.MarkWorktreeReady(ctx, managed.ID, "topic")
	require.NoError(t, err)
	require.NoError(t, repo.InsertExternalWorktree(ctx, p, external))
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		const seed = `INSERT INTO orchestrators(id,token_hash,initialized_at_ms,managed_epoch,physical_cwd)
 VALUES('active','token-active',2,1,'/managed/subdir');
 INSERT INTO managed_chats(orchestrator_id,configuration) VALUES('active','Review');
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES('active','{}',1,0,'starting');`
		_, err := tx.ExecContext(ctx, seed)
		return err
	}))

	// Act and assert mismatched project, wrong ownership, and unknown IDs are not admitted.
	_, err = repo.AdmitWorktreeRemoval(ctx, p.Key, "unknown")
	require.ErrorIs(t, err, workspace.ErrWorktreeNotFound)
	_, err = repo.AdmitWorktreeRemoval(ctx, "another-project", managed.ID)
	require.ErrorIs(t, err, workspace.ErrWorktreeNotFound)
	_, err = repo.AdmitWorktreeRemoval(ctx, p.Key, external.ID)
	require.ErrorIs(t, err, workspace.ErrWorktreeNotManaged)
	_, _, err = repo.DeleteExternalWorktree(ctx, p.Key, managed.ID)
	require.ErrorIs(t, err, workspace.ErrWorktreeNotExternal)
	_, _, err = repo.DeleteExternalWorktree(ctx, "another-project", external.ID)
	require.ErrorIs(t, err, workspace.ErrWorktreeNotFound)

	// Act and assert a real running chat cannot acquire a guard or proceed to drain/finalization.
	_, err = repo.AdmitWorktreeRemoval(ctx, p.Key, managed.ID)
	var active *workspace.ActiveWorkError
	require.ErrorAs(t, err, &active)
	require.Equal(t, 1, active.RunningChats)
	_, err = repo.AdmitCheckoutDrain(ctx, managed.ID, managed.Path)
	require.ErrorIs(t, err, workspace.ErrWorktreeBusy)
	_, err = repo.FinalizeWorktreeRemoval(ctx, managed.ID, "")
	require.ErrorIs(t, err, workspace.ErrWorktreeBusy)
}

// TestBackfillBatchRollsBack leaves no partial registry when a row violates the canonical identity constraint.
func TestBackfillBatchRollsBack(t *testing.T) {
	t.Parallel()
	// Arrange two rows claiming the same Git common directory under different keys.
	ctx := t.Context()
	repo, _, p := registry(t)
	duplicate := p
	duplicate.Key = "duplicate-key"

	// Act on the bulk writer and assert it cannot partially commit one of the projects.
	require.Error(
		t,
		repo.BackfillProjects(
			ctx,
			[]wsuc.BackfillProject{{Project: p, ResolvedMain: false}, {Project: duplicate, ResolvedMain: false}},
		),
	)
	rows, err := repo.ListProjects(ctx)
	require.NoError(t, err)
	require.Empty(t, rows)
}

// TestRegistryPropagatesCanceledReads preserves context failure instead of returning empty results.
func TestRegistryPropagatesCanceledReads(t *testing.T) {
	t.Parallel()
	// Arrange a canceled snapshot request on real reader connections.
	repo, _, p := registry(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	// Act and assert neither project discovery nor activity silently returns an empty result.
	_, err := repo.FindProjectOrigin(ctx, p.Key)
	require.ErrorIs(t, err, context.Canceled)
	_, err = repo.ListProjectChats(ctx, p.Key)
	require.ErrorIs(t, err, context.Canceled)
}

// TestSetupWriteRollsBackNewRegistration prevents partial pinning if the script update cannot commit.
func TestSetupWriteRollsBackNewRegistration(t *testing.T) {
	t.Parallel()
	// Arrange a failure at the script write after the project has been upserted on the writer.
	ctx := t.Context()
	repo, db, p := registry(t)
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		const trigger = `CREATE TRIGGER reject_fixture_script BEFORE UPDATE OF setup_script ON projects
 BEGIN SELECT RAISE(ABORT, 'fixture write failure'); END`
		_, err := tx.ExecContext(ctx, trigger)
		return err
	}))

	// Act and assert the original diagnostic survives and no project row is published.
	_, _, err := repo.UpdateSetupScript(ctx, p, mo.Some("echo changed"))
	require.ErrorContains(t, err, "fixture write failure")
	_, err = repo.GetProject(ctx, p.Key)
	require.ErrorIs(t, err, workspace.ErrProjectNotFound)
}
