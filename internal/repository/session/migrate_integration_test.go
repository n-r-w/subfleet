//go:build integration

package session

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"modernc.org/sqlite"

	usecase "github.com/n-r-w/subfleet-go/internal/usecase/session"
)

// seedHistory creates a Goose version store for startup fault injection.
const seedHistory = `CREATE TABLE goose_db_version (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 version_id INTEGER NOT NULL,
 is_applied INTEGER NOT NULL,
 tstamp TIMESTAMP DEFAULT (datetime('now'))
 );
 INSERT INTO goose_db_version (version_id, is_applied) VALUES (0, 1);`

// schemaVersion is the applied flag and version ID of a recorded migration.
type schemaVersion struct {
	id      int
	applied bool
}

// readHistory returns every migration record in application order, including duplicates.
func readHistory(t *testing.T, db *sql.DB) []schemaVersion {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), `SELECT version_id, is_applied FROM goose_db_version ORDER BY id`)
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	var history []schemaVersion
	for rows.Next() {
		var version schemaVersion
		require.NoError(t, rows.Scan(&version.id, &version.applied))
		history = append(history, version)
	}
	require.NoError(t, rows.Err())
	return history
}

// openMigrationDB observes persistent SQLite data from a connection independent of the repository.
func openMigrationDB(t *testing.T, dir string) *sql.DB {
	t.Helper()
	//nolint:exhaustruct_v5 // The SQLite file URI uses only its scheme, absolute path and query.
	dsn := url.URL{
		Scheme:   "file",
		Path:     filepath.Join(dir, databaseFile),
		RawQuery: "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)",
	}
	db, err := sql.Open(driverName, dsn.String())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	return db
}

// TestOpenAppliesMigrationsOnce observes a usable schema and durable data without pinning a schema inventory.
func TestOpenAppliesMigrationsOnce(t *testing.T) {
	t.Parallel()

	// Arrange an empty state directory and a reader independent of the migrated repository.
	dir := t.TempDir()
	repo, err := New(t.Context(), dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, repo.Close()) })
	db := openMigrationDB(t, dir)

	// Act by issuing two credentials and verifying their committed rows before closing the repository.
	first := issueCredential(t, repo)
	requireCredential(t, db, first, "orch-1")
	second := issueCredential(t, repo)
	requireCredential(t, db, second, "orch-2")
	history := readHistory(t, db)
	require.NoError(t, repo.Close())
	reopened, err := New(t.Context(), dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, reopened.Close()) })
	third := issueCredential(t, reopened)

	// Assert that Goose recorded increasing applied versions once and the original data and sequence remained usable.
	require.GreaterOrEqual(t, len(history), 2)
	require.Equal(t, schemaVersion{id: 0, applied: true}, history[0])
	for index, version := range history[1:] {
		require.True(t, version.applied)
		require.Greater(t, version.id, history[index].id)
	}
	require.Equal(t, history, readHistory(t, db))
	var unusedVersion int
	require.NoError(t, db.QueryRowContext(t.Context(), `PRAGMA user_version`).Scan(&unusedVersion))
	require.Zero(t, unusedVersion, "do not maintain a second schema version store")
	require.NotEqual(t, first, second)
	requireCredential(t, db, first, "orch-1")
	requireCredential(t, db, second, "orch-2")
	requireCredential(t, db, third, "orch-3")
}

// issueCredential invokes the initialization use case with the migrated repository.
func issueCredential(t *testing.T, repo *Service) string {
	t.Helper()
	issuer := usecase.New(repo, nil, nil, nil)
	issued, err := issuer.Initialize(t.Context())
	require.NoError(t, err)
	require.NotEmpty(t, issued.Token)
	return issued.Token
}

// requireCredential observes the allocated owner and confirms that no plaintext bearer was saved.
func requireCredential(t *testing.T, db *sql.DB, token, owner string) {
	t.Helper()
	verifier := fmt.Sprintf("%x", sha256.Sum256([]byte(token)))
	requireOwner(t, db, verifier, owner)
	var rawStored bool
	require.NoError(t, db.QueryRowContext(t.Context(),
		`SELECT EXISTS(SELECT 1 FROM orchestrators WHERE token_hash = ?)`, token).Scan(&rawStored))
	require.False(t, rawStored)
}

// TestOpenRefusesNewerSchema verifies that an older binary leaves newer data and constraints intact.
func TestOpenRefusesNewerSchema(t *testing.T) {
	t.Parallel()

	// Arrange a closed WAL database written by a future binary.
	dir := t.TempDir()
	db := openMigrationDB(t, dir)
	const future = 999
	_, err := db.ExecContext(t.Context(), seedHistory+`CREATE TABLE future_state(value TEXT NOT NULL);
  INSERT INTO future_state VALUES ('preserve me');
  INSERT INTO goose_db_version(version_id,is_applied) VALUES (?,1);`, future)
	require.NoError(t, err)
	require.NoError(t, db.Close())

	// Act by opening the newer database through the repository startup boundary.
	openErr := refusedOpen(t, dir)

	// Assert its original version, data and schema behavior, without comparing DDL representations.
	require.ErrorContains(t, openErr, "unsupported SQLite schema version 999")
	observed := openMigrationDB(t, dir)
	require.Equal(t, []schemaVersion{{id: 0, applied: true}, {id: future, applied: true}}, readHistory(t, observed))
	var value string
	require.NoError(t, observed.QueryRowContext(t.Context(), `SELECT value FROM future_state`).Scan(&value))
	require.Equal(t, "preserve me", value)
	_, err = observed.ExecContext(t.Context(), `INSERT INTO future_state VALUES (NULL)`)
	require.ErrorContains(t, err, "NOT NULL constraint failed: future_state.value")
	assertOwnerTables(t, observed, 0)
}

// TestOpenRollsBackMigration verifies that a history write error also rolls back the migration's changes.
func TestOpenRollsBackMigration(t *testing.T) {
	t.Parallel()

	// Arrange a trigger that rejects history only after the owner schema exists inside the transaction.
	dir := t.TempDir()
	db := openMigrationDB(t, dir)
	_, err := db.ExecContext(t.Context(), seedHistory+`CREATE TRIGGER reject_version BEFORE INSERT ON goose_db_version
 WHEN (SELECT count(*) FROM sqlite_schema WHERE name IN ('orchestrators','sequences')) = 2
 BEGIN SELECT RAISE(ABORT, 'test migration history write failed'); END;`)
	require.NoError(t, err)

	// Act by trying to apply the initial migration.
	openErr := refusedOpen(t, dir)

	// Assert the original SQLite cause and the pre-migration schema and version.
	var sqliteErr *sqlite.Error
	require.ErrorAs(t, openErr, &sqliteErr)
	require.ErrorContains(t, sqliteErr, "test migration history write failed")
	require.Equal(t, []schemaVersion{{id: 0, applied: true}}, readHistory(t, db))
	assertOwnerTables(t, db, 0)

	// Remove the fault and prove that the migration can apply from the rolled-back state.
	_, err = db.ExecContext(t.Context(), `DROP TRIGGER reject_version`)
	require.NoError(t, err)
	recovered, err := New(t.Context(), dir)
	require.NoError(t, err)
	defer func() { require.NoError(t, recovered.Close()) }()
	assertOwnerTables(t, db, 2)
}

// refusedOpen reports startup errors and closes an unexpected successful repository.
func refusedOpen(t *testing.T, dir string) error {
	t.Helper()
	repo, err := New(t.Context(), dir)
	if repo != nil {
		require.NoError(t, repo.Close())
	}
	require.Nil(t, repo)
	return err
}

// assertOwnerTables checks only the tables affected by the first migration.
func assertOwnerTables(t *testing.T, db *sql.DB, want int) {
	t.Helper()
	var count int
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM sqlite_schema
 WHERE type = 'table' AND name IN ('orchestrators','sequences')`).Scan(&count))
	require.Equal(t, want, count)
}

// requireOwner observes a committed verifier and its allocated owner ID.
func requireOwner(t *testing.T, db *sql.DB, verifier, owner string) {
	t.Helper()
	var id string
	require.NoError(
		t,
		db.QueryRowContext(t.Context(), `SELECT id FROM orchestrators WHERE token_hash = ?`, verifier).Scan(&id),
	)
	require.Equal(t, owner, id)
}

// TestCreateOrchestratorRollsBackCommit verifies both the allocation and owner write are atomic.
func TestCreateOrchestratorRollsBackCommit(t *testing.T) {
	t.Parallel()

	// Arrange an independent guard that fails only on commit.
	dir := t.TempDir()
	repo, err := New(t.Context(), dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, repo.Close()) })
	db := openMigrationDB(t, dir)
	_, err = db.ExecContext(t.Context(), `CREATE TABLE commit_guard (
 owner_id TEXT REFERENCES orchestrators(id) DEFERRABLE INITIALLY DEFERRED
 );
 CREATE TRIGGER reject_owner AFTER INSERT ON orchestrators
 BEGIN INSERT INTO commit_guard VALUES ('missing-owner'); END;`)
	require.NoError(t, err)
	owner := usecase.NewOrchestrator{TokenHash: "test-verifier", InitializedAt: time.Now()}

	// Act by attempting a write, then remove the guard and retry the same verifier.
	writeErr := repo.CreateOrchestrator(t.Context(), owner)
	var count int
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM orchestrators`).Scan(&count))
	_, err = db.ExecContext(t.Context(), `DROP TRIGGER reject_owner`)
	require.NoError(t, err)
	retryErr := repo.CreateOrchestrator(t.Context(), owner)

	// Assert the deferred constraint cause, no failed row, and no consumed allocation.
	require.ErrorContains(t, writeErr, "commit SQLite write")
	require.ErrorContains(t, writeErr, "FOREIGN KEY constraint failed")
	require.Zero(t, count)
	require.NoError(t, retryErr)
	requireOwner(t, db, owner.TokenHash, "orch-1")
}
