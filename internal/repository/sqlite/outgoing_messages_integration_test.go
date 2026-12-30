//go:build integration

package sqlite_test

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/infra/projectdir"
	store "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	"github.com/n-r-w/subfleet/internal/usecase/execution"
	"github.com/n-r-w/subfleet/internal/usecase/live"
)

// TestOutgoingMessagesMigration preserves legacy positions and backfills interrupted work in order.
func TestOutgoingMessagesMigration(t *testing.T) {
	t.Parallel()
	// Arrange a v033 database with paired and orphaned evidence and two interrupted attempts.
	ctx, dir := t.Context(), t.TempDir()
	legacy, err := sql.Open("sqlite", filepath.Join(dir, "subfleet.db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, legacy.Close()) })
	provider, err := goose.NewProvider(
		goose.DialectSQLite3,
		legacy,
		os.DirFS("migrations"),
		goose.WithDisableGlobalRegistry(true),
	)
	require.NoError(t, err)
	_, err = provider.UpTo(ctx, 33)
	require.NoError(t, err)
	const setup = `INSERT INTO orchestrators(id,initialized_at_ms,physical_cwd,managed_epoch)
 VALUES ('prepare',1,?1,1),('steering',2,?1,1),('dispatch',3,?1,1);
 INSERT INTO managed_chats(orchestrator_id,configuration)
 VALUES ('prepare','test'),('steering','test'),('dispatch','test');
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status)
 VALUES ('prepare','{}',1,1,'working'),('steering','{}',1,1,'working'),('dispatch','{}',1,1,'working');
 INSERT INTO managed_attempts(owner,id,delivery)
 VALUES ('prepare',1,'preparing'),('steering',1,'acknowledged'),('dispatch',1,'dispatching');
 INSERT INTO managed_messages(owner,id,revision,body,pending)
 VALUES ('prepare',1,1,'first',0),('prepare',2,1,'second',0);
 INSERT INTO managed_members(owner,attempt_id,position,message_id,item_id)
 VALUES ('prepare',1,0,2,'first-placement'),('prepare',1,1,1,'second-placement');
 INSERT INTO managed_events(id,owner,attempt_id,kind,item_id)
 VALUES (1,'steering',1,'input_sent','matched'),(2,'steering',1,'turn_accepted','matched'),
 (3,'steering',1,'turn_accepted','orphan'),(4,'steering',1,'turn_steered','earlier'),
 (5,'dispatch',1,'input_sent','in-flight');
 INSERT INTO session_activity(cursor,task_id,caller_id,created_at_ms,managed_event)
 SELECT id,owner,owner,id,id FROM managed_events;
 INSERT INTO managed_operations(id,kind,target,digest,owner,epoch,attempt_id,disposition,input)
 VALUES ('correction','steer','steering','digest','steering',1,1,'admitted','');`
	_, err = legacy.ExecContext(ctx, setup, dir)
	require.NoError(t, err)
	require.NoError(t, legacy.Close())

	// Act by opening the persisted database with the current startup migrations.
	db, err := sqlite.New(ctx, dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	// Assert the old cursors stay in place, paired evidence is suppressed, and backfill uses frozen order.
	const facts = `SELECT group_concat(fact,';') FROM (
 SELECT a.cursor || '/' || e.kind || '/' || e.item_id || '/' || a.visibility AS fact
 FROM session_activity a JOIN managed_events e ON e.id=a.managed_event ORDER BY a.cursor)`
	var got string
	require.NoError(t, db.Reader.QueryRowContext(ctx, facts).Scan(&got))
	require.Equal(
		t,
		"1/input_sent/matched/0;2/turn_accepted/matched/2;3/turn_accepted/orphan/0;4/turn_steered/earlier/0;"+
			"5/input_sent/in-flight/0;6/ordinary_posted/first-placement/0;7/ordinary_posted/second-placement/0;"+
			"8/steer_admitted/correction/2",
		got,
	)
	var authorized bool
	var acceptedAt sql.NullInt64
	const correction = `SELECT write_authorized,accepted_at_ms FROM managed_operations WHERE id='correction'`
	require.NoError(t, db.Reader.QueryRowContext(ctx, correction).Scan(&authorized, &acceptedAt))
	require.True(t, authorized)
	require.False(t, acceptedAt.Valid)

	// Act by running the normal recovery path twice, without launching a provider.
	repo, reads, changes := store.New(db, nil), inspection.New(db.Reader), live.New()
	svc := execution.New(repo, reads, projectdir.New(hostfile.New()), nil, nil, changes, nil)
	svc.ConfigureManaged(execution.ManagedServices{
		Stops:     repo,
		DaemonURL: "",
		Signals:   changes,
		Bindings:  nil,
		Store:     repo,
		Catalog:   nil,
		Workflows: nil,
	})
	require.NoError(t, svc.Restore(ctx))
	require.NoError(t, svc.Restore(ctx))

	// Assert the unsent preparation remains eligible and the uncertain correction is placed only once.
	var delivery string
	require.NoError(
		t,
		db.Reader.QueryRowContext(ctx, `SELECT delivery FROM managed_attempts WHERE owner='prepare'`).Scan(&delivery),
	)
	require.Equal(t, "preparing", delivery)
	_, receipt, err := reads.ReadReceipt(ctx, "correction")
	require.NoError(t, err)
	require.Equal(t, chat.Uncertain, receipt.Disposition)
	require.Equal(t, int64(8), receipt.AdmissionCursor)
	require.Greater(t, receipt.PlacementCursor, receipt.AdmissionCursor)
	require.True(t, receipt.AcceptedAtMS.IsNone())
	require.True(t, receipt.EditRevision.IsNone())
	require.Empty(t, receipt.Text)
	var posted int
	require.NoError(
		t,
		db.Reader.QueryRowContext(ctx, `SELECT count(*) FROM managed_events WHERE kind='steer_posted'`).Scan(&posted),
	)
	require.Equal(t, 1, posted)

	// Assert the legacy ordinary exception points at the original visible write-intent cursor.
	var cursor int64
	var disposition string
	const legacyException = `SELECT json_extract(e.body,'$.target_cursor'),json_extract(e.body,'$.exception.status')
 FROM managed_events e JOIN session_activity a ON a.managed_event=e.id
 WHERE e.owner='dispatch' AND e.kind='outgoing_change' AND a.visibility=1 AND e.outcome IS NULL`
	require.NoError(t, db.Reader.QueryRowContext(ctx, legacyException).Scan(&cursor, &disposition))
	require.Equal(t, int64(5), cursor)
	require.Equal(t, "uncertain", disposition)
}
