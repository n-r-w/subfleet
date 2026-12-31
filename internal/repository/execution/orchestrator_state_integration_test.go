//go:build integration

package execution_test

import (
	"database/sql"
	"os"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	store "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	dbstate "github.com/n-r-w/subfleet/internal/repository/sqlite"
	workflowrepo "github.com/n-r-w/subfleet/internal/repository/workflow"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// TestOrchestratorStateMigrationRoundTrip verifies schema upgrade and rollback preserve existing chats and sessions.
func TestOrchestratorStateMigrationRoundTrip(t *testing.T) {
	t.Parallel()

	// Arrange a database migrated through version 38 with an existing managed chat and delegated session.
	dir := t.TempDir()
	writer := openMigrationDB(t, dir)
	provider, err := goose.NewProvider(
		goose.DialectSQLite3, writer, os.DirFS("../sqlite/migrations"), goose.WithDisableGlobalRegistry(true),
	)
	require.NoError(t, err)
	_, err = provider.UpTo(t.Context(), 38)
	require.NoError(t, err)
	seedOrchestrator(t, writer, "orch-legacy-launch", mo.None[string]())
	_, err = writer.ExecContext(
		t.Context(),
		`UPDATE orchestrators SET physical_cwd = '/tmp', managed_epoch = 1 WHERE id = 'orch-legacy-launch'`,
	)
	require.NoError(t, err)
	const legacyControls = `{"LastID":3,"QueueRevision":2,"Paused":true,"SettingsRevision":4,"UsedRevision":4,` +
		`"Desired":{"Model":"gpt-5.4","Thinking":"high"},` +
		`"Capabilities":{"Revision":2,"Effective":{"Model":"gpt-5.4","Thinking":"high"},` +
		`"Models":[{"Name":"gpt-5.4","Thinking":["low","high"]}]}}`
	_, err = writer.ExecContext(
		t.Context(),
		`INSERT INTO managed_chats(orchestrator_id, configuration, controls) VALUES('orch-legacy-launch', 'codex', ?)`,
		legacyControls,
	)
	require.NoError(t, err)
	_, err = writer.ExecContext(
		t.Context(),
		`INSERT INTO managed_conversations(owner, settings, revision, attempt_id, status)
		 VALUES('orch-legacy-launch', '{}', 1, 0, 'ready')`,
	)
	require.NoError(t, err)
	_, err = writer.ExecContext(
		t.Context(),
		`INSERT INTO sessions(
		 id, orchestrator_id, local_session_id, agent, backend, driver, initiator,
		 cwd, physical_cwd, description, status, prompt_number, execution_revision, attempt_id,
		 last_event_seq, handler_id, installed_version, created_at_ms, updated_at_ms, last_activity_at_ms,
		 launch_settings_json, driver_launch_json
		) VALUES('sf-legacy-launch', 'orch-legacy-launch', 'sf-1', 'worker', 'codex', 'codex_app_server', 'agent',
		 '/tmp', '/tmp', 'legacy session', 'idle', 1, 1, 1, 1, '', '', 1000, 1000, 1000, '{}', '{}')`,
	)
	require.NoError(t, err)

	// Act by reopening through startup migrations to apply the orchestrator state schema.
	db, err := dbstate.New(t.Context(), dir)
	require.NoError(t, err)

	// Assert existing rows, delegated session, and legacy controls survive while on migration 039.
	requireAppliedMigrations(t, readHistory(t, writer))
	var launchFailed bool
	require.NoError(
		t,
		db.Reader.QueryRowContext(
			t.Context(),
			`SELECT launch_failed FROM managed_conversations WHERE owner = 'orch-legacy-launch'`,
		).Scan(&launchFailed),
	)
	require.False(t, launchFailed)
	var sessionStatus string
	require.NoError(
		t,
		db.Reader.QueryRowContext(
			t.Context(),
			`SELECT status FROM sessions WHERE id = 'sf-legacy-launch'`,
		).Scan(&sessionStatus),
	)
	require.Equal(t, "idle", sessionStatus)
	repo := store.New(db, workflowrepo.New(db))
	var migratedRec executionuc.ManagedRecord
	_, _, err = repo.ChangeChat(
		t.Context(),
		"orch-legacy-launch",
		mo.None[chat.Intent](),
		mo.None[string](),
		func(r executionuc.ManagedRecord) (executionuc.ManagedChange, error) {
			migratedRec = r
			return executionuc.ManagedChange{}, nil
		},
	)
	require.NoError(t, err)
	require.True(t, migratedRec.State.Controls.Paused)
	require.EqualValues(t, 4, migratedRec.State.Controls.SettingsRevision)
	require.Equal(t, mo.Some(chat.Selection{
		Model:    "gpt-5.4",
		Thinking: "high",
	}), migratedRec.State.Controls.Desired)
	require.Equal(t, mo.Some(chat.Selection{
		Model:    "gpt-5.4",
		Thinking: "high",
	}), migratedRec.State.Controls.Capabilities.Effective)
	require.False(t, migratedRec.State.Controls.Capabilities.Provisional)
	require.False(t, migratedRec.State.Controls.Capabilities.ImageKnown)
	require.True(t, migratedRec.State.Controls.Hold.IsNone())
	var tableName string
	require.NoError(
		t,
		db.Reader.QueryRowContext(
			t.Context(),
			`SELECT name FROM sqlite_master WHERE type='table' AND name='managed_orchestrator_state'`,
		).Scan(&tableName),
	)
	require.Equal(t, "managed_orchestrator_state", tableName)
	require.NoError(t, db.Close())

	// Act by rolling back to schema version 38.
	_, err = provider.DownTo(t.Context(), 38)
	require.NoError(t, err)

	// Assert legacy rows remain readable and managed_orchestrator_state was dropped.
	var owner, sessionID string
	require.NoError(
		t,
		writer.QueryRowContext(
			t.Context(),
			`SELECT owner FROM managed_conversations WHERE owner = 'orch-legacy-launch'`,
		).Scan(&owner),
	)
	require.NoError(
		t,
		writer.QueryRowContext(
			t.Context(),
			`SELECT id FROM sessions WHERE id = 'sf-legacy-launch'`,
		).Scan(&sessionID),
	)
	require.Equal(t, "orch-legacy-launch", owner)
	require.Equal(t, "sf-legacy-launch", sessionID)
	var count int
	require.NoError(
		t,
		writer.QueryRowContext(
			t.Context(),
			`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='managed_orchestrator_state'`,
		).Scan(&count),
	)
	require.Zero(t, count)
}

// TestOrchestratorStateReconcileAndCatalogSave verifies reload reconciliation, backend invalidation, and image merging.
func TestOrchestratorStateReconcileAndCatalogSave(t *testing.T) {
	t.Parallel()

	// Arrange a fresh SQLite repository with two configured orchestrators.
	db, err := dbstate.New(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	repo := store.New(db, workflowrepo.New(db))
	codexBinding := chat.BackendBindingKey("codex", string(driver.CodexAppServer), "", "codex")
	agBinding := chat.BackendBindingKey("agy", string(driver.ACP), "antigravity", "agy")

	// Act by reconciling initial targets and persisting a live catalog with image limits.
	require.NoError(t, repo.ReconcileOrchestrators(t.Context(), []executionuc.OrchestratorTarget{
		{
			Configuration:  "assistant",
			BackendBinding: codexBinding,
			StaticSelection: chat.Selection{
				Model:    "gpt-5.4",
				Thinking: "high",
			},
		},
		{
			Configuration:  "removed",
			BackendBinding: agBinding,
			StaticSelection: chat.Selection{
				Model:    "",
				Thinking: "",
			},
		},
	}))
	liveCatalog := chat.CatalogSnapshot{
		Models: []chat.Model{
			{Name: "gpt-5.4", Thinking: []string{"medium", "high"}, ModelOnly: false},
			{Name: "gpt-5.4-mini", Thinking: []string{"low", "medium"}, ModelOnly: false},
		},
		Images: map[string]chat.ImageLimits{
			"gpt-5.4": {
				Supported:     true,
				MaxPerMessage: mo.Some(int32(4)),
				MaxPerRequest: mo.None[int32](),
			},
			"gpt-5.4-mini": {
				Supported:     false,
				MaxPerMessage: mo.None[int32](),
				MaxPerRequest: mo.None[int32](),
			},
		},
		ImageKnown: true,
	}
	require.NoError(t, repo.SaveOrchestratorCatalog(t.Context(), executionuc.OrchestratorCatalogUpdate{
		Configuration:  "assistant",
		BackendBinding: codexBinding,
		Catalog:        liveCatalog,
		ObservedAtMS:   2000,
	}))

	// Act by attempting an older timestamp write, an empty-model write, and a mismatched-binding write.
	require.NoError(t, repo.SaveOrchestratorCatalog(t.Context(), executionuc.OrchestratorCatalogUpdate{
		Configuration:  "assistant",
		BackendBinding: codexBinding,
		Catalog: chat.CatalogSnapshot{
			Models:     []chat.Model{{Name: "stale", Thinking: nil, ModelOnly: true}},
			Images:     nil,
			ImageKnown: true,
		},
		ObservedAtMS: 1000,
	}))
	require.NoError(t, repo.SaveOrchestratorCatalog(t.Context(), executionuc.OrchestratorCatalogUpdate{
		Configuration:  "assistant",
		BackendBinding: codexBinding,
		Catalog: chat.CatalogSnapshot{
			Models:     nil,
			Images:     nil,
			ImageKnown: false,
		},
		ObservedAtMS: 3000,
	}))
	require.NoError(t, repo.SaveOrchestratorCatalog(t.Context(), executionuc.OrchestratorCatalogUpdate{
		Configuration:  "assistant",
		BackendBinding: agBinding,
		Catalog: chat.CatalogSnapshot{
			Models:     []chat.Model{{Name: "wrong-backend", Thinking: nil, ModelOnly: true}},
			Images:     nil,
			ImageKnown: true,
		},
		ObservedAtMS: 3000,
	}))

	// Assert the original live catalog and timestamp remain intact.
	row, found, err := repo.ReadOrchestratorState(t.Context(), "assistant")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, mo.Some(int64(2000)), row.CatalogUpdatedAtMS)
	require.Equal(t, liveCatalog, row.Catalog)

	// Act by saving an ImageKnown=false probe that keeps gpt-5.4, drops gpt-5.4-mini, and adds gpt-new.
	require.NoError(t, repo.SaveOrchestratorCatalog(t.Context(), executionuc.OrchestratorCatalogUpdate{
		Configuration:  "assistant",
		BackendBinding: codexBinding,
		Catalog: chat.CatalogSnapshot{
			Models: []chat.Model{
				{Name: "gpt-5.4", Thinking: []string{"medium", "high"}, ModelOnly: false},
				{Name: "gpt-new", Thinking: nil, ModelOnly: true},
			},
			Images:     nil,
			ImageKnown: false,
		},
		ObservedAtMS: 4000,
	}))

	// Assert previously live-observed image limits for gpt-5.4 survive while gpt-new stays unobserved.
	row, found, err = repo.ReadOrchestratorState(t.Context(), "assistant")
	require.NoError(t, err)
	require.True(t, found)
	require.False(t, row.Catalog.ImageKnown)
	require.Equal(t, mo.Some(int64(4000)), row.CatalogUpdatedAtMS)
	require.Equal(t, map[string]chat.ImageLimits{
		"gpt-5.4": {
			Supported:     true,
			MaxPerMessage: mo.Some(int32(4)),
			MaxPerRequest: mo.None[int32](),
		},
	}, row.Catalog.Images)

	// Act by writing a remembered default, then reloading with an edited static baseline and removing "removed".
	require.NoError(t, db.Transact(t.Context(), func(tx *sql.Tx) error {
		const query = `UPDATE managed_orchestrator_state
 SET default_model='gpt-5.4', default_thinking='medium' WHERE configuration='assistant'`
		_, execErr := tx.ExecContext(t.Context(), query)
		return execErr
	}))
	require.NoError(t, repo.ReconcileOrchestrators(t.Context(), []executionuc.OrchestratorTarget{
		{
			Configuration:  "assistant",
			BackendBinding: codexBinding,
			StaticSelection: chat.Selection{
				Model:    "gpt-5.4",
				Thinking: "medium",
			},
		},
	}))

	// Assert static edit resets remembered default while preserving the compatible catalog, and deletes removed rows.
	states, err := repo.ReadOrchestratorStates(t.Context())
	require.NoError(t, err)
	require.Len(t, states, 1)
	require.Equal(t, "assistant", states[0].Configuration)
	require.True(t, states[0].DefaultSelection.IsNone())
	require.Equal(t, chat.Selection{
		Model:    "gpt-5.4",
		Thinking: "medium",
	}, states[0].StaticSelection)
	require.Len(t, states[0].Catalog.Models, 2)

	// Act by reassigning assistant to a different backend binding.
	require.NoError(t, repo.ReconcileOrchestrators(t.Context(), []executionuc.OrchestratorTarget{
		{
			Configuration:  "assistant",
			BackendBinding: agBinding,
			StaticSelection: chat.Selection{
				Model:    "",
				Thinking: "",
			},
		},
	}))

	// Assert backend reassignment clears both cached catalog and timestamp immediately.
	row, found, err = repo.ReadOrchestratorState(t.Context(), "assistant")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, agBinding, row.BackendBinding)
	require.Empty(t, row.Catalog.Models)
	require.True(t, row.CatalogUpdatedAtMS.IsNone())
	require.True(t, row.DefaultSelection.IsNone())
}

// TestOrchestratorStatePreservesKnownTextOnlyModels verifies stateless probes keep known text-only models rejected.
func TestOrchestratorStatePreservesKnownTextOnlyModels(t *testing.T) {
	t.Parallel()

	// Arrange a reconciled ACP orchestrator whose live observation reported text-only models with empty Images map.
	db, err := dbstate.New(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	repo := store.New(db, workflowrepo.New(db))
	agBinding := chat.BackendBindingKey("agy", string(driver.ACP), "antigravity", "agy")
	require.NoError(t, repo.ReconcileOrchestrators(t.Context(), []executionuc.OrchestratorTarget{
		{
			Configuration:  "antigravity",
			BackendBinding: agBinding,
			StaticSelection: chat.Selection{
				Model:    "text-only",
				Thinking: "",
			},
		},
	}))
	require.NoError(t, repo.SaveOrchestratorCatalog(t.Context(), executionuc.OrchestratorCatalogUpdate{
		Configuration:  "antigravity",
		BackendBinding: agBinding,
		Catalog: chat.CatalogSnapshot{
			Models: []chat.Model{
				{Name: "text-only", Thinking: nil, ModelOnly: true},
				{Name: "dropped-model", Thinking: nil, ModelOnly: true},
			},
			Images:     nil,
			ImageKnown: true,
		},
		ObservedAtMS: 1000,
	}))

	// Act by saving an ImageKnown=false stateless refresh that retains text-only and introduces brand-new.
	require.NoError(t, repo.SaveOrchestratorCatalog(t.Context(), executionuc.OrchestratorCatalogUpdate{
		Configuration:  "antigravity",
		BackendBinding: agBinding,
		Catalog: chat.CatalogSnapshot{
			Models: []chat.Model{
				{Name: "text-only", Thinking: nil, ModelOnly: true},
				{Name: "brand-new", Thinking: nil, ModelOnly: true},
			},
			Images:     nil,
			ImageKnown: false,
		},
		ObservedAtMS: 2000,
	}))

	// Assert retained text-only keeps explicit Supported=false while brand-new stays unobserved for provisional upload.
	row, found, err := repo.ReadOrchestratorState(t.Context(), "antigravity")
	require.NoError(t, err)
	require.True(t, found)
	require.False(t, row.Catalog.ImageKnown)
	require.Equal(t, map[string]chat.ImageLimits{
		"text-only": {
			Supported:     false,
			MaxPerMessage: mo.None[int32](),
			MaxPerRequest: mo.None[int32](),
		},
	}, row.Catalog.Images)

	var starting chat.State
	starting.Status = chat.Starting
	starting.Controls.Capabilities = chat.Capabilities{
		Images:          row.Catalog.Images,
		SteerImages:     false,
		Revision:        0,
		Effective:       mo.None[chat.Selection](),
		Models:          row.Catalog.Models,
		Commands:        nil,
		CommandsPending: false,
		Steer:           false,
		Compact:         false,
		Provisional:     true,
		ImageKnown:      row.Catalog.ImageKnown,
	}
	starting.Controls.Desired = mo.Some(chat.Selection{
		Model:    "text-only",
		Thinking: "",
	})
	require.False(t, starting.ImageBudget(false).Supported)
	starting.Controls.Desired = mo.Some(chat.Selection{
		Model:    "brand-new",
		Thinking: "",
	})
	require.True(t, starting.ImageBudget(false).Supported)

	// Act by running a second consecutive unknown-image stateless refresh.
	require.NoError(t, repo.SaveOrchestratorCatalog(t.Context(), executionuc.OrchestratorCatalogUpdate{
		Configuration:  "antigravity",
		BackendBinding: agBinding,
		Catalog: chat.CatalogSnapshot{
			Models: []chat.Model{
				{Name: "text-only", Thinking: nil, ModelOnly: true},
				{Name: "brand-new", Thinking: nil, ModelOnly: true},
			},
			Images:     nil,
			ImageKnown: false,
		},
		ObservedAtMS: 3000,
	}))

	// Assert explicit negative knowledge persists across repeated stateless refreshes without marking brand-new false.
	row, found, err = repo.ReadOrchestratorState(t.Context(), "antigravity")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, map[string]chat.ImageLimits{
		"text-only": {
			Supported:     false,
			MaxPerMessage: mo.None[int32](),
			MaxPerRequest: mo.None[int32](),
		},
	}, row.Catalog.Images)
}

// TestManagedChatSeedingHoldAndInspectionHydration verifies ReserveChat seeding and ReadTask hydration.
func TestManagedChatSeedingHoldAndInspectionHydration(t *testing.T) {
	t.Parallel()

	// Arrange a repository with a reconciled orchestrator and cached catalog.
	db, err := dbstate.New(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	repo := store.New(db, workflowrepo.New(db))
	queries := inspection.New(db.Reader)
	backend := config.Backend{
		Driver:    driver.CodexAppServer,
		Profile:   "",
		Bin:       "codex",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	}
	settings := executionuc.ManagedSettings{
		Choice: config.ManagedOrchestrator{
			Backend:        "codex",
			Model:          "gpt-5.4",
			Thinking:       "high",
			Instructions:   "",
			Tools:          mo.None[[]string](),
			ExcludeTools:   mo.None[[]string](),
			MaxWaitSeconds: mo.None[int](),
		},
		Backend:        backend,
		ServerSettings: nil,
		IdleTTLSeconds: 60,
		ManagedAgent:   "",
		LaunchOverride: mo.Some(chat.Selection{
			Model:    "gpt-5.4-mini",
			Thinking: "medium",
		}),
	}
	binding := settings.BackendBinding()
	require.NoError(t, repo.ReconcileOrchestrators(t.Context(), []executionuc.OrchestratorTarget{
		{
			Configuration:  "codex",
			BackendBinding: binding,
			StaticSelection: chat.Selection{
				Model:    "gpt-5.4",
				Thinking: "high",
			},
		},
	}))
	cachedCatalog := chat.CatalogSnapshot{
		Models: []chat.Model{
			{Name: "gpt-5.4", Thinking: []string{"high"}, ModelOnly: false},
			{Name: "gpt-5.4-mini", Thinking: []string{"medium"}, ModelOnly: false},
		},
		Images: map[string]chat.ImageLimits{
			"gpt-5.4-mini": {Supported: true, MaxPerMessage: mo.None[int32](), MaxPerRequest: mo.None[int32]()},
		},
		ImageKnown: true,
	}
	require.NoError(t, repo.SaveOrchestratorCatalog(t.Context(), executionuc.OrchestratorCatalogUpdate{
		Configuration:  "codex",
		BackendBinding: binding,
		Catalog:        cachedCatalog,
		ObservedAtMS:   1500,
	}))

	// Act by reserving a new chat with LaunchOverride.
	receipt := reserveTestCodexChat(t, repo, "op-create", "digest-1", settings)

	// Assert ReserveChat seeded provisional capabilities, Desired, and remembered default atomically.
	orchRow, found, err := repo.ReadOrchestratorState(t.Context(), "codex")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, mo.Some(chat.Selection{
		Model:    "gpt-5.4-mini",
		Thinking: "medium",
	}), orchRow.DefaultSelection)

	var loaded executionuc.ManagedRecord
	_, _, err = repo.ChangeChat(
		t.Context(),
		receipt.TaskID,
		mo.None[chat.Intent](),
		mo.None[string](),
		func(r executionuc.ManagedRecord) (executionuc.ManagedChange, error) {
			loaded = r
			return executionuc.ManagedChange{}, nil
		},
	)
	require.NoError(t, err)
	require.Equal(t, "codex", loaded.Configuration)
	require.Equal(t, mo.Some(chat.Selection{
		Model:    "gpt-5.4",
		Thinking: "high",
	}), loaded.State.ConfiguredSelection)
	require.True(t, loaded.State.Controls.Capabilities.Provisional)
	require.Len(t, loaded.State.Controls.Capabilities.Models, 2)
	require.Equal(t, mo.Some(chat.Selection{
		Model:    "gpt-5.4-mini",
		Thinking: "medium",
	}), loaded.State.Controls.Desired)
	require.EqualValues(t, 1, loaded.State.Controls.SettingsRevision)

	// Act by creating a Preparing attempt, then marking it returned and persisting launch_failed=true.
	_, _, err = repo.ChangeChat(
		t.Context(),
		receipt.TaskID,
		mo.Some(chat.Intent{
			ID:     "op-send",
			Kind:   chat.Send,
			Target: receipt.TaskID,
			Digest: "digest-send",
		}),
		mo.None[string](),
		func(r executionuc.ManagedRecord) (executionuc.ManagedChange, error) {
			msg := r.State.NewMessage("hello", nil)
			r.State.Version.AttemptID++
			r.State.Delivery = execution.Preparing
			r.Messages = []chat.Message{msg}
			return writerChange(r), nil
		},
	)
	require.NoError(t, err)
	_, _, err = repo.ChangeChat(
		t.Context(),
		receipt.TaskID,
		mo.None[chat.Intent](),
		mo.None[string](),
		func(r executionuc.ManagedRecord) (executionuc.ManagedChange, error) {
			r.State.Status = chat.Ready
			r.State.Delivery = ""
			r.State.Outcome = mo.None[execution.Outcome]()
			r.State.ClosedToCorrections = true
			r.State.LaunchFailed = true
			restored := r.State.Hold(r.Messages)
			r.State.Controls.Hold = mo.Some(chat.HoldNotice{
				Kind:   chat.HoldSelection,
				Reason: "model unavailable",
				Selection: mo.Some(chat.Selection{
					Model:    "gpt-5.4-mini",
					Thinking: "medium",
				}),
				ItemID: restored[0].ID,
			})
			c := writerChange(r)
			c.FinishOpen = chat.Done
			c.FinishInput = chat.Done
			c.Restored = restored
			c.ReturnedAttempt = true
			return c, nil
		},
	)
	require.NoError(t, err)

	// Assert inspection ReadTask and ReadReceipt normalize 'returned' and hydrate detail fields.
	var taskRec webmonitor.TaskRecord
	require.NoError(t, queries.WithReadSnapshot(t.Context(), func(read webmonitor.SessionReadSnapshot) error {
		var ok bool
		var readErr error
		taskRec, ok, readErr = read.ReadTask(t.Context(), webmonitor.TaskRead{
			ID:     receipt.TaskID,
			Faults: nil,
		})
		require.True(t, ok)
		return readErr
	}))
	state := taskRec.Task.Chat.MustGet()
	require.Empty(t, state.Delivery)
	require.True(t, state.Outcome.IsNone())
	require.True(t, state.LaunchFailed)
	require.Equal(t, mo.Some(chat.Selection{
		Model:    "gpt-5.4",
		Thinking: "high",
	}), state.ConfiguredSelection)
	require.True(t, state.Controls.Hold.IsSome())
	require.True(t, taskRec.Backend.IsSome())
	gotBackend := taskRec.Backend.MustGet()
	require.Equal(t, backend.Driver, gotBackend.Driver)
	require.Equal(t, backend.Bin, gotBackend.Bin)
	require.Equal(t, backend.Profile, gotBackend.Profile)

	_, sendReceipt, err := queries.ReadReceipt(t.Context(), "op-send")
	require.NoError(t, err)
	require.Equal(t, chat.Done, sendReceipt.Disposition)
	require.Empty(t, sendReceipt.Delivery)
}

// TestManagedChatRebindOverlaysCachedCatalog verifies ChangeChat overlays matching cached catalogs on rebind
// and falls back to prior capabilities on backend binding mismatch or missing cache.
func TestManagedChatRebindOverlaysCachedCatalog(t *testing.T) {
	t.Parallel()

	// Arrange a reserved chat whose orchestrator initially holds an older cached catalog.
	db, err := dbstate.New(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	repo := store.New(db, workflowrepo.New(db))
	backend := config.Backend{
		Driver:    driver.CodexAppServer,
		Profile:   "",
		Bin:       "codex",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	}
	settings := executionuc.ManagedSettings{
		Choice: config.ManagedOrchestrator{
			Backend:        "codex",
			Model:          "gpt-5.4",
			Thinking:       "high",
			Instructions:   "",
			Tools:          mo.None[[]string](),
			ExcludeTools:   mo.None[[]string](),
			MaxWaitSeconds: mo.None[int](),
		},
		Backend:        backend,
		ServerSettings: nil,
		IdleTTLSeconds: 60,
		ManagedAgent:   "",
		LaunchOverride: mo.None[chat.Selection](),
	}
	binding := settings.BackendBinding()
	require.NoError(t, repo.ReconcileOrchestrators(t.Context(), []executionuc.OrchestratorTarget{
		{
			Configuration:  "codex",
			BackendBinding: binding,
			StaticSelection: chat.Selection{
				Model:    "gpt-5.4",
				Thinking: "high",
			},
		},
	}))
	initialCatalog := chat.CatalogSnapshot{
		Models: []chat.Model{
			{Name: "gpt-5.4", Thinking: []string{"high"}, ModelOnly: false},
		},
		Images: map[string]chat.ImageLimits{
			"gpt-5.4": {Supported: true, MaxPerMessage: mo.Some[int32](2), MaxPerRequest: mo.None[int32]()},
		},
		ImageKnown: true,
	}
	require.NoError(t, repo.SaveOrchestratorCatalog(t.Context(), executionuc.OrchestratorCatalogUpdate{
		Configuration:  "codex",
		BackendBinding: binding,
		Catalog:        initialCatalog,
		ObservedAtMS:   1000,
	}))
	receipt := reserveTestCodexChat(t, repo, "op-rebind-create", "digest-rebind-create", settings)

	// Act by updating the shared orchestrator catalog and rebinding the chat via ChangeChat.
	newerCatalog := chat.CatalogSnapshot{
		Models: []chat.Model{
			{Name: "gpt-5.4", Thinking: []string{"low", "high"}, ModelOnly: false},
			{Name: "gpt-5.5", Thinking: []string{"medium"}, ModelOnly: false},
		},
		Images: map[string]chat.ImageLimits{
			"gpt-5.5": {Supported: true, MaxPerMessage: mo.Some[int32](5), MaxPerRequest: mo.None[int32]()},
		},
		ImageKnown: true,
	}
	require.NoError(t, repo.SaveOrchestratorCatalog(t.Context(), executionuc.OrchestratorCatalogUpdate{
		Configuration:  "codex",
		BackendBinding: binding,
		Catalog:        newerCatalog,
		ObservedAtMS:   2000,
	}))
	_, _, err = repo.ChangeChat(
		t.Context(),
		receipt.TaskID,
		mo.None[chat.Intent](),
		mo.None[string](),
		func(r executionuc.ManagedRecord) (executionuc.ManagedChange, error) {
			r.State.Status = chat.Starting
			r.State.Controls.Capabilities = chat.Capabilities{
				Images:          r.State.Controls.Capabilities.Images,
				SteerImages:     false,
				Revision:        0,
				Effective:       mo.None[chat.Selection](),
				Models:          r.State.Controls.Capabilities.Models,
				Commands:        nil,
				CommandsPending: false,
				Steer:           false,
				Compact:         false,
				Provisional:     true,
				ImageKnown:      r.State.Controls.Capabilities.ImageKnown,
			}
			c := writerChange(r)
			c.Bind = "verifier-2"
			return c, nil
		},
	)
	require.NoError(t, err)

	// Assert the rebind persisted the newer cached catalog onto provisional capabilities.
	var afterMatch executionuc.ManagedRecord
	_, _, err = repo.ChangeChat(
		t.Context(),
		receipt.TaskID,
		mo.None[chat.Intent](),
		mo.None[string](),
		func(r executionuc.ManagedRecord) (executionuc.ManagedChange, error) {
			afterMatch = r
			return executionuc.ManagedChange{}, nil
		},
	)
	require.NoError(t, err)
	require.True(t, afterMatch.State.Controls.Capabilities.Provisional)
	require.Zero(t, afterMatch.State.Controls.Capabilities.Revision)
	require.Equal(t, newerCatalog.Models, afterMatch.State.Controls.Capabilities.Models)
	require.Equal(t, newerCatalog.Images, afterMatch.State.Controls.Capabilities.Images)
	require.True(t, afterMatch.State.Controls.Capabilities.ImageKnown)

	// Act by reconciling the orchestrator to a different backend binding with a distinct catalog, then rebinding again.
	otherBinding := chat.BackendBindingKey("other", string(driver.CodexAppServer), "", "codex-alt")
	require.NoError(t, repo.ReconcileOrchestrators(t.Context(), []executionuc.OrchestratorTarget{
		{
			Configuration:  "codex",
			BackendBinding: otherBinding,
			StaticSelection: chat.Selection{
				Model:    "alt-model",
				Thinking: "",
			},
		},
	}))
	require.NoError(t, repo.SaveOrchestratorCatalog(t.Context(), executionuc.OrchestratorCatalogUpdate{
		Configuration:  "codex",
		BackendBinding: otherBinding,
		Catalog: chat.CatalogSnapshot{
			Models:     []chat.Model{{Name: "alt-model", Thinking: nil, ModelOnly: true}},
			Images:     nil,
			ImageKnown: false,
		},
		ObservedAtMS: 3000,
	}))
	_, _, err = repo.ChangeChat(
		t.Context(),
		receipt.TaskID,
		mo.None[chat.Intent](),
		mo.None[string](),
		func(r executionuc.ManagedRecord) (executionuc.ManagedChange, error) {
			c := writerChange(r)
			c.Bind = "verifier-3"
			return c, nil
		},
	)
	require.NoError(t, err)

	// Assert binding mismatch kept the chat's prior fallback inventory instead of overlaying the mismatched catalog.
	var afterMismatch executionuc.ManagedRecord
	_, _, err = repo.ChangeChat(
		t.Context(),
		receipt.TaskID,
		mo.None[chat.Intent](),
		mo.None[string](),
		func(r executionuc.ManagedRecord) (executionuc.ManagedChange, error) {
			afterMismatch = r
			return executionuc.ManagedChange{}, nil
		},
	)
	require.NoError(t, err)
	require.True(t, afterMismatch.State.Controls.Capabilities.Provisional)
	require.Zero(t, afterMismatch.State.Controls.Capabilities.Revision)
	require.Equal(t, newerCatalog.Models, afterMismatch.State.Controls.Capabilities.Models)
	require.Equal(t, newerCatalog.Images, afterMismatch.State.Controls.Capabilities.Images)
	require.True(t, afterMismatch.State.Controls.Capabilities.ImageKnown)

	// Act by removing the cached orchestrator state row and rebinding once more.
	require.NoError(t, repo.ReconcileOrchestrators(t.Context(), nil))
	_, _, err = repo.ChangeChat(
		t.Context(),
		receipt.TaskID,
		mo.None[chat.Intent](),
		mo.None[string](),
		func(r executionuc.ManagedRecord) (executionuc.ManagedChange, error) {
			c := writerChange(r)
			c.Bind = "verifier-4"
			return c, nil
		},
	)
	require.NoError(t, err)

	// Assert missing cache row also preserves the chat's prior fallback inventory.
	var afterMissing executionuc.ManagedRecord
	_, _, err = repo.ChangeChat(
		t.Context(),
		receipt.TaskID,
		mo.None[chat.Intent](),
		mo.None[string](),
		func(r executionuc.ManagedRecord) (executionuc.ManagedChange, error) {
			afterMissing = r
			return executionuc.ManagedChange{}, nil
		},
	)
	require.NoError(t, err)
	require.True(t, afterMissing.State.Controls.Capabilities.Provisional)
	require.Zero(t, afterMissing.State.Controls.Capabilities.Revision)
	require.Equal(t, newerCatalog.Models, afterMissing.State.Controls.Capabilities.Models)
	require.Equal(t, newerCatalog.Images, afterMissing.State.Controls.Capabilities.Images)
	require.True(t, afterMissing.State.Controls.Capabilities.ImageKnown)
}

// reserveTestCodexChat reserves one managed codex chat in a temporary workspace for integration assertions.
func reserveTestCodexChat(
	t *testing.T,
	repo *store.Service,
	operationID string,
	digest string,
	settings executionuc.ManagedSettings,
) chat.Receipt {
	t.Helper()
	cwd := t.TempDir()
	receipt, replayed, _, err := repo.ReserveChat(
		t.Context(),
		chat.Intent{
			ID:     operationID,
			Kind:   chat.Create,
			Target: "",
			Digest: digest,
		},
		executionuc.Reservation{
			Configuration: "codex",
			Origin: delegation.Origin{
				Initiator:    config.Orchestrator,
				CWD:          cwd,
				PhysicalCWD:  cwd,
				GitCommonDir: mo.None[string](),
			},
			Project: workspace.Project{
				Key:            cwd,
				Name:           "proj",
				DisplayName:    mo.None[string](),
				RootPath:       cwd,
				GitCommonDir:   mo.None[string](),
				Explicit:       false,
				MemoryExcluded: false,
				SetupScript:    mo.None[string](),
				CreatedAtMs:    0,
				UpdatedAtMs:    0,
			},
			WorktreeID: mo.None[string](),
			Settings:   settings,
			Run:        mo.None[workflow.Run](),
		},
		"verifier-1",
	)
	require.NoError(t, err)
	require.False(t, replayed)
	return receipt
}
