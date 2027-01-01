//go:build integration

package registration

import (
	"database/sql"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	"github.com/n-r-w/subfleet/internal/testutil/lineagetest"
	"github.com/n-r-w/subfleet/internal/usecase/orchestrator"
)

// TestRegistrationPlan checks the authentication reader and the restore writer.
func TestRegistrationPlan(t *testing.T) {
	t.Parallel()
	// Arrange both connections on the migrated database.
	ctx := t.Context()
	db, err := sqlite.New(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	check := func(tx *sql.Tx) error {
		// Act on the actual verifier statement.
		plan := lineagetest.Plan(t, tx, verifyOrchestrator, []string{"orchestrators"}, "token", "parent")
		// Assert indexed credential and final root lookups.
		const index = `(?:COVERING )?INDEX \S+`
		require.Regexp(t, `SEARCH o USING `+index+` \(token_hash=\?\)`, plan)
		require.Regexp(t, `SEARCH root USING (?:PRIMARY KEY|`+index+`) \(id=\?\)`, plan)
		return nil
	}
	reader, err := db.Reader.BeginTx(ctx, nil)
	require.NoError(t, err)
	require.NoError(t, check(reader))
	require.NoError(t, reader.Rollback())
	require.NoError(t, db.Transact(ctx, check))
}

// TestVerifyRegistration checks verifier scope and restoration of the top external owner only.
func TestVerifyRegistration(t *testing.T) {
	t.Parallel()
	// Arrange external and managed roots with delegated owners.
	ctx := t.Context()
	db, err := sqlite.New(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	svc := New(db)
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		lineagetest.Exec(t, tx, `INSERT INTO orchestrators(id,token_hash,initialized_at_ms,managed_epoch)
 VALUES ('root','direct',1,NULL),('managed','internal',1,1)`)
		for _, edge := range [][4]string{
			{"root", "s1", "middle", "first"},
			{"middle", "s2", "leaf", "nested"},
			{"managed", "s3", "child", "external"},
		} {
			lineagetest.Exec(
				t,
				tx,
				`INSERT INTO sessions(id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,
 description,status,prompt_number,last_event_seq,handler_id,installed_version,created_at_ms,updated_at_ms,
 last_activity_at_ms,launch_settings_json,driver_launch_json)
 VALUES (?1,?2,?1,'worker','local','pi_rpc','owner','/repo','/repo','child',
 'suspended',1,2,'h','1',1,2,2,'{}','{}')`,
				edge[1],
				edge[0],
			)
			lineagetest.Exec(
				t,
				tx,
				`INSERT INTO orchestrators(id,token_hash,parent_session_id,initialized_at_ms) VALUES(?,?,?,1)`,
				edge[2],
				edge[3],
				edge[1],
			)
		}
		return nil
	}))
	check := func(token string, parent mo.Option[string], owner, root string, archived bool) {
		t.Helper()
		// Arrange an archived root independently for each restore.
		if archived {
			require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
				lineagetest.Exec(t, tx, `UPDATE orchestrators SET archived_at_ms=3 WHERE id=?`, root)
				return nil
			}))
		}
		// Act and assert the reader distinguishes a managed ancestor from a missing verifier.
		reg, id, flag, readErr := readRegistration(
			db.Reader.QueryRowContext(ctx, verifyOrchestrator, token, parent.ToPointer()),
		)
		require.NoError(t, readErr)
		require.Equal(t, owner, reg.Owner)
		require.Equal(t, root, id)
		require.Equal(t, archived, flag)
		// Act through the service and assert any restore was committed.
		got, verifyErr := svc.VerifyRegistration(ctx, token, parent)
		require.NoError(t, verifyErr)
		require.Equal(t, orchestrator.Registration{
			Owner:        owner,
			RestoredRoot: mo.TupleToOption(root, archived),
		}, got)
		if archived {
			var active bool
			require.NoError(
				t,
				db.Reader.QueryRowContext(ctx, `SELECT archived_at_ms IS NULL FROM orchestrators WHERE id=?`, root).
					Scan(&active),
			)
			require.True(t, active)
		}
	}
	none := mo.None[string]()
	check("missing", none, "", "", false)
	check("internal", none, "", "", false)
	check("nested", mo.Some("s1"), "", "", false)
	check("external", mo.Some("s3"), "child", "", false)
	for _, archived := range []bool{false, true} {
		check("direct", none, "root", "root", archived)
		check("nested", mo.Some("s2"), "leaf", "root", archived)
	}
}
