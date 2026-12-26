//go:build integration

package sqlite_test

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/require"
	modernsqlite "modernc.org/sqlite"
	sqlitecode "modernc.org/sqlite/lib"

	"github.com/n-r-w/subfleet/internal/repository/sqlite"
)

// TestWorkStagesMigration verifies the seeded catalog, root constraints, deletion and reopening.
func TestWorkStagesMigration(t *testing.T) {
	t.Parallel()
	// Arrange a fresh durable database.
	ctx, dir := t.Context(), t.TempDir()
	db, err := sqlite.New(ctx, dir)
	require.NoError(t, err)
	t.Cleanup(func() {
		if db != nil {
			require.NoError(t, db.Close())
		}
	})

	// Act and assert migration seeds each stage in its canonical category at position zero.
	for _, seed := range []struct{ id, name, category string }{
		{"research", "Research", "research"},
		{"in_progress", "In progress", "active"},
		{"waiting_review", "Waiting review", "waiting"},
		{"on_hold", "On hold", "on_hold"},
	} {
		var name, category string
		var position int
		err = db.Reader.QueryRowContext(ctx, `SELECT name,category,sort_order FROM work_stages WHERE id=?`, seed.id).
			Scan(&name, &category, &position)
		require.NoError(t, err)
		require.Equal(t, seed.name, name)
		require.Equal(t, seed.category, category)
		require.Zero(t, position)
	}

	// Arrange both root kinds and both ways to own a run, plus a child orchestrator.
	err = db.Transact(ctx, func(tx *sql.Tx) error {
		const fixture = `INSERT INTO orchestrators(id,token_hash,initialized_at_ms,work_stage_id)
 VALUES ('root','root',1,'research');
 INSERT INTO sessions(id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,
 description,status,prompt_number,last_event_seq,handler_id,installed_version,created_at_ms,updated_at_ms,
 last_activity_at_ms,launch_settings_json,driver_launch_json)
 VALUES ('session','root','local','','','','','','','','finished',0,0,'','',1,1,1,'{}','{}');
 INSERT INTO orchestrators(id,token_hash,initialized_at_ms,parent_session_id) VALUES ('child','child',1,'session');
 INSERT INTO workflow_runs(id,workflow_id,initiator,cwd,physical_cwd,definition_json,route_json,visited_json,
 stage_id,revision,status,created_at_ms,updated_at_ms,orchestrator_id,session_id,work_stage_id)
 VALUES ('root-run','flow','','','','{}','[]','[]','start',1,'finished',1,1,NULL,NULL,'research'),
 ('owned-run','flow','','','','{}','[]','[]','start',1,'finished',1,1,'root',NULL,NULL),
 ('session-run','flow','','','','{}','[]','[]','start',1,'finished',1,1,NULL,'session',NULL)`
		_, writeErr := tx.ExecContext(ctx, fixture)
		return writeErr
	})
	require.NoError(t, err)

	// Arrange assignments targeting non-root rows.
	for _, stmt := range []string{
		`UPDATE orchestrators SET work_stage_id='research' WHERE id='child'`,
		`UPDATE workflow_runs SET work_stage_id='research' WHERE id='owned-run'`,
		`UPDATE workflow_runs SET work_stage_id='research' WHERE id='session-run'`,
	} {
		// Act by assigning a valid stage to a non-root row.
		err = db.Transact(ctx, func(tx *sql.Tx) error {
			_, writeErr := tx.ExecContext(ctx, stmt)
			return writeErr
		})
		// Assert the CHECK constraint, not the foreign key, rejects the assignment.
		var constraint *modernsqlite.Error
		require.ErrorAs(t, err, &constraint, "%s", stmt)
		require.Equal(t, sqlitecode.SQLITE_CONSTRAINT_CHECK, constraint.Code(), "%s", stmt)
	}

	// Act by deleting the complete catalog and assert the two roots remain, unassigned.
	err = db.Transact(ctx, func(tx *sql.Tx) error {
		_, writeErr := tx.ExecContext(ctx, `DELETE FROM work_stages`)
		return writeErr
	})
	require.NoError(t, err)
	for _, query := range []string{
		`SELECT work_stage_id FROM orchestrators WHERE id='root'`,
		`SELECT work_stage_id FROM workflow_runs WHERE id='root-run'`,
	} {
		var stage sql.NullString
		require.NoError(t, db.Reader.QueryRowContext(ctx, query).Scan(&stage))
		require.False(t, stage.Valid)
	}

	// Act by reopening and assert the migration does not reseed the empty catalog.
	require.NoError(t, db.Close())
	db, err = sqlite.New(ctx, dir)
	require.NoError(t, err)
	var count int
	require.NoError(t, db.Reader.QueryRowContext(ctx, `SELECT count(*) FROM work_stages`).Scan(&count))
	require.Zero(t, count)
}
