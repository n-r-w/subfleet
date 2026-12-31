//go:build integration

package sqlite_test

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/repository/sqlite"
)

// TestArchiveMigration checks that both root tables support nullable archive timestamps and partial indexes.
func TestArchiveMigration(t *testing.T) {
	t.Parallel()
	// Arrange an empty daemon database.
	ctx := t.Context()
	// Act
	db, err := sqlite.New(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	// Assert
	for _, table := range []string{"orchestrators", "workflow_runs"} {
		for _, column := range []string{"archived_at_ms", "restored_at_ms"} {
			var columns int
			const query = `SELECT count(*) FROM pragma_table_info(?)
 WHERE name=? AND type='INTEGER' AND "notnull"=0`
			err := db.Reader.QueryRowContext(ctx, query, table, column).Scan(&columns)
			require.NoError(t, err)
			require.Equal(t, 1, columns)
		}
	}
	for _, index := range []string{"orchestrators_archived", "workflow_runs_standalone_archived"} {
		var count int
		err := db.Reader.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_schema WHERE name=? AND type='index'`, index).
			Scan(&count)
		require.NoError(t, err)
		require.Equal(t, 1, count)
	}
}

// TestToolBackgroundMigration verifies existing-style managed inserts default to a foreground observation.
func TestToolBackgroundMigration(t *testing.T) {
	t.Parallel()
	// Arrange a migrated daemon database.
	ctx := t.Context()
	db, err := sqlite.New(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	// Act by inspecting the migrated column contract.
	var defaultValue string
	const query = `SELECT dflt_value FROM pragma_table_info('managed_events')
 WHERE name='tool_background' AND type='INTEGER' AND "notnull"=1`
	err = db.Reader.QueryRowContext(ctx, query).Scan(&defaultValue)

	// Assert callers which omit the column retain the original foreground behavior.
	require.NoError(t, err)
	require.Equal(t, "0", defaultValue)
}

// TestArchiveRestoreTimestampMigration preserves existing sessions and runs with NULL restore timestamps.
func TestArchiveRestoreTimestampMigration(t *testing.T) {
	t.Parallel()
	// Arrange a v034 database containing existing active and archived roots.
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
	_, err = provider.UpTo(ctx, 34)
	require.NoError(t, err)
	const seed = `INSERT INTO orchestrators(id,token_hash,initialized_at_ms,archived_at_ms)
 VALUES ('orch-active','tok-a',1000,NULL),('orch-archived','tok-b',2000,3000);
 INSERT INTO sessions(id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,
 description,status,outcome,prompt_number,last_event_seq,handler_id,installed_version,
 created_at_ms,updated_at_ms,last_activity_at_ms,launch_settings_json,driver_launch_json)
 VALUES ('sf-1','orch-active','sf-1','worker','pi','pi_rpc','orchestrator','/work','/work',
 'Existing session','suspended','completed',1,1,'h','1',1000,1100,1100,'{}','{}');
 INSERT INTO workflow_runs(id,workflow_id,initiator,cwd,physical_cwd,definition_json,route_json,visited_json,
 stage_id,revision,status,created_at_ms,updated_at_ms,archived_at_ms)
 VALUES ('run-standalone','flow','orchestrator','/work','/work','{}','[]','{}','start',1,'active',1500,1600,NULL)`
	_, err = legacy.ExecContext(ctx, seed)
	require.NoError(t, err)

	// Act by opening the state directory through the production migration pipeline.
	db, err := sqlite.New(ctx, dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	// Assert existing roots and linked sessions survive with their archive state intact and NULL restored_at_ms.
	var initializedAt int64
	var archivedAt, restoredAt sql.NullInt64
	err = db.Reader.QueryRowContext(
		ctx,
		`SELECT initialized_at_ms, archived_at_ms, restored_at_ms FROM orchestrators WHERE id='orch-active'`,
	).Scan(&initializedAt, &archivedAt, &restoredAt)
	require.NoError(t, err)
	require.Equal(t, int64(1000), initializedAt)
	require.False(t, archivedAt.Valid)
	require.False(t, restoredAt.Valid)

	var sessionDesc string
	err = db.Reader.QueryRowContext(
		ctx,
		`SELECT description FROM sessions WHERE id='sf-1' AND orchestrator_id='orch-active'`,
	).Scan(&sessionDesc)
	require.NoError(t, err)
	require.Equal(t, "Existing session", sessionDesc)

	err = db.Reader.QueryRowContext(
		ctx,
		`SELECT initialized_at_ms, archived_at_ms, restored_at_ms FROM orchestrators WHERE id='orch-archived'`,
	).Scan(&initializedAt, &archivedAt, &restoredAt)
	require.NoError(t, err)
	require.Equal(t, int64(2000), initializedAt)
	require.True(t, archivedAt.Valid)
	require.Equal(t, int64(3000), archivedAt.Int64)
	require.False(t, restoredAt.Valid)

	var updatedAt int64
	err = db.Reader.QueryRowContext(
		ctx,
		`SELECT updated_at_ms, archived_at_ms, restored_at_ms FROM workflow_runs WHERE id='run-standalone'`,
	).Scan(&updatedAt, &archivedAt, &restoredAt)
	require.NoError(t, err)
	require.Equal(t, int64(1600), updatedAt)
	require.False(t, archivedAt.Valid)
	require.False(t, restoredAt.Valid)
}
