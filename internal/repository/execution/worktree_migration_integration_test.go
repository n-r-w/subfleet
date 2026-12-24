//go:build integration

package execution_test

import (
	"database/sql"
	"os"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"
	"modernc.org/sqlite"
	sqlitecode "modernc.org/sqlite/lib"

	dbstate "github.com/n-r-w/subfleet/internal/repository/sqlite"
)

// TestMigration24ProjectsAndWorktrees verifies an additive upgrade from version 23 and its registry constraints.
func TestMigration24ProjectsAndWorktrees(t *testing.T) {
	t.Parallel()
	// Arrange an older database with existing execution data.
	ctx := t.Context()
	dir := t.TempDir()
	writer := openMigrationDB(t, dir)
	provider, err := goose.NewProvider(
		goose.DialectSQLite3, writer, os.DirFS("../sqlite/migrations"), goose.WithDisableGlobalRegistry(true),
	)
	require.NoError(t, err)
	const previousVersion = 23
	_, err = provider.UpTo(ctx, previousVersion)
	require.NoError(t, err)
	_, err = writer.ExecContext(
		ctx,
		`INSERT INTO orchestrators(id,initialized_at_ms,git_common_dir) VALUES('orch-1',1,'/repo/.git');
 INSERT INTO launch_reservations(id,owner,name) VALUES('reservation','orch-1','worker');`,
	)
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	// Act by upgrading through the daemon's normal SQLite startup.
	db, err := dbstate.New(ctx, dir)
	// Assert the original records survived with NULL values in the new columns and the new indexes exist.
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	requireAppliedMigrations(t, readHistory(t, db.Reader))
	var worktreeUnset, cwdUnset bool
	require.NoError(t, db.Reader.QueryRowContext(ctx, `SELECT o.worktree_id IS NULL, r.physical_cwd IS NULL
 FROM orchestrators o JOIN launch_reservations r ON r.owner = o.id
 WHERE r.id = 'reservation'`).Scan(&worktreeUnset, &cwdUnset))
	require.True(t, worktreeUnset)
	require.True(t, cwdUnset)
	var indexes int
	require.NoError(
		t,
		db.Reader.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_schema WHERE type='index' AND name IN (
 'projects_git_common_dir', 'projects_root_path', 'worktrees_project_status', 'worktrees_active_path',
 'orchestrators_worktree_id', 'orchestrators_git_common_dir')`).Scan(&indexes),
	)
	require.Equal(t, 6, indexes)

	// Arrange an existing registry entry for conflict checks and a removed entry sharing the active path.
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(
			ctx,
			`INSERT INTO projects(key,name,root_path,git_common_dir,created_at_ms,updated_at_ms)
 VALUES ('key','project','/repo','/repo/.git',1,1);
 INSERT INTO worktrees(id,project_key,path,ownership,status,created_at_ms,updated_at_ms,removed_at_ms)
 VALUES ('active','key','/wt','managed','creating',1,1,NULL),('removed','key','/wt','managed','removed',1,2,2);`,
		)
		return err
	}))
	const projectInsert = `INSERT INTO projects(key,name,root_path,git_common_dir,explicit,created_at_ms,updated_at_ms)
 VALUES `
	const worktreeInsert = `INSERT INTO worktrees(
 id,project_key,path,ownership,status,created_at_ms,updated_at_ms,removed_at_ms
 ) VALUES `
	cases := []struct {
		sql  string
		code int
	}{
		{projectInsert + `('other','project','/repo','/repo/.git',1,1,1)`, sqlitecode.SQLITE_CONSTRAINT_UNIQUE},
		{projectInsert + `('other','project','/repo','',1,1,1)`, sqlitecode.SQLITE_CONSTRAINT_CHECK},
		{projectInsert + `('other','project','/repo',NULL,2,1,1)`, sqlitecode.SQLITE_CONSTRAINT_CHECK},
		{worktreeInsert + `('other','key','/wt','external','ready',1,1,NULL)`, sqlitecode.SQLITE_CONSTRAINT_UNIQUE},
		{
			worktreeInsert + `('other','unknown','/other','managed','ready',1,1,NULL)`,
			sqlitecode.SQLITE_CONSTRAINT_FOREIGNKEY,
		},
		{worktreeInsert + `('other','key','/other','unknown','ready',1,1,NULL)`, sqlitecode.SQLITE_CONSTRAINT_CHECK},
		{worktreeInsert + `('other','key','/other','managed','unknown',1,1,NULL)`, sqlitecode.SQLITE_CONSTRAINT_CHECK},
		{worktreeInsert + `('other','key','/other','managed','removed',1,1,NULL)`, sqlitecode.SQLITE_CONSTRAINT_CHECK},
		{worktreeInsert + `('other','key','/other','managed','ready',1,1,2)`, sqlitecode.SQLITE_CONSTRAINT_CHECK},
		{`UPDATE orchestrators SET worktree_id='unknown' WHERE id='orch-1'`, sqlitecode.SQLITE_CONSTRAINT_FOREIGNKEY},
	}
	for _, tc := range cases {
		// Act by writing a row that violates one of the new constraints.
		writeErr := db.Transact(ctx, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, tc.sql)
			return err
		})
		// Assert SQLite enforces the expected constraint.
		var constraint *sqlite.Error
		require.ErrorAs(t, writeErr, &constraint, "%s", tc.sql)
		require.Equal(t, tc.code, constraint.Code(), "%s", tc.sql)
	}
}
