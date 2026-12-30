//go:build integration

package settings_test

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/settings"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	store "github.com/n-r-w/subfleet/internal/repository/settings"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	"github.com/n-r-w/subfleet/internal/repository/workspace/workspacetx"
	settingsuc "github.com/n-r-w/subfleet/internal/usecase/settings"
)

// openSettingsDB opens the normal daemon database with its real migrations and guards.
func openSettingsDB(t *testing.T, dir string) *sqlite.Service {
	t.Helper()
	db, err := sqlite.New(t.Context(), dir)
	require.NoError(t, err)
	return db
}

// TestSettingsSparseOverrides verifies presence, preservation of unknown JSON, and empty row cleanup.
func TestSettingsSparseOverrides(t *testing.T) {
	t.Parallel()
	// Arrange an older schema reader and a payload written by a newer release.
	const ns = "example"
	const query = `SELECT payload_json FROM shared_settings WHERE scope = 'global' AND namespace = 'example'`
	dir := t.TempDir()
	db := openSettingsDB(t, dir)
	t.Cleanup(func() {
		if db != nil {
			require.NoError(t, db.Close())
		}
	})
	repo := store.New(db)
	kinds := map[string]settings.ValueKind{
		"text":   settings.KindString,
		"flag":   settings.KindBool,
		"labels": settings.KindStringList,
		"empty":  settings.KindStringList,
	}
	explicit := map[string]settings.Value{
		"text": settings.StringValue(""), "flag": settings.BoolValue(false),
		"labels": settings.StringListValue([]string{"saved"}), "empty": settings.StringListValue(nil),
	}
	require.NoError(t, db.Transact(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(
			t.Context(),
			`INSERT INTO shared_settings(scope, namespace, payload_json, updated_at_ms)
   VALUES('global', 'example', '{"future":{"labels":[true,null]},"flag":true}', 1)`,
		)
		return err
	}))
	// Act by setting explicit zeros, then reopening the SQLite database.
	require.NoError(t, repo.ApplyPatch(t.Context(), settingsuc.PatchMutation{
		Scope:       settings.ScopeGlobal,
		ProjectKey:  "",
		Namespace:   ns,
		Set:         explicit,
		Reset:       nil,
		UpdatedAtMs: 2,
	}))
	require.NoError(t, db.Close())
	db = nil
	db = openSettingsDB(t, dir)
	repo = store.New(db)
	// Assert typed reads hide unknown keys and explicit zeros survive the restart.
	values, err := repo.Get(t.Context(), settings.ScopeGlobal, "", ns, kinds)
	require.NoError(t, err)
	require.Equal(t, explicit, values)
	var payload string
	require.NoError(t, db.Reader.QueryRowContext(t.Context(), query).Scan(&payload))
	require.JSONEq(t, `{"text":"","flag":false,"labels":["saved"],"empty":[],"future":{"labels":[true,null]}}`, payload)

	// Act by resetting one known field before resetting the namespace.
	require.NoError(t, repo.ApplyPatch(t.Context(), settingsuc.PatchMutation{
		Scope:       settings.ScopeGlobal,
		ProjectKey:  "",
		Namespace:   ns,
		Set:         nil,
		Reset:       []string{"text", "labels", "empty"},
		UpdatedAtMs: 3,
	}))
	// Assert the remaining override and future key were not affected.
	require.NoError(t, db.Reader.QueryRowContext(t.Context(), query).Scan(&payload))
	require.JSONEq(t, `{"flag":false,"future":{"labels":[true,null]}}`, payload)
	// Act with a namespace reset.
	require.NoError(t, repo.ApplyPatch(t.Context(), settingsuc.PatchMutation{
		Scope:       settings.ScopeGlobal,
		ProjectKey:  "",
		Namespace:   ns,
		Set:         nil,
		Reset:       []string{"text", "flag"},
		UpdatedAtMs: 4,
	}))
	// Assert reset preserved the future key and no known values remain.
	require.NoError(t, db.Reader.QueryRowContext(t.Context(), query).Scan(&payload))
	require.JSONEq(t, `{"future":{"labels":[true,null]}}`, payload)
	values, err = repo.Get(t.Context(), settings.ScopeGlobal, "", ns, kinds)
	require.NoError(t, err)
	require.Empty(t, values)

	// Act as a newer release that recognizes and removes the last override.
	require.NoError(t, repo.ApplyPatch(t.Context(), settingsuc.PatchMutation{
		Scope:       settings.ScopeGlobal,
		ProjectKey:  "",
		Namespace:   ns,
		Set:         nil,
		Reset:       []string{"text", "flag", "future"},
		UpdatedAtMs: 5,
	}))
	// Assert empty rows are not stored.
	require.ErrorIs(t, db.Reader.QueryRowContext(t.Context(), query).Scan(&payload), sql.ErrNoRows)
}

// TestSettingsRejectsMalformedStringLists rejects persisted JSON that is not an array of strings.
func TestSettingsRejectsMalformedStringLists(t *testing.T) {
	t.Parallel()
	// Arrange malformed persisted values independently of the repository encoder.
	const ns = "example"
	db := openSettingsDB(t, t.TempDir())
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	repo := store.New(db)
	for _, payload := range []string{`{"labels":null}`, `{"labels":[null]}`, `{"labels":[42]}`} {
		require.NoError(t, db.Transact(t.Context(), func(tx *sql.Tx) error {
			_, err := tx.ExecContext(t.Context(), `INSERT OR REPLACE INTO shared_settings
				(scope, namespace, payload_json, updated_at_ms) VALUES('global', 'example', ?, 1)`, payload)
			return err
		}))

		// Act by reading the field as a registered list preference.
		_, err := repo.Get(
			t.Context(),
			settings.ScopeGlobal,
			"",
			ns,
			map[string]settings.ValueKind{"labels": settings.KindStringList},
		)

		// Assert malformed data cannot be silently interpreted as an explicit override.
		require.Error(t, err)
	}
}

// TestSettingsProjectLifecycle verifies project admission and cleanup leave no orphan rows.
func TestSettingsProjectLifecycle(t *testing.T) {
	t.Parallel()
	// Arrange two registered projects and a separate global namespace row.
	db := openSettingsDB(t, t.TempDir())
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	repo := store.New(db)
	require.NoError(t, db.Transact(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), `INSERT INTO projects(key, name, root_path, created_at_ms, updated_at_ms)
   VALUES ('p', 'p', '/p', 1, 1), ('other', 'other', '/other', 1, 1);
   INSERT INTO shared_settings(scope, namespace, payload_json, updated_at_ms)
   VALUES('global', 'test', '{"flag":true}', 1)`)
		return err
	}))
	mutation := settingsuc.PatchMutation{
		Scope:       settings.ScopeProject,
		ProjectKey:  "missing",
		Namespace:   "test",
		Set:         map[string]settings.Value{"flag": settings.BoolValue(false)},
		Reset:       nil,
		UpdatedAtMs: 1,
	}
	// Act by targeting an unregistered project.
	exists, err := repo.ProjectExists(t.Context(), mutation.ProjectKey)
	require.NoError(t, err)
	writeErr := repo.ApplyPatch(t.Context(), mutation)
	// Assert the registration check and transaction both reject this target.
	require.False(t, exists)
	require.ErrorIs(t, writeErr, workspace.ErrProjectNotFound)

	// Act by writing overrides for both registered projects and guarding one for deletion.
	mutation.ProjectKey = "other"
	require.NoError(t, repo.ApplyPatch(t.Context(), mutation))
	mutation.ProjectKey = "p"
	exists, err = repo.ProjectExists(t.Context(), mutation.ProjectKey)
	require.NoError(t, err)
	require.True(t, exists)
	require.NoError(t, repo.ApplyPatch(t.Context(), mutation))
	mutation.Namespace = "second"
	require.NoError(t, repo.ApplyPatch(t.Context(), mutation))
	require.NoError(t, db.Transact(t.Context(), func(tx *sql.Tx) error {
		_, guardErr := tx.ExecContext(t.Context(), `INSERT INTO project_deletion_guards(project_key) VALUES('p')`)
		return guardErr
	}))
	// Assert a reset is blocked while the deletion guard exists.
	mutation.Set, mutation.Reset = nil, []string{"flag"}
	require.ErrorIs(t, repo.ApplyPatch(t.Context(), mutation), workspace.ErrProjectDeleting)

	// Act through the registry deletion transaction.
	var deleted bool
	require.NoError(t, db.Transact(t.Context(), func(tx *sql.Tx) error {
		var deleteErr error
		deleted, deleteErr = workspacetx.DeleteProjectRegistryTx(t.Context(), tx, "p")
		return deleteErr
	}))
	// Assert cleanup affected only the deleted project, not the global settings or the other project.
	require.True(t, deleted)
	var count int
	require.NoError(
		t,
		db.Reader.QueryRowContext(t.Context(), `SELECT count(*) FROM shared_settings WHERE project_key IN ('p', 'missing')`).
			Scan(&count),
	)
	require.Zero(t, count)
	require.NoError(
		t,
		db.Reader.QueryRowContext(t.Context(), `SELECT count(*) FROM shared_settings WHERE project_key IN ('', 'other')`).
			Scan(&count),
	)
	require.Equal(t, 2, count)
}
