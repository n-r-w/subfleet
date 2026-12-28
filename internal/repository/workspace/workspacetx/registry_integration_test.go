//go:build integration

package workspacetx_test

import (
	"database/sql"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	"github.com/n-r-w/subfleet/internal/repository/workspace/workspacetx"
)

// openRegistry opens the real migrated SQLite writer and seeds any requested registry rows.
func openRegistry(t *testing.T, fixtures string) *sqlite.Service {
	t.Helper()
	db, err := sqlite.New(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	if fixtures != "" {
		execRegistry(t, db, fixtures)
	}
	return db
}

// execRegistry commits registry fixtures or state changes through the writer.
func execRegistry(t *testing.T, db *sqlite.Service, query string) {
	t.Helper()
	require.NoError(t, db.Transact(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), query)
		return err
	}))
}

// TestUpsertManagedProject checks explicit registration, preserved settings, and write conflicts.
func TestUpsertManagedProject(t *testing.T) {
	t.Parallel()
	// Arrange a clean registry and a managed launch without Git metadata.
	ctx := t.Context()
	db := openRegistry(t, "")
	params := workspacetx.UpsertProjectParams{
		Key:          "p",
		Name:         "first",
		RootPath:     "/first",
		GitCommonDir: "",
		NowMs:        10,
	}
	upsert := func() error {
		return db.Transact(ctx, func(tx *sql.Tx) error {
			_, err := workspacetx.UpsertManagedProjectTx(ctx, tx, params)
			return err
		})
	}
	// Act by upserting the launch.
	require.NoError(t, upsert())
	// Assert the project is explicit with NULL Git metadata and matching timestamps.
	var explicit, absent bool
	var created, updated int64
	require.NoError(t, db.Reader.QueryRowContext(ctx,
		`SELECT explicit, git_common_dir IS NULL, created_at_ms, updated_at_ms FROM projects WHERE key='p'`).
		Scan(&explicit, &absent, &created, &updated))
	require.True(t, explicit)
	require.True(t, absent)
	require.EqualValues(t, 10, created)
	require.Equal(t, created, updated)

	// Arrange operator-owned settings and a later launch resolving the Git metadata.
	execRegistry(t, db, `UPDATE projects SET setup_script='setup', explicit=0 WHERE key='p'`)
	params.Name, params.RootPath, params.GitCommonDir, params.NowMs = "renamed", "/root", "/root/.git", 20
	// Act by registering again, then arriving from a different checkout.
	require.NoError(t, upsert())
	params.GitCommonDir, params.NowMs = "/other/.git", 30
	require.NoError(t, upsert())
	// Assert the operator script, initial timestamp and established Git identity survived.
	var name, path, git, script string
	require.NoError(t, db.Reader.QueryRowContext(
		ctx,
		`SELECT name, root_path, git_common_dir, explicit, setup_script, created_at_ms, updated_at_ms
 FROM projects WHERE key='p'`,
	).
		Scan(&name, &path, &git, &explicit, &script, &created, &updated))
	require.Equal(t, "renamed", name)
	require.Equal(t, "/root", path)
	require.Equal(t, "/root/.git", git)
	require.Equal(t, "setup", script)
	require.True(t, explicit)
	require.EqualValues(t, 10, created)
	require.EqualValues(t, 30, updated)

	// Act by registering a different key for the same Git metadata.
	params.Key, params.GitCommonDir = "duplicate", git
	// Assert SQLite rejects the conflicting project.
	require.Error(t, upsert())

	// Arrange a deletion guard, then try another write.
	execRegistry(t, db, `INSERT INTO project_deletion_guards VALUES('p')`)
	params.Key, params.Name = "p", "blocked"
	// Act and assert the guard prevents the update before it commits.
	require.ErrorIs(t, upsert(), workspace.ErrProjectDeleting)
	require.NoError(t, db.Reader.QueryRowContext(ctx, `SELECT name FROM projects WHERE key='p'`).Scan(&name))
	require.Equal(t, "renamed", name)
}

// TestValidateReadyWorktree reads ready records and rejects ineligible worktree IDs.
func TestValidateReadyWorktree(t *testing.T) {
	t.Parallel()
	// Arrange persisted worktrees with every status and both present and absent nullable fields.
	ctx := t.Context()
	db := openRegistry(t, `
INSERT INTO projects(key,name,root_path,created_at_ms,updated_at_ms) VALUES ('p','p','/p',1,1),('q','q','/q',1,1);
INSERT INTO worktrees(id,project_key,path,ownership,status,created_at_ms,updated_at_ms,removed_at_ms,
 base_ref,last_known_branch,created_branch,created_branch_oid,cleanup_diagnostic)
 VALUES ('ready','p','/trees/r','managed','ready',1,2,NULL,'origin/main','topic','topic','oid',NULL),
        ('building','p','/trees/b','managed','creating',1,2,NULL,NULL,NULL,NULL,NULL,'cleanup'),
        ('removed','p','/trees/r','managed','removed',1,2,2,NULL,'old',NULL,NULL,NULL);
`)
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		// Act by loading a ready worktree.
		tree, err := workspacetx.ValidateReadyWorktreeTx(ctx, tx, "p", "ready")
		// Assert all registry fields are mapped into the ready record.
		require.NoError(t, err)
		require.Equal(t, workspace.Worktree{
			ID:                "ready",
			ProjectKey:        "p",
			Path:              "/trees/r",
			Ownership:         workspace.OwnershipManaged,
			Status:            workspace.WorktreeStatusReady,
			BaseRef:           mo.Some("origin/main"),
			LastKnownBranch:   mo.Some("topic"),
			CreatedBranch:     mo.Some("topic"),
			CreatedBranchOID:  mo.Some("oid"),
			CleanupDiagnostic: mo.None[string](),
			CreatedAtMs:       1,
			UpdatedAtMs:       2,
			RemovedAtMs:       mo.None[int64](),
		}, tree)
		cases := []struct {
			key, id string
			err     error
		}{
			{"q", "ready", workspace.ErrWorktreeNotFound},
			{"p", "absent", workspace.ErrWorktreeNotFound},
			{"p", "building", workspace.ErrWorktreeBusy},
			{"p", "removed", workspace.ErrWorktreeRemoved},
		}
		for _, tc := range cases {
			// Act on each checkout that is not eligible.
			_, loadErr := workspacetx.ValidateReadyWorktreeTx(ctx, tx, tc.key, tc.id)
			// Assert the appropriate error classification.
			require.ErrorIs(t, loadErr, tc.err)
		}
		return nil
	}))
}

// TestDeleteProjectRegistry checks active managed exclusions and deletion of historical or external records.
func TestDeleteProjectRegistry(t *testing.T) {
	t.Parallel()
	// Arrange an active managed worktree in each blocking status and retained history for both projects.
	ctx := t.Context()
	db := openRegistry(t, `
INSERT INTO projects(key,name,root_path,created_at_ms,updated_at_ms) VALUES ('p','p','/p',1,1),('q','q','/q',1,1);
INSERT INTO worktrees(id,project_key,path,ownership,status,created_at_ms,updated_at_ms,removed_at_ms)
 VALUES ('ready','p','/trees/r','managed','ready',1,1,NULL),
        ('building','p','/trees/b','managed','creating',1,1,NULL),
        ('ext','p','/trees/e','external','ready',1,1,NULL),
        ('removed','q','/trees/b','managed','removed',1,1,1);
INSERT INTO orchestrators(id,initialized_at_ms,worktree_id) VALUES('orch-1',1,'ext');
`)
	remove := func(key string) (deleted bool, err error) {
		err = db.Transact(ctx, func(tx *sql.Tx) error {
			var deleteErr error
			deleted, deleteErr = workspacetx.DeleteProjectRegistryTx(ctx, tx, key)
			return deleteErr
		})
		return deleted, err
	}
	// Act and assert deletion is blocked with an active managed checkout.
	deleted, err := remove("p")
	require.ErrorIs(t, err, workspace.ErrProjectHasManagedWorktrees)
	require.False(t, deleted)

	// Arrange removal of the ready checkout; the creating checkout still holds the project.
	execRegistry(t, db, `UPDATE worktrees SET status='removed', removed_at_ms=2 WHERE id='ready'`)
	// Act and assert that creating also prevents deletion.
	deleted, err = remove("p")
	require.ErrorIs(t, err, workspace.ErrProjectHasManagedWorktrees)
	require.False(t, deleted)

	// Arrange completion of the final managed removal.
	execRegistry(t, db, `UPDATE worktrees SET status='removed', removed_at_ms=2 WHERE id='building'`)
	// Act by deleting the project twice.
	deleted, err = remove("p")
	again, againErr := remove("p")
	// Assert that only the first call deletes a project and history no longer references deleted rows.
	require.NoError(t, err)
	require.True(t, deleted)
	require.NoError(t, againErr)
	require.False(t, again)
	var unrelated, historicalChat bool
	require.NoError(t, db.Reader.QueryRowContext(ctx, `SELECT
  EXISTS(SELECT 1 FROM worktrees WHERE id='removed' AND project_key='q'),
  EXISTS(SELECT 1 FROM orchestrators WHERE id='orch-1' AND worktree_id IS NULL)`).
		Scan(&unrelated, &historicalChat))
	require.True(t, unrelated)
	require.True(t, historicalChat)
}

// TestDeleteProjectRegistryRollsBack keeps worktrees and settings when deleting the project fails.
func TestDeleteProjectRegistryRollsBack(t *testing.T) {
	t.Parallel()
	// Arrange a project with an external worktree, settings, and a fault in project deletion.
	ctx := t.Context()
	db := openRegistry(t, `
INSERT INTO projects(key,name,root_path,created_at_ms,updated_at_ms) VALUES ('p','p','/p',1,1);
INSERT INTO worktrees(id,project_key,path,ownership,status,created_at_ms,updated_at_ms)
 VALUES ('external','p','/trees/e','external','ready',1,1);
INSERT INTO shared_settings(scope, project_key, namespace, payload_json, updated_at_ms)
 VALUES ('project','p','test','{"flag":false}',1);
CREATE TRIGGER reject_project_delete BEFORE DELETE ON projects
 BEGIN SELECT RAISE(ABORT, 'project deletion interrupted'); END;`)

	// Act by running the registry deletion in the SQLite writer transaction.
	err := db.Transact(ctx, func(tx *sql.Tx) error {
		_, err := workspacetx.DeleteProjectRegistryTx(ctx, tx, "p")
		return err
	})

	// Assert the write failed without committing the earlier deletions.
	require.Error(t, err)
	var worktreeExists, settingsExist bool
	require.NoError(t, db.Reader.QueryRowContext(ctx, `SELECT
 EXISTS(SELECT 1 FROM worktrees WHERE id='external' AND project_key='p'),
 EXISTS(SELECT 1 FROM shared_settings WHERE scope='project' AND project_key='p' AND namespace='test')`).
		Scan(&worktreeExists, &settingsExist))
	require.True(t, worktreeExists)
	require.True(t, settingsExist)
}

// TestRegistryHelpersPropagateTransactionFailure verifies a failed writer is not treated as an empty registry.
func TestRegistryHelpersPropagateTransactionFailure(t *testing.T) {
	t.Parallel()
	// Arrange an already rolled-back transaction.
	ctx := t.Context()
	db := openRegistry(t, "")
	var closed *sql.Tx
	rollback := db.Transact(ctx, func(tx *sql.Tx) error {
		closed = tx
		return sql.ErrTxDone
	})
	require.ErrorIs(t, rollback, sql.ErrTxDone)

	// Act through the registry operations after the transaction ends.
	_, upsertErr := workspacetx.UpsertManagedProjectTx(ctx, closed, workspacetx.UpsertProjectParams{})
	_, loadErr := workspacetx.ValidateReadyWorktreeTx(ctx, closed, "p", "worktree")
	_, deleteErr := workspacetx.DeleteProjectRegistryTx(ctx, closed, "p")

	// Assert the underlying storage failure survives each operation.
	require.ErrorIs(t, upsertErr, sql.ErrTxDone)
	require.ErrorIs(t, loadErr, sql.ErrTxDone)
	require.ErrorIs(t, deleteErr, sql.ErrTxDone)
}
