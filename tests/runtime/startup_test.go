//go:build integration

package runtime

import (
	"context"
	"database/sql"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	"modernc.org/sqlite"

	"github.com/n-r-w/subfleet-go/internal/app"
	domainconfig "github.com/n-r-w/subfleet-go/internal/domain/config"
)

const (
	// createGooseHistory seeds the version table that another startup would have created.
	createGooseHistory = `CREATE TABLE goose_db_version (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		version_id INTEGER NOT NULL,
		is_applied INTEGER NOT NULL,
		tstamp TIMESTAMP DEFAULT (datetime('now'))
	);
	INSERT INTO goose_db_version (version_id, is_applied) VALUES (0, 1);`

	// readGooseHistory includes every row, including duplicate or non-applied versions.
	readGooseHistory = `SELECT group_concat(version_id || ':' || is_applied, ',' ORDER BY id) FROM goose_db_version`

	// readTables lists non-internal tables, including Goose history.
	readTables = `SELECT group_concat(name, ',' ORDER BY name) FROM sqlite_schema
		WHERE type = 'table' AND name NOT GLOB 'sqlite_*'`
)

// TestStartupMigratesOnce checks that fresh startup records the schema and restart leaves it intact.
func TestStartupMigratesOnce(t *testing.T) {
	t.Parallel()

	// Arrange a fresh daemon state directory.
	state, cfg := configure(t)

	// Act by starting the daemon for the first time.
	_, stop := start(t, cfg)
	db := openObserver(t, state)

	// Assert the application tables and the history of the initial schema.
	checkSQLiteText(t, db, readGooseHistory, "0:1,1:1")
	checkSQLiteText(t, db, readTables, "goose_db_version,orchestrators,sequences")
	var unusedUserVersion int
	require.NoError(t, db.QueryRowContext(t.Context(), `PRAGMA user_version`).Scan(&unusedUserVersion))
	require.Zero(t, unusedUserVersion, "startup must not use a second version store")

	// Act by restarting with the same database and the non-idempotent initial DDL already applied.
	stop()
	start(t, cfg)

	// Assert startup succeeded without replaying the DDL or adding a history row.
	checkSQLiteText(t, db, readGooseHistory, "0:1,1:1")
	checkSQLiteText(t, db, readTables, "goose_db_version,orchestrators,sequences")
}

// TestStartupRefusesNewerSchema checks that startup leaves a newer SQLite database intact.
func TestStartupRefusesNewerSchema(t *testing.T) {
	t.Parallel()

	// Arrange a closed WAL database with Goose history written by a newer binary.
	state, cfg := configure(t)
	require.NoError(t, os.Mkdir(state, 0o700))
	const (
		walOption       = "&_pragma=journal_mode(WAL)"
		futureTable     = `CREATE TABLE future_state (value TEXT NOT NULL)`
		seedFutureState = futureTable + `;
			INSERT INTO future_state (value) VALUES ('preserve me');
			INSERT INTO goose_db_version (version_id, is_applied) VALUES (999, 1);`
		readFutureTable = `SELECT sql FROM sqlite_schema WHERE type = 'table' AND name = 'future_state'`
		readFutureData  = `SELECT group_concat(value, ',' ORDER BY rowid) FROM future_state`
	)
	db, err := sql.Open("sqlite", observerDSN(state)+walOption)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	_, err = db.ExecContext(t.Context(), createGooseHistory+seedFutureState)
	require.NoError(t, err)
	require.NoError(t, db.Close())

	// Act through application startup, which must refuse the file before serving requests.
	startErr := startupError(t, cfg)

	// Assert the reported version and preserved schema, data and Goose history.
	require.ErrorContains(t, startErr, "unsupported SQLite schema version 999")
	observed := openObserver(t, state)
	checkSQLiteText(t, observed, readTables, "future_state,goose_db_version")
	checkSQLiteText(t, observed, readFutureTable, futureTable)
	checkSQLiteText(t, observed, readFutureData, "preserve me")
	checkSQLiteText(t, observed, readGooseHistory, "0:1,999:1")
}

// TestStartupRollsBackMigration checks that failure to record the version also rolls back the DDL.
func TestStartupRollsBackMigration(t *testing.T) {
	t.Parallel()

	// Arrange a version store that rejects the insert after the migration's DDL runs.
	state, cfg := configure(t)
	require.NoError(t, os.Mkdir(state, 0o700))
	db := openObserver(t, state)
	const rejectVersion = `CREATE TRIGGER reject_version BEFORE INSERT ON goose_db_version
		WHEN (SELECT count(*) FROM sqlite_schema WHERE name IN ('orchestrators', 'sequences')) = 2
		BEGIN SELECT RAISE(ABORT, 'test migration history write failed'); END;`
	_, err := db.ExecContext(t.Context(), createGooseHistory+rejectVersion)
	require.NoError(t, err)

	// Act through application startup.
	startErr := startupError(t, cfg)

	// Assert the original SQLite cause and the pre-migration schema and history.
	var sqliteErr *sqlite.Error
	require.ErrorAs(t, startErr, &sqliteErr)
	require.ErrorContains(t, sqliteErr, "test migration history write failed")
	checkSQLiteText(t, db, readTables, "goose_db_version")
	checkSQLiteText(t, db, readGooseHistory, "0:1")
}

// startupError closes the daemon even if startup unexpectedly succeeds.
func startupError(t *testing.T, cfg domainconfig.Config) error {
	t.Helper()
	daemon, err := app.New(t.Context(), cfg)
	if daemon != nil {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		require.NoError(t, daemon.Serve(ctx))
	}
	require.Nil(t, daemon)
	return err
}

// checkSQLiteText compares a single committed SQLite value with the expected text.
func checkSQLiteText(t *testing.T, db *sql.DB, query, want string) {
	t.Helper()
	var got string
	require.NoError(t, db.QueryRowContext(t.Context(), query).Scan(&got))
	require.Equal(t, want, got)
}
