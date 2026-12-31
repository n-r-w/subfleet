//go:build integration

package execution_test

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	store "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	"github.com/n-r-w/subfleet/internal/repository/registration"

	"github.com/pressly/goose/v3"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"modernc.org/sqlite"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	dbstate "github.com/n-r-w/subfleet/internal/repository/sqlite"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
	"github.com/n-r-w/subfleet/internal/usecase/live"
	"github.com/n-r-w/subfleet/internal/usecase/operator"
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

func requireAppliedMigrations(t *testing.T, history []schemaVersion) {
	t.Helper()
	const latest = 41
	require.Len(t, history, latest+1)
	for id, version := range history {
		require.Equal(t, schemaVersion{
			id:      id,
			applied: true,
		}, version)
	}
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
	requireAppliedMigrations(t, history)

	// Act by issuing two credentials through the fresh repository.
	first := issueCredential(t, registration.New(repo))
	second := issueCredential(t, registration.New(repo))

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
	third := issueCredential(t, registration.New(reopened))

	// Assert that allocation continues from the committed sequence and version bookkeeping is unchanged.
	requireCredential(t, db, third, "orch-3")
	require.Equal(t, history, readHistory(t, db))
	var unusedVersion int
	require.NoError(t, db.QueryRowContext(t.Context(), `PRAGMA user_version`).Scan(&unusedVersion))
	require.Zero(t, unusedVersion, "do not maintain a second schema version store")

	// Arrange a previously archived external registration after restart.
	ctx := t.Context()
	_, err = db.ExecContext(ctx, `UPDATE orchestrators SET archived_at_ms=200 WHERE id='orch-1'`)
	require.NoError(t, err)
	auth := orchestrator.New(registration.New(reopened), nil, nil, time.Now)
	// Act by verifying the existing external credential.
	actor, err := auth.VerifyOrchestrator(ctx, delegation.Credentials{
		SessionID: mo.None[string](),
		Token:     first,
	})
	// Assert verification restored the archived root durably.
	require.NoError(t, err)
	require.Equal(t, mo.Some("orch-1"), actor.OrchestratorID)
	var restored bool
	require.NoError(
		t,
		db.QueryRowContext(ctx, `SELECT archived_at_ms IS NULL FROM orchestrators WHERE id='orch-1'`).Scan(&restored),
	)
	require.True(t, restored)
	verifyDelegatedAutoRestore(t, reopened, db)
}

// verifyDelegatedAutoRestore checks that a verified child's activity restores its external root only after commit.
func verifyDelegatedAutoRestore(t *testing.T, dbState *dbstate.Service, db *sql.DB) {
	t.Helper()
	ctx := t.Context()
	// Arrange an accepted delegated session under the external root and issue its exact binding.
	const sessionID = "archive-delegated"
	seedOperatorSession(t, db, sessionID, "orchestrator", "/main", execution.Idle, time.UnixMilli(1))
	_, err := db.ExecContext(ctx, `UPDATE sessions SET turn_started_at_ms=1,
 launch_settings_json='{"depth":1}' WHERE id=?`, sessionID)
	require.NoError(t, err)
	signals := live.New()
	auth := orchestrator.New(registration.New(dbState), nil, signals, time.Now)
	issued, _, err := auth.Initialize(ctx, mo.Some(sessionID), mo.None[string]())
	require.NoError(t, err)
	creds := delegation.Credentials{
		SessionID: mo.Some(sessionID),
		Token:     issued,
	}
	_, err = db.ExecContext(ctx, `UPDATE orchestrators SET archived_at_ms=201 WHERE id='orch-1';
 CREATE TRIGGER reject_auto_restore BEFORE UPDATE OF archived_at_ms ON orchestrators
 BEGIN SELECT RAISE(ABORT,'restore write failed'); END`)
	require.NoError(t, err)
	wake := signals.SubscribeChanges()
	// Act while the restore write fails.
	_, err = auth.VerifyOrchestrator(ctx, creds)
	// Assert the credential was not rejected and no uncommitted notification was sent.
	require.ErrorContains(t, err, "restore write failed")
	var rejection delegation.RejectionError
	require.NotErrorAs(t, err, &rejection)
	select {
	case <-wake:
		t.Fatal("restore notified before commit")
	default:
	}

	// Act by verifying the same credential after storage recovers.
	_, err = db.ExecContext(ctx, `DROP TRIGGER reject_auto_restore`)
	require.NoError(t, err)
	actor, err := auth.VerifyOrchestrator(ctx, creds)
	// Assert notification and durable restoration of the root, without changing the authenticating owner.
	require.NoError(t, err)
	require.NotEqual(t, mo.Some("orch-1"), actor.OrchestratorID)
	var restored bool
	require.NoError(
		t,
		db.QueryRowContext(ctx, `SELECT archived_at_ms IS NULL FROM orchestrators WHERE id='orch-1'`).Scan(&restored),
	)
	require.True(t, restored)
	select {
	case <-wake:
	default:
		t.Fatal("restore commit did not notify")
	}
}

// issueCredential invokes the initialization use case with the migrated repository.
func issueCredential(t *testing.T, repo *registration.Service) string {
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

// TestUpgradeManagedMembership preserves the old instruction key and message association.
func TestUpgradeManagedMembership(t *testing.T) {
	t.Parallel()
	// Arrange an accepted input on the last single-message schema.
	dir := t.TempDir()
	writer := openMigrationDB(t, dir)
	provider, err := goose.NewProvider(
		goose.DialectSQLite3,
		writer,
		os.DirFS("../sqlite/migrations"),
		goose.WithDisableGlobalRegistry(true),
	)
	require.NoError(t, err)
	_, err = provider.UpTo(t.Context(), 16)
	require.NoError(t, err)
	seedOrchestrator(t, writer, "orch-1", mo.None[string]())
	_, err = writer.ExecContext(
		t.Context(),
		`INSERT INTO managed_chats(orchestrator_id,configuration) VALUES('orch-1','coding');
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES('orch-1','{}',1,1,'ready');
 INSERT INTO managed_messages(owner,id,revision,body,pending) VALUES('orch-1',4,2,'first',0);
 INSERT INTO managed_attempts(owner,id,delivery,outcome,message_id) VALUES('orch-1',1,'acknowledged','completed',4);
 INSERT INTO managed_events(owner,attempt_id,kind,item_id,delta,tool_failed)
 VALUES('orch-1',1,'turn_finished','',0,0)`,
	)
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	// Act through normal startup.
	db, err := dbstate.New(t.Context(), dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	// Assert the old event key still points to its original edited body.
	var text, binding string
	err = db.Reader.QueryRowContext(t.Context(), `SELECT m.body,m.binding FROM managed_members g
 JOIN managed_messages m ON g.owner=m.owner AND g.message_id=m.id
 WHERE g.owner='orch-1' AND g.attempt_id=1 AND g.position=0
 AND g.item_id='instruction' AND m.revision=2`).Scan(&text, &binding)
	require.NoError(t, err)
	require.Equal(t, "first", text)
	require.Equal(t, "null", binding)
	// Assert old terminal events acquire no inferred answer identity.
	var target mo.Option[string]
	require.NoError(t, db.Reader.QueryRowContext(t.Context(),
		"SELECT interrupted_answer_id FROM managed_events WHERE owner='orch-1'").Scan(&target))
	require.True(t, target.IsNone())
	// Assert the event gains nullable canonical fields without changing the existing row.
	var server, output mo.Option[string]
	require.NoError(t, db.Reader.QueryRowContext(t.Context(),
		"SELECT tool_server,tool_output FROM managed_events WHERE owner='orch-1'").Scan(&server, &output))
	require.True(t, server.IsNone())
	require.True(t, output.IsNone())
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
	seedOperatorSession(t, writer, "sf-1", "owner", "/project", execution.Suspended, time.Unix(20, 0))
	_, err = writer.ExecContext(t.Context(), `UPDATE sessions SET last_event_seq=2, outcome='completed',
 launch_settings_json='{"model":"saved-model","depth":1}', driver_launch_json='{"selection":"original"}',
 backend_session_id='saved-backend-session',turn_started_at_ms=1;
 INSERT INTO session_events VALUES ('sf-1',1,1,'session_created','{}',1),('sf-1',2,1,'turn_finished','{}',2);
 INSERT INTO turn_results VALUES ('sf-1',1,'completed','saved result',NULL,2,1)`)
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	// Act by opening the old database through normal startup.
	db, err := dbstate.New(t.Context(), dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	repo := store.New(db, nil)
	queries := inspection.New(db.Reader)
	views, err := queries.ReadSessions(t.Context(), "orch-1", "sf-1")

	// Assert the initial revision is independent of the preserved history and result.
	require.NoError(t, err)
	require.Len(t, views, 1)
	require.Equal(t, int64(1), views[0].Version.Revision)
	require.Equal(t, int64(2), views[0].LastSeq)
	require.Equal(t, "saved result", views[0].Response.MustGet())
	require.Equal(t, execution.Acknowledged, views[0].Attempt)
	launch, err := repo.ReadLaunch(t.Context(), views[0].ID)
	require.NoError(t, err)
	require.Equal(t, "saved-model", launch.Model)
	require.Equal(t, "saved-backend-session", launch.Request.BackendID)
	require.JSONEq(t, `{"selection":"original"}`, string(launch.Prepared.Snapshot))
	require.True(t, launch.Accepted)
	require.True(t, views[0].DeliverableForWait())
	require.NoError(t, repo.ConsumeDelivery(t.Context(), views[0].ID, views[0].ResultAttempt.MustGet(), time.Now()))

	// Act by attempting a follow-up against the upgraded snapshot.
	admitted := views[0]
	admitted.State = admitted.Admit()
	require.NoError(t, repo.AdmitAttempt(t.Context(), admitted.State, 2, mo.None[string]()))
	next := inputUpdate(admitted)
	next.EventPromptNumber = 2
	seq, err := repo.CommitTurn(t.Context(), next)

	// Assert the next write continues the original history.
	require.NoError(t, err)
	require.Equal(t, int64(3), seq)
}

// TestMigration23CandidateStop keeps the stopped candidate authoritative over an unread legacy predecessor.
func TestMigration23CandidateStop(t *testing.T) {
	t.Parallel()
	// Arrange a schema-22 conversation with an operator-stopped second attempt and old wait journal.
	ctx := t.Context()
	dir := t.TempDir()
	writer := openMigrationDB(t, dir)
	provider, err := goose.NewProvider(
		goose.DialectSQLite3, writer, os.DirFS("../sqlite/migrations"), goose.WithDisableGlobalRegistry(true),
	)
	require.NoError(t, err)
	_, err = provider.UpTo(ctx, 22)
	require.NoError(t, err)
	seedOrchestrator(t, writer, "orch-1", mo.None[string]())
	seedOperatorSession(t, writer, "candidate", "orchestrator", "/project", execution.Suspended, time.UnixMilli(1))
	_, err = writer.ExecContext(ctx, `UPDATE sessions SET outcome='completed',attempt_id=2,turn_started_at_ms=1,
 execution_revision=2 WHERE id='candidate';
 INSERT INTO execution_attempts(session_id,attempt_id,prompt_number,phase,stopped_by)
 VALUES ('candidate',1,1,'acknowledged',NULL),('candidate',2,2,'canceled','user');
 INSERT INTO turn_results(session_id,prompt_number,outcome,response,completed_at_ms,duration_ms)
 VALUES ('candidate',1,'completed','old answer',2,1);
 INSERT INTO managed_calls(id,owner,epoch,tool,wait_any) VALUES ('old-wait','orch-1',0,'subagent_wait',1);
 INSERT INTO call_targets(call_id,ordinal,local_id,session_id) VALUES ('old-wait',0,'candidate','candidate')`)
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	// Act by upgrading and trying a follow-up before the old candidate has been delivered.
	db, err := dbstate.New(ctx, dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	reads := inspection.New(db.Reader)
	repo := store.New(db, nil)
	views, err := reads.ReadSessions(ctx, "orch-1", "candidate")
	require.NoError(t, err)
	require.Len(t, views, 1)
	next := views[0].Admit()
	err = repo.AdmitAttempt(ctx, next, 2, mo.None[string]())

	// Assert the fresh delivery marker did not erase the old journal or treat the candidate as already read.
	rejection, ok := errors.AsType[delegation.RejectionError](err)
	require.True(t, ok)
	require.Equal(t, delegation.UnreadResult, rejection.Reason())
	var historicalInactive bool
	require.NoError(t, db.Reader.QueryRowContext(ctx,
		`SELECT inactive FROM call_targets WHERE call_id='old-wait'`).Scan(&historicalInactive))
	require.False(t, historicalInactive)

	// Act by explicitly stopping the already cold candidate as its parent, then admitting another follow-up.
	svc := executionuc.New(repo, reads, nil, nil, nil, live.New(), nil)
	outcome, err := svc.Stop(ctx, "orch-1", "candidate")
	require.NoError(t, err)
	require.Equal(t, execution.Stopped, outcome)
	current, err := reads.ReadSessions(ctx, "orch-1", "candidate")
	require.NoError(t, err)
	require.Len(t, current, 1)
	// Assert only the visible candidate was consumed; the unread hidden predecessor cannot block sends.
	require.False(t, current[0].Delivered)
	require.True(t, current[0].Current().InactiveForWait())
	require.NoError(t, repo.AdmitAttempt(ctx, next, 2, mo.None[string]()))
}

// TestUpgradePendingAttempts reconciles legacy pending candidates once, even on a suspended session.
func TestUpgradePendingAttempts(t *testing.T) {
	t.Parallel()
	// Arrange an accepted result, two attempts for the same follow-up, and retained queued steering.
	dir := t.TempDir()
	writer := openMigrationDB(t, dir)
	provider, err := goose.NewProvider(
		goose.DialectSQLite3, writer, os.DirFS("../sqlite/migrations"), goose.WithDisableGlobalRegistry(true),
	)
	require.NoError(t, err)
	_, err = provider.UpTo(t.Context(), 7)
	require.NoError(t, err)
	seedOrchestrator(t, writer, "orch-1", mo.None[string]())
	seedOperatorSession(t, writer, "sf-1", "owner", "/project", execution.Suspended, time.Unix(20, 0))
	seedOperatorSession(t, writer, "sf-2", "owner", "/project", execution.Running, time.Unix(30, 0))
	_, err = writer.ExecContext(t.Context(), `UPDATE sessions SET turn_started_at_ms=1, backend_session_id='bound';
 UPDATE sessions SET outcome='completed', last_event_seq=5 WHERE id='sf-1';
 UPDATE sessions SET runtime_json='retained', last_event_seq=3 WHERE id='sf-2';
 INSERT INTO turn_results VALUES ('sf-1',1,'completed','answer',NULL,2,1);
 INSERT INTO session_events VALUES
 ('sf-1',1,1,'turn_accepted','{}',1),('sf-1',2,1,'turn_finished','{}',2),
 ('sf-1',3,2,'input_sent','{}',3),
 ('sf-1',4,2,'submission_failed','{"failure":{"code":"prompt_refused","uncertain":false}}',4),
 ('sf-1',5,2,'input_sent','{}',5),
 ('sf-2',1,1,'turn_accepted','{}',1),('sf-2',2,2,'input_sent','{}',2),('sf-2',3,2,'input_queued','{}',3);
 INSERT INTO session_activity(session_id,seq) SELECT session_id,seq FROM session_events`)
	require.NoError(t, err)

	// Arrange a third conversation with overlapping input whose result slot did not prove delivery.
	seedOperatorSession(t, writer, "sf-3", "owner", "/project", execution.Suspended, time.Unix(40, 0))
	_, err = writer.ExecContext(t.Context(), `UPDATE sessions SET turn_started_at_ms=3,prompt_number=2,
 outcome='failed',last_event_seq=4 WHERE id='sf-3';
 INSERT INTO session_events VALUES
 ('sf-3',1,1,'turn_accepted','{}',1),('sf-3',2,1,'turn_finished','{}',2),
 ('sf-3',3,2,'turn_accepted','{}',3),
 ('sf-3',4,2,'turn_finished','{"failure":{"code":"submission_uncertain","uncertain":true}}',4);
 INSERT INTO session_activity(session_id,seq) SELECT session_id,seq FROM session_events WHERE session_id='sf-3'`)
	require.NoError(t, err)

	// Act through normal startup without any driver capable of replay.
	db, err := dbstate.New(t.Context(), dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	repo := store.New(db, nil)
	records, err := repo.ReadRecovery(t.Context())

	// Assert the cold pending candidate and retained steering are both selected.
	require.NoError(t, err)
	require.Len(t, records, 2)
	require.Equal(t, "answer", records[0].View.Response.OrEmpty())
	require.True(t, records[1].View.HasRuntime)
	var retained string
	const readRetained = `SELECT runtime_json FROM sessions WHERE id='sf-2'`
	require.NoError(t, db.Reader.QueryRowContext(t.Context(), readRetained).Scan(&retained))
	require.Equal(t, "retained", retained)
	require.EqualValues(t, 5, records[0].View.LastSeq)
	require.EqualValues(t, 3, records[1].View.LastSeq)

	// Act twice to cover an additional restart with the resource still retained.
	svc := executionuc.New(repo, inspection.New(db.Reader), nil, nil, nil, live.New(), nil)
	require.NoError(t, svc.Restore(t.Context()))
	require.NoError(t, svc.Restore(t.Context()))

	// Assert no second submission, no replacement of the settled result and distinct candidate dispositions.
	var phases, response string
	var inputs, failures int
	require.NoError(
		t,
		writer.QueryRowContext(t.Context(), `SELECT group_concat(phase,',' ORDER BY session_id,attempt_id)
 FROM execution_attempts`).Scan(&phases),
	)
	require.Equal(t, "acknowledged,refused,uncertain,acknowledged,uncertain,acknowledged,uncertain", phases)
	require.NoError(t, writer.QueryRowContext(t.Context(), `SELECT response FROM turn_results
 WHERE session_id='sf-1' AND prompt_number=1`).Scan(&response))
	require.Equal(t, "answer", response)
	require.NoError(t, writer.QueryRowContext(t.Context(), `SELECT count(*) FILTER(WHERE kind='input_sent'),
 count(*) FILTER(WHERE kind IN ('submission_failed','steering_failed')) FROM session_events`).Scan(&inputs, &failures))
	require.Equal(t, 3, inputs)
	require.Equal(t, 3, failures)
}

// TestOpenUpgradesWorkflowActivity preserves the actual journal, not a reconstruction from run revisions.
func TestOpenUpgradesWorkflowActivity(t *testing.T) {
	t.Parallel()
	// Arrange an assignment, a replacement, a successor with a missed exit mirror, and later execution.
	dir := t.TempDir()
	writer := openMigrationDB(t, dir)
	provider, err := goose.NewProvider(
		goose.DialectSQLite3, writer, os.DirFS("../sqlite/migrations"), goose.WithDisableGlobalRegistry(true),
	)
	require.NoError(t, err)
	_, err = provider.UpTo(t.Context(), 6)
	require.NoError(t, err)
	seedOrchestrator(t, writer, "orch-1", mo.None[string]())
	seedOperatorSession(t, writer, "sf-1", "owner", "/project", execution.Suspended, time.Unix(20, 0))
	const seed = `UPDATE sessions SET last_event_seq=5, execution_revision=3;
 INSERT INTO workflow_runs(id,workflow_id,session_id,initiator,cwd,physical_cwd,definition_json,route_json,
 visited_json,stage_id,revision,status,created_at_ms,updated_at_ms,successor_id) VALUES
 ('next','two','sf-1','owner','/project','/project','{}','[]','{}','b',2,'exited',40,60,NULL),
 ('run','one','sf-1','owner','/project','/project','{}','[]','{}','a',2,'replaced',10,40,'next');
 INSERT INTO workflow_events(run_id,revision,kind,workflow_id,to_stage_id,to_stage_summary,created_at_ms)
 VALUES ('run',1,'initial_workflow','one','a','A',10), ('next',1,'activate','two','b','B',40);
 INSERT INTO workflow_events(run_id,revision,kind,workflow_id,from_stage_id,from_stage_summary,reason,created_at_ms)
 VALUES ('next',2,'exit','two','b','B','missed mirror',60);
 INSERT INTO workflow_events(run_id,revision,kind,workflow_id,from_stage_id,from_stage_summary,successor_id,
 successor_workflow_id,successor_stage_id,successor_stage_summary,created_at_ms)
 VALUES ('run',2,'replace','one','a','A','next','two','b','B',40);
 INSERT INTO session_events VALUES
 ('sf-1',1,1,'session_created','{}',12),
 ('sf-1',2,1,'workflow','{"is_error":false,"workflow":{"run_id":"run","workflow_id":"one","revision":1,
 "kind":"initial_workflow","to":{"id":"a","summary":"A"},"created_at":"1970-01-01T00:00:00.010123456Z"}}',12),
 ('sf-1',3,2,'output','{"text":"before"}',30),
 ('sf-1',4,2,'workflow','{"is_error":false,"workflow":{"run_id":"run","workflow_id":"one","revision":2,
 "kind":"replace","from":{"id":"a","summary":"A"},"successor_id":"next","successor_workflow_id":"two",
 "successor_stage":{"id":"b","summary":"B"},"created_at":"1970-01-01T00:00:00.04Z"}}',40),
 ('sf-1',5,2,'output','{"text":"after"}',50)`
	_, err = writer.ExecContext(t.Context(), seed)
	require.NoError(t, err)

	// Act with a mismatched canonical event.
	_, err = writer.ExecContext(t.Context(), `UPDATE workflow_events SET successor_stage_summary='wrong'
 WHERE run_id='run' AND revision=2`)
	require.NoError(t, err)
	require.ErrorContains(t, refusedOpen(t, dir), "CHECK constraint failed")

	// Assert the failed conversion retained both mirrors and left the migration unapplied.
	const countMirrors = `SELECT count(*) FROM session_events WHERE kind='workflow'`
	var count int
	require.NoError(t, writer.QueryRowContext(t.Context(), countMirrors).Scan(&count))
	require.Equal(t, 2, count)
	require.Len(t, readHistory(t, writer), 7)
	_, err = writer.ExecContext(t.Context(), `UPDATE workflow_events SET successor_stage_summary='B'
 WHERE run_id='run' AND revision=2`)
	require.NoError(t, err)

	// Act through normal startup and resume paging from the original cursor.
	db, err := dbstate.New(t.Context(), dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	repo := store.New(db, nil)
	queries := inspection.New(db.Reader)
	boundary, err := queries.FindHistoryBoundary(t.Context(), "sf-1", operator.Scope{})
	require.NoError(t, err)
	require.Equal(t, int64(5), boundary.MustGet())
	page, err := queries.ReadEventPage(t.Context(), operator.EventQuery{
		ID:    "sf-1",
		After: 1,
		Upper: 5,
		Limit: 4,
	})

	// Assert both clocks, original prompt numbers, replacement details and adjacent execution facts survive.
	require.NoError(t, err)
	require.Len(t, page, 4)
	for i, event := range page {
		require.Equal(t, int64(i+2), event.Seq)
	}
	require.EqualValues(t, 1, page[0].PromptNumber)
	require.Equal(t, time.UnixMilli(12).UTC(), page[0].CreatedAt)
	require.Equal(t, time.Unix(0, 10123456).UTC(), page[0].Facts.Workflow.MustGet().CreatedAt)
	require.Equal(t, mo.Some(false), page[0].Facts.Failed)
	require.Equal(t, "before", page[1].Facts.Text.MustGet())
	require.EqualValues(t, 2, page[2].PromptNumber)
	replaced := page[2].Facts.Workflow.MustGet()
	require.Equal(t, "next", replaced.SuccessorID.MustGet())
	require.Equal(t, "B", replaced.SuccessorStage.MustGet().Summary)
	require.Equal(t, "after", page[3].Facts.Text.MustGet())
	require.NoError(t, writer.QueryRowContext(t.Context(), countMirrors).Scan(&count))
	require.Zero(t, count)
	require.NoError(t, writer.QueryRowContext(t.Context(), `SELECT count(*) FROM workflow_events`).Scan(&count))
	require.Equal(t, 4, count)

	// Act by committing another execution update over the migrated cursor.
	views, err := queries.ReadSessions(t.Context(), "orch-1", "sf-1")
	require.NoError(t, err)
	require.Len(t, views, 1)
	require.EqualValues(t, 3, views[0].Version.Revision)
	update := inputUpdate(views[0])
	update.Event = execution.CheckpointSaved
	update.View.Attempt = views[0].Attempt
	cursor, err := repo.CommitTurn(t.Context(), update)

	// Assert the absent exit mirror did not consume a historical position.
	require.NoError(t, err)
	require.EqualValues(t, 6, cursor)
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
	token := issueCredential(t, registration.New(recovered))

	// Assert that Goose applied each migration once and that allocation starts at the first owner.
	requireAppliedMigrations(t, readHistory(t, db))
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
	writeErr := registration.New(repo).CreateOrchestrator(t.Context(), owner)
	var count int
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM orchestrators`).Scan(&count))
	_, err = db.ExecContext(t.Context(), `DROP TRIGGER reject_owner`)
	require.NoError(t, err)
	retryErr := registration.New(repo).CreateOrchestrator(t.Context(), owner)

	// Assert the deferred constraint cause, no failed row, and no consumed allocation.
	require.ErrorContains(t, writeErr, "commit SQLite write")
	require.ErrorContains(t, writeErr, "FOREIGN KEY constraint failed")
	require.Zero(t, count)
	require.NoError(t, retryErr)
	requireOwner(t, db, owner.TokenHash, "orch-1")
}

// TestOpenUpgradesMaster026ToWorkStages027 upgrades a master v026 DB, preserving tool_background and seeding stages.
func TestOpenUpgradesMaster026ToWorkStages027(t *testing.T) {
	t.Parallel()
	// Arrange a database migrated through master's 026_tool_background.sql with a flagged background event.
	dir := t.TempDir()
	writer := openMigrationDB(t, dir)
	provider, err := goose.NewProvider(
		goose.DialectSQLite3, writer, os.DirFS("../sqlite/migrations"), goose.WithDisableGlobalRegistry(true),
	)
	require.NoError(t, err)
	_, err = provider.UpTo(t.Context(), 26)
	require.NoError(t, err)
	seedOrchestrator(t, writer, "orch-1", mo.None[string]())
	const seedBackground = `INSERT INTO managed_chats(orchestrator_id,configuration) VALUES('orch-1','Review');
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES('orch-1','{}',1,1,'ready');
 INSERT INTO managed_attempts(owner,id,delivery) VALUES('orch-1',1,'acknowledged');
 INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,body,tool_background)
 VALUES(1,'orch-1',1,'tool_call','bg-1','launch',1);`
	_, err = writer.ExecContext(t.Context(), seedBackground)
	require.NoError(t, err)

	// Act by opening the database through normal startup so 027_work_stages.sql applies automatically.
	repo, err := dbstate.New(t.Context(), dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, repo.Close()) })

	// Assert full 0..27 migration history, preserved tool_background flag, and seeded stages.
	requireAppliedMigrations(t, readHistory(t, writer))
	var backgroundFlag int
	require.NoError(t, writer.QueryRowContext(
		t.Context(), `SELECT tool_background FROM managed_events WHERE id=1`,
	).Scan(&backgroundFlag))
	require.Equal(t, 1, backgroundFlag)
	var stageCount int
	require.NoError(t, writer.QueryRowContext(t.Context(), `SELECT count(*) FROM work_stages`).Scan(&stageCount))
	require.Equal(t, 4, stageCount)

	// Act by assigning a seeded stage to the upgraded root and then deleting that stage.
	require.NoError(t, repo.Transact(t.Context(), func(tx *sql.Tx) error {
		if _, execErr := tx.ExecContext(
			t.Context(), `UPDATE orchestrators SET work_stage_id='research' WHERE id='orch-1'`,
		); execErr != nil {
			return execErr
		}
		_, execErr := tx.ExecContext(t.Context(), `DELETE FROM work_stages WHERE id='research'`)
		return execErr
	}))

	// Assert ON DELETE SET NULL clears the root assignment without removing the orchestrator.
	var stageID sql.NullString
	require.NoError(t, repo.Reader.QueryRowContext(
		t.Context(), `SELECT work_stage_id FROM orchestrators WHERE id='orch-1'`,
	).Scan(&stageID))
	require.False(t, stageID.Valid)
}

// TestOpenUpgrades28ToSharedSettings29 verifies the settings schema on an existing database.
func TestOpenUpgrades28ToSharedSettings29(t *testing.T) {
	t.Parallel()
	// Arrange a v28 database with the existing migration fixtures.
	dir := t.TempDir()
	writer := openMigrationDB(t, dir)
	provider, err := goose.NewProvider(
		goose.DialectSQLite3, writer, os.DirFS("../sqlite/migrations"), goose.WithDisableGlobalRegistry(true),
	)
	require.NoError(t, err)
	_, err = provider.UpTo(t.Context(), 28)
	require.NoError(t, err)
	seedOrchestrator(t, writer, "existing", mo.None[string]())

	// Act by reopening through the normal startup migrations.
	db, err := dbstate.New(t.Context(), dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	// Assert migration history, existing data, and the new table's constraints.
	requireAppliedMigrations(t, readHistory(t, writer))
	var existing string
	require.NoError(
		t,
		db.Reader.QueryRowContext(t.Context(), `SELECT id FROM orchestrators WHERE id = 'existing'`).Scan(&existing),
	)
	require.Equal(t, "existing", existing)
	const insert = `INSERT INTO shared_settings(scope, project_key, namespace, payload_json, updated_at_ms)
 VALUES(?, ?, ?, ?, 1)`
	_, err = writer.ExecContext(t.Context(), insert, "global", "", "test", `{}`)
	require.NoError(t, err)
	_, err = writer.ExecContext(t.Context(), insert, "project", "p", "test", `{"flag":false}`)
	require.NoError(t, err)
	for _, args := range [][]any{
		{"global", "", "test", `{}`},
		{"other", "", "test", `{}`},
		{"global", "p", "test", `{}`},
		{"project", " ", "test", `{}`},
		{"global", "", " ", `{}`},
		{"global", "", "array", `[]`},
		{"global", "", "invalid", `{`},
	} {
		_, err = writer.ExecContext(t.Context(), insert, args...)
		var sqliteErr *sqlite.Error
		require.ErrorAs(t, err, &sqliteErr, "%v", args)
		require.Contains(t, sqliteErr.Error(), "constraint failed", "%v", args)
	}
}
