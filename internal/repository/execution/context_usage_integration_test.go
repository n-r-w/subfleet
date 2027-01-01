//go:build integration

package execution_test

import (
	"os"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	store "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	dbstate "github.com/n-r-w/subfleet/internal/repository/sqlite"
	runstore "github.com/n-r-w/subfleet/internal/repository/workflow"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// TestSessionContextUsageMigrationPreservesRows checks upgrading from schema version 36 through latest and rollback.
func TestSessionContextUsageMigrationPreservesRows(t *testing.T) {
	t.Parallel()
	// Arrange a database at schema version 36 with an orchestrator carrying restored_at_ms and an existing session row.
	dir := t.TempDir()
	writer := openMigrationDB(t, dir)
	provider, err := goose.NewProvider(
		goose.DialectSQLite3, writer, os.DirFS("../sqlite/migrations"), goose.WithDisableGlobalRegistry(true),
	)
	require.NoError(t, err)
	_, err = provider.UpTo(t.Context(), 36)
	require.NoError(t, err)
	seedOrchestrator(t, writer, "orch-legacy", mo.None[string]())
	_, err = writer.ExecContext(
		t.Context(),
		`UPDATE orchestrators SET restored_at_ms = 2500 WHERE id = 'orch-legacy'`,
	)
	require.NoError(t, err)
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

	// Act by reopening through startup migrations to apply the session metrics migrations through latest.
	db, err := dbstate.New(t.Context(), dir)
	require.NoError(t, err)

	// Assert restored_at_ms and the pre-existing session row survive with NULL context and usage columns.
	requireAppliedMigrations(t, readHistory(t, writer))
	var restoredAt mo.Option[int64]
	require.NoError(
		t,
		db.Reader.QueryRowContext(
			t.Context(),
			`SELECT restored_at_ms FROM orchestrators WHERE id = 'orch-legacy'`,
		).Scan(&restoredAt),
	)
	require.Equal(t, mo.Some(int64(2500)), restoredAt)
	var used, limit, total, input, output, cached mo.Option[int64]
	var amount mo.Option[float64]
	var currency mo.Option[string]
	require.NoError(
		t,
		db.Reader.QueryRowContext(
			t.Context(),
			`SELECT context_used_tokens, context_limit_tokens,
			 usage_total_tokens, usage_input_tokens, usage_output_tokens, usage_cached_input_tokens,
			 usage_cost_amount, usage_cost_currency
			 FROM sessions WHERE id = 'sf-legacy'`,
		).Scan(&used, &limit, &total, &input, &output, &cached, &amount, &currency),
	)
	require.True(t, used.IsNone())
	require.True(t, limit.IsNone())
	require.True(t, total.IsNone())
	require.True(t, input.IsNone())
	require.True(t, output.IsNone())
	require.True(t, cached.IsNone())
	require.True(t, amount.IsNone())
	require.True(t, currency.IsNone())
	require.NoError(t, db.Close())

	// Act by rolling back session metrics migrations to schema version 36.
	_, err = provider.DownTo(t.Context(), 36)
	require.NoError(t, err)

	// Assert the legacy session and archive restore timestamp remain readable after dropping the columns.
	var legacyID string
	require.NoError(
		t,
		writer.QueryRowContext(t.Context(), `SELECT id FROM sessions WHERE id = 'sf-legacy'`).Scan(&legacyID),
	)
	require.Equal(t, "sf-legacy", legacyID)
	restoredAt = mo.None[int64]()
	require.NoError(
		t,
		writer.QueryRowContext(
			t.Context(),
			`SELECT restored_at_ms FROM orchestrators WHERE id = 'orch-legacy'`,
		).Scan(&restoredAt),
	)
	require.Equal(t, mo.Some(int64(2500)), restoredAt)
}

// TestSessionUsageMigrationPreservesManagedAndDelegatedRows checks upgrading from schema version 37 to latest.
func TestSessionUsageMigrationPreservesManagedAndDelegatedRows(t *testing.T) {
	t.Parallel()
	// Arrange a database at schema version 37 with both a managed conversation row and a delegated session row.
	dir := t.TempDir()
	writer := openMigrationDB(t, dir)
	provider, err := goose.NewProvider(
		goose.DialectSQLite3, writer, os.DirFS("../sqlite/migrations"), goose.WithDisableGlobalRegistry(true),
	)
	require.NoError(t, err)
	_, err = provider.UpTo(t.Context(), 37)
	require.NoError(t, err)
	seedOrchestrator(t, writer, "orch-legacy-usage", mo.None[string]())
	_, err = writer.ExecContext(
		t.Context(),
		`INSERT INTO managed_chats(orchestrator_id, configuration) VALUES('orch-legacy-usage', 'coding')`,
	)
	require.NoError(t, err)
	_, err = writer.ExecContext(
		t.Context(),
		`INSERT INTO managed_conversations(owner, settings, revision, attempt_id, status)
		 VALUES('orch-legacy-usage', '{}', 1, 0, 'ready')`,
	)
	require.NoError(t, err)
	_, err = writer.ExecContext(
		t.Context(),
		`INSERT INTO sessions(
		 id, orchestrator_id, local_session_id, agent, backend, driver, initiator,
		 cwd, physical_cwd, description, status, prompt_number, execution_revision, attempt_id,
		 last_event_seq, handler_id, installed_version, created_at_ms, updated_at_ms, last_activity_at_ms,
		 launch_settings_json, driver_launch_json
		) VALUES('sf-legacy-usage', 'orch-legacy-usage', 'sf-1', 'worker', 'pi', 'pi_rpc', 'agent',
		 '/tmp', '/tmp', 'legacy task', 'idle', 1, 1, 1, 1, '', '', 1000, 1000, 1000, '{}', '{}')`,
	)
	require.NoError(t, err)

	// Act by reopening through startup migrations to apply migration 038.
	db, err := dbstate.New(t.Context(), dir)
	require.NoError(t, err)

	// Assert both rows survive with all 6 usage columns set to NULL.
	requireAppliedMigrations(t, readHistory(t, writer))
	checkNullUsage := func(query string) {
		t.Helper()
		var total, input, output, cached mo.Option[int64]
		var amount mo.Option[float64]
		var currency mo.Option[string]
		require.NoError(
			t,
			db.Reader.QueryRowContext(t.Context(), query).Scan(&total, &input, &output, &cached, &amount, &currency),
		)
		require.True(t, total.IsNone())
		require.True(t, input.IsNone())
		require.True(t, output.IsNone())
		require.True(t, cached.IsNone())
		require.True(t, amount.IsNone())
		require.True(t, currency.IsNone())
	}
	checkNullUsage(
		`SELECT usage_total_tokens, usage_input_tokens, usage_output_tokens, usage_cached_input_tokens,
		 usage_cost_amount, usage_cost_currency FROM managed_conversations WHERE owner = 'orch-legacy-usage'`,
	)
	checkNullUsage(
		`SELECT usage_total_tokens, usage_input_tokens, usage_output_tokens, usage_cached_input_tokens,
		 usage_cost_amount, usage_cost_currency FROM sessions WHERE id = 'sf-legacy-usage'`,
	)
	require.NoError(t, db.Close())

	// Act by rolling back migration 038 to schema version 37.
	_, err = provider.DownTo(t.Context(), 37)
	require.NoError(t, err)

	// Assert both legacy rows remain readable after dropping the columns.
	var owner, sessionID string
	require.NoError(
		t,
		writer.QueryRowContext(
			t.Context(),
			`SELECT owner FROM managed_conversations WHERE owner = 'orch-legacy-usage'`,
		).Scan(&owner),
	)
	require.NoError(
		t,
		writer.QueryRowContext(t.Context(), `SELECT id FROM sessions WHERE id = 'sf-legacy-usage'`).Scan(&sessionID),
	)
	require.Equal(t, "orch-legacy-usage", owner)
	require.Equal(t, "sf-legacy-usage", sessionID)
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

	// Act by storing present, zero, partial, cost-only, and cleared snapshots in turn.
	cases := []struct {
		name         string
		contextUsage mo.Option[execution.ContextUsage]
		sessionUsage mo.Option[execution.SessionUsage]
	}{
		{
			name: "present full",
			contextUsage: mo.Some(execution.ContextUsage{
				UsedTokens:  mo.Some(int64(42000)),
				LimitTokens: 100000,
			}),
			sessionUsage: mo.Some(execution.SessionUsage{
				TotalTokens:       mo.Some(int64(50000)),
				InputTokens:       mo.Some(int64(40000)),
				OutputTokens:      mo.Some(int64(10000)),
				CachedInputTokens: mo.Some(int64(25000)),
				Cost: mo.Some(execution.SessionCost{
					Amount:   0.42,
					Currency: "USD",
				}),
			}),
		},
		{
			name: "zero tokens and zero cost",
			contextUsage: mo.Some(execution.ContextUsage{
				UsedTokens:  mo.Some(int64(0)),
				LimitTokens: 100000,
			}),
			sessionUsage: mo.Some(execution.SessionUsage{
				TotalTokens:       mo.Some(int64(0)),
				InputTokens:       mo.Some(int64(0)),
				OutputTokens:      mo.Some(int64(0)),
				CachedInputTokens: mo.Some(int64(0)),
				Cost: mo.Some(execution.SessionCost{
					Amount:   0,
					Currency: "USD",
				}),
			}),
		},
		{
			name: "cost only with non-USD unit",
			contextUsage: mo.Some(execution.ContextUsage{
				UsedTokens:  mo.Some(int64(105000)),
				LimitTokens: 100000,
			}),
			sessionUsage: mo.Some(execution.SessionUsage{
				TotalTokens:       mo.None[int64](),
				InputTokens:       mo.None[int64](),
				OutputTokens:      mo.None[int64](),
				CachedInputTokens: mo.None[int64](),
				Cost: mo.Some(execution.SessionCost{
					Amount:   2.5,
					Currency: "credits",
				}),
			}),
		},
		{
			name:         "cleared",
			contextUsage: mo.None[execution.ContextUsage](),
			sessionUsage: mo.None[execution.SessionUsage](),
		},
	}

	for _, tc := range cases {
		require.NoError(t, repo.UpdateSessionMetrics(t.Context(), view.ID, tc.contextUsage, tc.sessionUsage), tc.name)

		// Assert all viewrow readers observe the persisted snapshots without advancing turn metadata or history.
		webRecord, webFound, webErr := queries.GetWebSession(t.Context(), view.ID)
		require.NoError(t, webErr, tc.name)
		require.True(t, webFound, tc.name)
		require.Equal(t, tc.contextUsage, webRecord.View.ContextUsage, tc.name)
		require.Equal(t, tc.sessionUsage, webRecord.View.SessionUsage, tc.name)

		owned, ownedErr := queries.ReadSessions(t.Context(), "orch-1", view.LocalID)
		require.NoError(t, ownedErr, tc.name)
		require.Len(t, owned, 1, tc.name)
		require.Equal(t, tc.contextUsage, owned[0].ContextUsage, tc.name)
		require.Equal(t, tc.sessionUsage, owned[0].SessionUsage, tc.name)

		recovered, recErr := repo.ReadRecovery(t.Context())
		require.NoError(t, recErr, tc.name)
		require.Len(t, recovered, 1, tc.name)
		require.Equal(t, tc.contextUsage, recovered[0].View.ContextUsage, tc.name)
		require.Equal(t, tc.sessionUsage, recovered[0].View.SessionUsage, tc.name)

		require.Equal(t, before, readMeta(), tc.name)
	}
}

// TestManagedSessionUsageRoundTrip verifies managed_conversations persists zero vs NULL usage across viewrow.Controls.
func TestManagedSessionUsageRoundTrip(t *testing.T) {
	t.Parallel()
	// Arrange a clean database and a reserved managed chat conversation.
	db, err := dbstate.New(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	runs := runstore.New(db)
	repo := store.New(db, runs)
	queries := inspection.New(db.Reader)
	receipt, err := repo.ReserveChat(t.Context(), chat.Intent{
		ID:     "op-create-usage",
		Kind:   chat.Create,
		Target: "",
		Digest: "d-create",
	}, executionuc.Reservation{
		Configuration: "coding",
		Origin: delegation.Origin{
			Initiator:    "user",
			CWD:          "/tmp/proj",
			PhysicalCWD:  "/tmp/proj",
			GitCommonDir: mo.None[string](),
		},
		Project: workspace.Project{
			MemoryExcluded: false,
			Key:            "/tmp/proj",
			DisplayName:    mo.None[string](),
			Name:           "proj",
			RootPath:       "/tmp/proj",
			GitCommonDir:   mo.None[string](),
			Explicit:       true,
			SetupScript:    mo.None[string](),
			CreatedAtMs:    1000,
			UpdatedAtMs:    1000,
		},
		WorktreeID: mo.None[string](),
		Settings:   executionuc.ManagedSettings{},
		Run:        mo.None[workflow.Run](),
	}, "verifier")
	require.NoError(t, err)

	readTaskChat := func() chat.State {
		t.Helper()
		var state chat.State
		readErr := queries.WithReadSnapshot(t.Context(), func(snap webmonitor.SessionReadSnapshot) error {
			record, found, taskErr := snap.ReadTask(t.Context(), webmonitor.TaskRead{
				ID:     receipt.Receipt.TaskID,
				Faults: nil,
			})
			require.True(t, found)
			state = record.Task.Chat.MustGet()
			return taskErr
		})
		require.NoError(t, readErr)
		return state
	}
	readExecChat := func() chat.State {
		t.Helper()
		var state chat.State
		_, readErr := repo.ChangeChat(
			t.Context(),
			receipt.Receipt.TaskID,
			mo.None[chat.Intent](),
			mo.None[string](),
			func(r executionuc.ManagedRecord) (executionuc.ManagedChange, error) {
				state = r.State
				return executionuc.ManagedChange{}, nil
			},
		)
		require.NoError(t, readErr)
		return state
	}

	// Assert initial managed chat starts with no SessionUsage across both execution and inspection viewrow.Controls reads.
	require.True(t, readExecChat().SessionUsage.IsNone())
	require.True(t, readTaskChat().SessionUsage.IsNone())

	// Act by committing zero-valued and partial cumulative usage snapshots onto managed_conversations.
	for _, want := range []mo.Option[execution.SessionUsage]{
		mo.Some(execution.SessionUsage{
			TotalTokens:       mo.Some(int64(0)),
			InputTokens:       mo.Some(int64(0)),
			OutputTokens:      mo.None[int64](),
			CachedInputTokens: mo.None[int64](),
			Cost: mo.Some(execution.SessionCost{
				Amount:   0,
				Currency: "USD",
			}),
		}),
		mo.Some(execution.SessionUsage{
			TotalTokens:       mo.Some(int64(1800)),
			InputTokens:       mo.Some(int64(1400)),
			OutputTokens:      mo.Some(int64(400)),
			CachedInputTokens: mo.Some(int64(700)),
			Cost:              mo.None[execution.SessionCost](),
		}),
	} {
		_, changeErr := repo.ChangeChat(
			t.Context(),
			receipt.Receipt.TaskID,
			mo.None[chat.Intent](),
			mo.None[string](),
			func(r executionuc.ManagedRecord) (executionuc.ManagedChange, error) {
				r.State.SessionUsage = want
				var c executionuc.ManagedChange
				c.Record = r
				return c, nil
			},
		)
		require.NoError(t, changeErr)

		// Assert both execution readChat and inspection ReadTask (via viewrow.Controls) restore exact zero vs NULL fields.
		require.Equal(t, want, readExecChat().SessionUsage)
		require.Equal(t, want, readTaskChat().SessionUsage)
	}
}
