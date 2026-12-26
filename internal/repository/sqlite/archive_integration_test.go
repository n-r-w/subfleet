//go:build integration

package sqlite_test

import (
	"testing"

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
		var columns int
		const query = `SELECT count(*) FROM pragma_table_info(?)
 WHERE name='archived_at_ms' AND type='INTEGER' AND "notnull"=0`
		err := db.Reader.QueryRowContext(ctx, query, table).Scan(&columns)
		require.NoError(t, err)
		require.Equal(t, 1, columns)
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
