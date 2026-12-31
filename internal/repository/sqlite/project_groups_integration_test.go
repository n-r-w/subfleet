//go:build integration

package sqlite_test

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"
	modernsqlite "modernc.org/sqlite"
	sqlitecode "modernc.org/sqlite/lib"

	"github.com/n-r-w/subfleet/internal/repository/sqlite"
)

// TestProjectGroupsMigration preserves pre-existing projects and sessions and enforces schema constraints and cascades.
func TestProjectGroupsMigration(t *testing.T) {
	t.Parallel()
	// Arrange a v035 database populated with a project, restored orchestrator, and session before migration 036.
	ctx, dir := t.Context(), t.TempDir()
	legacy, err := sql.Open("sqlite", filepath.Join(dir, "subfleet.db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, legacy.Close()) })
	provider, err := goose.NewProvider(
		goose.DialectSQLite3,
		legacy,
		os.DirFS("migrations"),
		goose.WithDisableGlobalRegistry(true),
	)
	require.NoError(t, err)
	_, err = provider.UpTo(ctx, 35)
	require.NoError(t, err)
	const seedPre036 = `INSERT INTO projects(key,name,root_path,explicit,created_at_ms,updated_at_ms)
 VALUES ('p_legacy','legacy','/tmp/legacy',1,10,10);
 INSERT INTO orchestrators(id,token_hash,initialized_at_ms,physical_cwd,restored_at_ms)
 VALUES ('orch_legacy','tok',20,'/tmp/legacy',30);
 INSERT INTO sessions(id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,
 description,status,prompt_number,last_event_seq,handler_id,installed_version,created_at_ms,updated_at_ms,
 last_activity_at_ms,launch_settings_json,driver_launch_json)
 VALUES ('sess_legacy','orch_legacy','local','','','','','','/tmp/legacy','','finished',0,0,'','',20,20,20,'{}','{}');`
	_, err = legacy.ExecContext(ctx, seedPre036)
	require.NoError(t, err)
	require.NoError(t, legacy.Close())

	// Act by opening the database with current migrations so migration 036 runs.
	db, err := sqlite.New(ctx, dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	// Assert pre-existing project, orchestrator restore timestamp, and session survived migration 036 intact.
	var projectName, sessionID string
	var restoredAt int64
	require.NoError(
		t,
		db.Reader.QueryRowContext(ctx, `SELECT name FROM projects WHERE key='p_legacy'`).Scan(&projectName),
	)
	require.Equal(t, "legacy", projectName)
	require.NoError(
		t,
		db.Reader.QueryRowContext(ctx, `SELECT restored_at_ms FROM orchestrators WHERE id='orch_legacy'`).
			Scan(&restoredAt),
	)
	require.Equal(t, int64(30), restoredAt)
	require.NoError(
		t,
		db.Reader.QueryRowContext(ctx, `SELECT id FROM sessions WHERE orchestrator_id='orch_legacy'`).Scan(&sessionID),
	)
	require.Equal(t, "sess_legacy", sessionID)

	// Act and assert unique case-insensitive index and non-blank CHECK constraints.
	err = db.Transact(ctx, func(tx *sql.Tx) error {
		_, writeErr := tx.ExecContext(
			ctx,
			`INSERT INTO project_groups(id,name,created_at_ms,updated_at_ms) VALUES ('grp_1','Work',1,1),('grp_2','Infra',2,2)`,
		)
		return writeErr
	})
	require.NoError(t, err)

	err = db.Transact(ctx, func(tx *sql.Tx) error {
		_, writeErr := tx.ExecContext(
			ctx,
			`INSERT INTO project_groups(id,name,created_at_ms,updated_at_ms) VALUES ('grp_dup','work',3,3)`,
		)
		return writeErr
	})
	var sqliteErr *modernsqlite.Error
	require.ErrorAs(t, err, &sqliteErr)
	require.Equal(t, sqlitecode.SQLITE_CONSTRAINT_UNIQUE, sqliteErr.Code())

	err = db.Transact(ctx, func(tx *sql.Tx) error {
		_, writeErr := tx.ExecContext(
			ctx,
			`INSERT INTO project_groups(id,name,created_at_ms,updated_at_ms) VALUES ('grp_blank','   ',4,4)`,
		)
		return writeErr
	})
	require.ErrorAs(t, err, &sqliteErr)
	require.Equal(t, sqlitecode.SQLITE_CONSTRAINT_CHECK, sqliteErr.Code())

	// Act by inserting memberships and deleting one group, then deleting the project.
	err = db.Transact(ctx, func(tx *sql.Tx) error {
		_, writeErr := tx.ExecContext(
			ctx,
			`INSERT INTO project_group_memberships(project_key,group_id,created_at_ms)
 VALUES ('p_legacy','grp_1',5),('p_legacy','grp_2',5)`,
		)
		return writeErr
	})
	require.NoError(t, err)

	err = db.Transact(ctx, func(tx *sql.Tx) error {
		_, writeErr := tx.ExecContext(ctx, `DELETE FROM project_groups WHERE id='grp_1'`)
		return writeErr
	})
	require.NoError(t, err)

	// Assert deleting grp_1 cascaded only its membership while keeping the project, session, and grp_2 link.
	var remainingCount int
	require.NoError(
		t,
		db.Reader.QueryRowContext(
			ctx,
			`SELECT count(*) FROM project_group_memberships WHERE project_key='p_legacy'`,
		).Scan(&remainingCount),
	)
	require.Equal(t, 1, remainingCount)
	require.NoError(
		t,
		db.Reader.QueryRowContext(ctx, `SELECT count(*) FROM projects WHERE key='p_legacy'`).Scan(&remainingCount),
	)
	require.Equal(t, 1, remainingCount)
	require.NoError(
		t,
		db.Reader.QueryRowContext(ctx, `SELECT count(*) FROM sessions WHERE id='sess_legacy'`).Scan(&remainingCount),
	)
	require.Equal(t, 1, remainingCount)

	// Act by deleting the project row and assert its remaining membership cascades cleanly.
	err = db.Transact(ctx, func(tx *sql.Tx) error {
		_, writeErr := tx.ExecContext(ctx, `DELETE FROM projects WHERE key='p_legacy'`)
		return writeErr
	})
	require.NoError(t, err)
	require.NoError(
		t,
		db.Reader.QueryRowContext(ctx, `SELECT count(*) FROM project_group_memberships`).Scan(&remainingCount),
	)
	require.Zero(t, remainingCount)
}
