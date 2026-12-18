//go:build integration

package session

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/pressly/goose/v3"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"modernc.org/sqlite"

	state "github.com/n-r-w/subfleet/internal/domain/session"
	dbstate "github.com/n-r-w/subfleet/internal/repository/sqlite"
	"github.com/n-r-w/subfleet/internal/usecase/orchestrator"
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
		Path:     filepath.Join(dir, "subfleet.db"),
		RawQuery: "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)",
	}
	db, err := sql.Open("sqlite", dsn.String())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	return db
}

// TestOpenAppliesMigrationsOnce verifies migration history and durable state across reopen.
func TestOpenAppliesMigrationsOnce(t *testing.T) {
	t.Parallel()

	// Arrange an empty state directory.
	dir := t.TempDir()

	// Act by starting the repository in the empty directory.
	repo, err := dbstate.New(t.Context(), dir)

	// Assert successful startup and observe the exact fresh Goose history through an independent connection.
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, repo.Close()) })
	db := openMigrationDB(t, dir)
	history := readHistory(t, db)
	require.Equal(t, []schemaVersion{
		{id: 0, applied: true},
		{id: 1, applied: true},
		{id: 2, applied: true},
		{id: 3, applied: true},
		{id: 4, applied: true},
		{id: 5, applied: true},
		{id: 6, applied: true},
	}, history)

	// Act by issuing two credentials through the fresh repository.
	first := issueCredential(t, New(repo, nil))
	second := issueCredential(t, New(repo, nil))

	// Assert that the tokens differ and both credentials are committed for their allocated owners.
	require.NotEqual(t, first, second)
	requireCredential(t, db, first, "orch-1")
	requireCredential(t, db, second, "orch-2")

	// Act by reopening the same database.
	require.NoError(t, repo.Close())
	reopened, err := dbstate.New(t.Context(), dir)

	// Assert that startup succeeds and the existing credentials are still intact.
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, reopened.Close()) })
	requireCredential(t, db, first, "orch-1")
	requireCredential(t, db, second, "orch-2")

	// Act by issuing a third credential through the reopened repository.
	third := issueCredential(t, New(reopened, nil))

	// Assert that allocation continues from the committed sequence and version bookkeeping is unchanged.
	requireCredential(t, db, third, "orch-3")
	require.Equal(t, history, readHistory(t, db))
	var unusedVersion int
	require.NoError(t, db.QueryRowContext(t.Context(), `PRAGMA user_version`).Scan(&unusedVersion))
	require.Zero(t, unusedVersion, "do not maintain a second schema version store")
}

// issueCredential invokes the initialization use case with the migrated repository.
func issueCredential(t *testing.T, repo *Service) string {
	t.Helper()
	issuer := orchestrator.New(repo, nil, nil, time.Now)
	issued, err := issuer.InitializeForStartup(t.Context(), mo.None[string](), mo.None[string]())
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

// TestOpenUpgradesExecutionRevision checks that an existing history remains usable across migration.
func TestOpenUpgradesExecutionRevision(t *testing.T) {
	t.Parallel()
	// Arrange a version-five session with an existing launch, cursor and completed result.
	dir := t.TempDir()
	writer := openMigrationDB(t, dir)
	provider, err := goose.NewProvider(
		goose.DialectSQLite3, writer, os.DirFS("../sqlite/migrations"), goose.WithDisableGlobalRegistry(true),
	)
	require.NoError(t, err)
	_, err = provider.UpTo(t.Context(), 5)
	require.NoError(t, err)
	seedOrchestrator(t, writer, "orch-1", mo.None[string]())
	seedOperatorSession(t, writer, "sf-1", "owner", "/project", state.Suspended, time.Unix(20, 0))
	_, err = writer.ExecContext(t.Context(), `UPDATE sessions SET last_event_seq=2, outcome='completed';
 INSERT INTO session_events VALUES ('sf-1',1,1,'session_created','{}',1),('sf-1',2,1,'turn_finished','{}',2);
 INSERT INTO turn_results VALUES ('sf-1',1,'completed','saved result',NULL,2,1)`)
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	// Act by opening the old database through normal startup.
	db, err := dbstate.New(t.Context(), dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	repo := New(db, nil)
	views, err := repo.ReadSessions(t.Context(), "orch-1", "sf-1")

	// Assert the initial revision is independent of the preserved history and result.
	require.NoError(t, err)
	require.Len(t, views, 1)
	require.Equal(t, int64(1), views[0].Revision)
	require.Equal(t, int64(2), views[0].LastSeq)
	require.Equal(t, "saved result", views[0].Response.MustGet())

	// Act by attempting a follow-up against the upgraded snapshot.
	next := inputUpdate(views[0])
	next.EventPromptNumber = 2
	seq, err := repo.CommitTurn(t.Context(), next)

	// Assert the next write continues the original history.
	require.NoError(t, err)
	require.Equal(t, int64(3), seq)
}

// TestOpenRefusesNewerSchema verifies that an older binary leaves newer data and constraints intact.
func TestOpenRefusesNewerSchema(t *testing.T) {
	t.Parallel()

	// Arrange a closed WAL database with its own data and only an unfamiliar application version.
	dir := t.TempDir()
	db := openMigrationDB(t, dir)
	const future = 999
	_, err := db.ExecContext(t.Context(), seedHistory+`CREATE TABLE future_state(value TEXT NOT NULL);
  INSERT INTO future_state VALUES ('preserve me');
  INSERT INTO goose_db_version(version_id,is_applied) VALUES (?,1);`, future)
	require.NoError(t, err)
	schema := readSchema(t, db)
	require.NoError(t, db.Close())

	// Act by opening the newer database through the repository startup boundary.
	openErr := refusedOpen(t, dir)

	// Assert refusal and verify that the version, complete schema and existing data are unchanged.
	require.ErrorContains(t, openErr, "unsupported SQLite schema version 999")
	observed := openMigrationDB(t, dir)
	require.Equal(t, schema, readSchema(t, observed))
	require.Equal(t, []schemaVersion{{id: 0, applied: true}, {id: future, applied: true}}, readHistory(t, observed))
	var count int
	var value string
	require.NoError(t, observed.QueryRowContext(t.Context(), `SELECT COUNT(*), MIN(value) FROM future_state`).
		Scan(&count, &value))
	require.Equal(t, 1, count)
	require.Equal(t, "preserve me", value)
	_, err = observed.ExecContext(t.Context(), `INSERT INTO future_state VALUES (NULL)`)
	require.ErrorContains(t, err, "NOT NULL constraint failed: future_state.value")
}

// TestOpenRollsBackMigration verifies that a history write error also rolls back the migration's changes.
func TestOpenRollsBackMigration(t *testing.T) {
	t.Parallel()

	// Arrange a trigger that rejects history only once the final application index exists.
	dir := t.TempDir()
	db := openMigrationDB(t, dir)
	_, err := db.ExecContext(t.Context(), seedHistory+`CREATE TRIGGER reject_version BEFORE INSERT ON goose_db_version
 WHEN EXISTS (SELECT 1 FROM sqlite_schema WHERE type = 'index' AND name = 'sessions_last_turn')
 BEGIN SELECT RAISE(ABORT, 'test migration history write failed'); END;`)
	require.NoError(t, err)
	schema := readSchema(t, db)
	history := readHistory(t, db)

	// Act by trying to apply the initial migration.
	openErr := refusedOpen(t, dir)

	// Assert the SQLite cause and verify that none of the application DDL or history committed.
	var sqliteErr *sqlite.Error
	require.ErrorAs(t, openErr, &sqliteErr)
	require.ErrorContains(t, sqliteErr, "test migration history write failed")
	require.Equal(t, history, readHistory(t, db))
	require.Equal(t, schema, readSchema(t, db))

	// Act by removing the fault and retrying startup and initialization on the same database.
	_, err = db.ExecContext(t.Context(), `DROP TRIGGER reject_version`)
	require.NoError(t, err)
	recovered, err := dbstate.New(t.Context(), dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, recovered.Close()) })
	token := issueCredential(t, New(recovered, nil))

	// Assert that Goose applied both migrations once and that allocation starts at the first owner.
	require.Equal(t, []schemaVersion{
		{id: 0, applied: true},
		{id: 1, applied: true},
		{id: 2, applied: true},
		{id: 3, applied: true},
		{id: 4, applied: true},
		{id: 5, applied: true},
		{id: 6, applied: true},
	}, readHistory(t, db))
	requireCredential(t, db, token, "orch-1")
}

// refusedOpen reports startup errors and closes an unexpected successful repository.
func refusedOpen(t *testing.T, dir string) error {
	t.Helper()
	repo, err := dbstate.New(t.Context(), dir)
	if repo != nil {
		require.NoError(t, repo.Close())
	}
	require.Nil(t, repo)
	return err
}

// readSchema snapshots every schema object so failed startup can be checked for changes.
func readSchema(t *testing.T, db *sql.DB) string {
	t.Helper()
	var schema string
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT
 json_group_array(json_array(type, name, tbl_name, sql) ORDER BY type, name)
 FROM sqlite_schema`).Scan(&schema))
	return schema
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
	repo, err := dbstate.New(t.Context(), dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, repo.Close()) })
	db := openMigrationDB(t, dir)
	_, err = db.ExecContext(t.Context(), `CREATE TABLE commit_guard (
 owner_id TEXT REFERENCES orchestrators(id) DEFERRABLE INITIALLY DEFERRED
 );
 CREATE TRIGGER reject_owner AFTER INSERT ON orchestrators
 BEGIN INSERT INTO commit_guard VALUES ('missing-owner'); END;`)
	require.NoError(t, err)
	owner := orchestrator.NewOrchestrator{
		ParentSessionID: mo.None[string](),
		TokenHash:       "test-verifier",
		InitializedAt:   time.Now(),
		CWD:             mo.None[string](),
		PhysicalCWD:     mo.None[string](),
		GitCommonDir:    mo.None[string](),
	}

	// Act by attempting a write, then remove the guard and retry the same verifier.
	writeErr := New(repo, nil).CreateOrchestrator(t.Context(), owner)
	var count int
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM orchestrators`).Scan(&count))
	_, err = db.ExecContext(t.Context(), `DROP TRIGGER reject_owner`)
	require.NoError(t, err)
	retryErr := New(repo, nil).CreateOrchestrator(t.Context(), owner)

	// Assert the deferred constraint cause, no failed row, and no consumed allocation.
	require.ErrorContains(t, writeErr, "commit SQLite write")
	require.ErrorContains(t, writeErr, "FOREIGN KEY constraint failed")
	require.Zero(t, count)
	require.NoError(t, retryErr)
	requireOwner(t, db, owner.TokenHash, "orch-1")
}
