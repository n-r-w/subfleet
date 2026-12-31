//go:build integration

package execution_test

import (
	"os"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	store "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	dbstate "github.com/n-r-w/subfleet/internal/repository/sqlite"
	runstore "github.com/n-r-w/subfleet/internal/repository/workflow"
)

// TestSessionContextUsageMigrationPreservesRows verifies upgrading to and rolling back migration 035.
func TestSessionContextUsageMigrationPreservesRows(t *testing.T) {
	t.Parallel()
	// Arrange a database migrated through schema version 34 containing an existing session row.
	dir := t.TempDir()
	writer := openMigrationDB(t, dir)
	provider, err := goose.NewProvider(
		goose.DialectSQLite3, writer, os.DirFS("../sqlite/migrations"), goose.WithDisableGlobalRegistry(true),
	)
	require.NoError(t, err)
	_, err = provider.UpTo(t.Context(), 35)
	require.NoError(t, err)
	seedOrchestrator(t, writer, "orch-legacy", mo.None[string]())
	_, err = writer.ExecContext(
		t.Context(),
		`INSERT INTO sessions(
		 id, orchestrator_id, local_session_id, agent, backend, driver, initiator,
		 cwd, physical_cwd, description, status, prompt_number, execution_revision, attempt_id,
		 last_event_seq, handler_id, installed_version, created_at_ms, updated_at_ms, last_activity_at_ms,
		 launch_settings_json, driver_launch_json
		) VALUES('sf-legacy', 'orch-legacy', 'sf-1', 'worker', 'pi', 'pi_rpc', 'agent',
		 '/tmp', '/tmp', 'legacy task', 'idle', 1, 1, 1, 1, '', '', 1000, 1000, 1000, '{}', '{}')`,
	)
	require.NoError(t, err)

	// Act by reopening through startup migrations to apply migration 036.
	db, err := dbstate.New(t.Context(), dir)
	require.NoError(t, err)

	// Assert the pre-existing session row survives with NULL context usage columns.
	requireAppliedMigrations(t, readHistory(t, writer))
	var used, limit mo.Option[int64]
	require.NoError(
		t,
		db.Reader.QueryRowContext(
			t.Context(),
			`SELECT context_used_tokens, context_limit_tokens FROM sessions WHERE id = 'sf-legacy'`,
		).Scan(&used, &limit),
	)
	require.True(t, used.IsNone())
	require.True(t, limit.IsNone())
	require.NoError(t, db.Close())

	// Act by rolling back migration 036 to schema version 35.
	_, err = provider.DownTo(t.Context(), 35)
	require.NoError(t, err)

	// Assert the legacy session row remains readable after dropping the columns.
	var legacyID string
	require.NoError(
		t,
		writer.QueryRowContext(t.Context(), `SELECT id FROM sessions WHERE id = 'sf-legacy'`).Scan(&legacyID),
	)
	require.Equal(t, "sf-legacy", legacyID)
}

// TestUpdateSessionContextUsageRoundTrip verifies persisted usage updates leave turn state and history untouched.
func TestUpdateSessionContextUsageRoundTrip(t *testing.T) {
	t.Parallel()
	// Arrange a freshly reserved session and capture its initial revision, sequence, timestamps, and event count.
	db, writer := openStores(t)
	runs := runstore.New(db)
	repo := store.New(db, runs)
	queries := inspection.New(db.Reader)
	view := reserveSession(t, repo)

	type metadataSnapshot struct {
		revision   int64
		attemptID  int64
		lastSeq    int64
		updatedAt  int64
		lastTurnAt mo.Option[int64]
		eventCount int64
	}
	readMeta := func() metadataSnapshot {
		t.Helper()
		var snap metadataSnapshot
		err := writer.QueryRowContext(
			t.Context(),
			`SELECT execution_revision, attempt_id, last_event_seq, updated_at_ms, last_turn_at_ms,
			 (SELECT COUNT(*) FROM session_events WHERE session_id = sessions.id)
			 FROM sessions WHERE id = ?`,
			view.ID,
		).Scan(&snap.revision, &snap.attemptID, &snap.lastSeq, &snap.updatedAt, &snap.lastTurnAt, &snap.eventCount)
		require.NoError(t, err)
		return snap
	}
	before := readMeta()

	// Assert newly created sessions start with no context usage across all viewrow readers.
	require.True(t, view.ContextUsage.IsNone())
	record, found, err := queries.GetWebSession(t.Context(), view.ID)
	require.NoError(t, err)
	require.True(t, found)
	require.True(t, record.View.ContextUsage.IsNone())

	// Act by storing present, zero, overfull, and cleared snapshots in turn.
	cases := []struct {
		name  string
		usage mo.Option[execution.ContextUsage]
	}{
		{
			name: "present",
			usage: mo.Some(execution.ContextUsage{
				UsedTokens:  mo.Some(int64(42000)),
				LimitTokens: 100000,
			}),
		},
		{
			name: "zero",
			usage: mo.Some(execution.ContextUsage{
				UsedTokens:  mo.Some(int64(0)),
				LimitTokens: 100000,
			}),
		},
		{
			name: "overfull",
			usage: mo.Some(execution.ContextUsage{
				UsedTokens:  mo.Some(int64(105000)),
				LimitTokens: 100000,
			}),
		},
		{
			name:  "cleared",
			usage: mo.None[execution.ContextUsage](),
		},
	}

	for _, tc := range cases {
		require.NoError(t, repo.UpdateSessionContextUsage(t.Context(), view.ID, tc.usage), tc.name)

		// Assert all viewrow readers observe the persisted snapshot without advancing turn metadata or history.
		webRecord, webFound, webErr := queries.GetWebSession(t.Context(), view.ID)
		require.NoError(t, webErr, tc.name)
		require.True(t, webFound, tc.name)
		require.Equal(t, tc.usage, webRecord.View.ContextUsage, tc.name)

		owned, ownedErr := queries.ReadSessions(t.Context(), "orch-1", view.LocalID)
		require.NoError(t, ownedErr, tc.name)
		require.Len(t, owned, 1, tc.name)
		require.Equal(t, tc.usage, owned[0].ContextUsage, tc.name)

		recovered, recErr := repo.ReadRecovery(t.Context())
		require.NoError(t, recErr, tc.name)
		require.Len(t, recovered, 1, tc.name)
		require.Equal(t, tc.usage, recovered[0].View.ContextUsage, tc.name)

		require.Equal(t, before, readMeta(), tc.name)
	}
}
