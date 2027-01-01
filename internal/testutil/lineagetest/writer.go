//go:build integration

// Package lineagetest exercises ancestry statements on the migrated SQLite writer.
package lineagetest

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/repository/sqlite"
)

// Writer supplies two delegation edges in a transaction with the connection-local guards.
func Writer(t *testing.T, check func(*sql.Tx)) {
	t.Helper()
	ctx := t.Context()
	db, err := sqlite.New(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		Exec(t, tx, `INSERT INTO orchestrators(id,initialized_at_ms,physical_cwd) VALUES('root',1,'/repo')`)
		const middle = "middle"
		for _, edge := range [][3]string{{"root", "s1", middle}, {middle, "s2", "leaf"}} {
			Exec(
				t,
				tx,
				`INSERT INTO sessions(id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,
 description,status,prompt_number,last_event_seq,handler_id,installed_version,created_at_ms,updated_at_ms,
 last_activity_at_ms,launch_settings_json,driver_launch_json)
 VALUES (?1,?2,?1,'worker','local','pi_rpc','owner','/repo','/repo','child',
 'running',1,2,'h','1',1,2,2,'{}','{}')`,
				edge[1],
				edge[0],
			)
			Exec(
				t,
				tx,
				`INSERT INTO orchestrators(id,parent_session_id,initialized_at_ms,physical_cwd) VALUES(?,?,1,'/repo')`,
				edge[2],
				edge[1],
			)
		}
		check(tx)
		return nil
	}))
}

// Exec installs a writer fixture.
func Exec(t *testing.T, tx *sql.Tx, query string, args ...any) {
	t.Helper()
	_, err := tx.ExecContext(t.Context(), query, args...)
	require.NoError(t, err)
}

// Plan checks indexed seeds separately from the recursive parent lookups.
func Plan(t *testing.T, tx *sql.Tx, query string, seeds []string, args ...any) string {
	t.Helper()
	// Act on the same connection as the admission or activity write.
	rows, err := tx.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+query, args...)
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	var details []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		require.NoError(t, rows.Scan(&id, &parent, &unused, &detail))
		details = append(details, detail)
	}
	require.NoError(t, rows.Err())
	// Assert only the selected ancestry is expanded.
	plan := strings.Join(details, "\n")
	t.Log(plan)
	for _, bad := range []string{
		"CO-ROUTINE owners", "MATERIALIZE owners", "SCAN root", "SCAN owners", "SCAN task_owners",
	} {
		require.NotContains(t, plan, bad)
	}
	seed, step, ok := strings.Cut(plan, "RECURSIVE STEP")
	require.True(t, ok)
	for _, table := range seeds {
		requireKey(t, seed, table)
	}
	requireKey(t, step, "sessions")
	requireKey(t, step, "orchestrators")
	return plan
}

// requireKey recognizes SQLite primary key and implicit unique index searches on id.
func requireKey(t *testing.T, plan, table string) {
	t.Helper()
	alias := map[string]string{"sessions": "s", "orchestrators": "o", "managed_calls": "t"}[table]
	index := `(?:PRIMARY KEY|(?:COVERING )?INDEX sqlite_autoindex_` + table + `_\d+)`
	require.Regexp(
		t,
		`SEARCH `+alias+` USING `+index+` \(id=\?\)`,
		plan,
	)
}
