//go:build integration

package sqlite_test

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/repository/sqlite"
)

// TestManagedStopMigration preserves activity, fences and delegated attribution.
func TestManagedStopMigration(t *testing.T) {
	t.Parallel()
	// Arrange a populated database before managed attribution.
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
	_, err = provider.UpTo(ctx, 41)
	require.NoError(t, err)
	const seed = `INSERT INTO orchestrators(id,token_hash,initialized_at_ms,physical_cwd)
 VALUES ('orch_keep','tok1',10,'/tmp/repo');
 INSERT INTO managed_chats(orchestrator_id,configuration)
 VALUES ('orch_keep','coding');
 INSERT INTO sessions(id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,
 description,status,prompt_number,last_event_seq,handler_id,installed_version,created_at_ms,updated_at_ms,
 last_activity_at_ms,launch_settings_json,driver_launch_json)
 VALUES ('sess_keep','orch_keep','local','','','','','','/tmp/repo','','finished',1,1,'','',10,10,10,'{}','{}');
 INSERT INTO execution_attempts(session_id,attempt_id,prompt_number,phase,stopped_by)
 VALUES ('sess_keep',1,1,'stopped','parent');
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status)
 VALUES ('orch_keep','{}',12,4,'released');
 INSERT INTO managed_attempts(owner,id,delivery,outcome) VALUES
 ('orch_keep',1,'acknowledged','completed'),('orch_keep',2,'uncertain','failed'),
 ('orch_keep',3,'returned','returned'),('orch_keep',4,'acknowledged','stopped');
 INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,outcome)
 VALUES (17,'orch_keep',4,'turn_finished','end','stopped');
 INSERT INTO session_activity(cursor,task_id,managed_event,created_at_ms) VALUES(31,'orch_keep',17,12);
 INSERT INTO managed_operations(id,kind,target,digest,owner,epoch,disposition)
 VALUES ('op','stop','orch_keep','digest','orch_keep',2,'stopping'),
 ('child','stop','sess_keep','child-digest','orch_keep',2,'stopping');
 INSERT INTO stop_members(operation,id,name,epoch,attempt,owner,local_id,preparing,disposition,stopped_by)
 VALUES ('child','sess_keep','worker',2,1,'orch_keep','local',0,'stopped','user');
 INSERT INTO stop_exclusions(operation,id)
 VALUES ('op','orch_keep'),('child','sess_keep');`
	_, err = legacy.ExecContext(ctx, seed)
	require.NoError(t, err)
	require.NoError(t, legacy.Close())

	// Act by running startup migrations.
	db, err := sqlite.New(ctx, dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	// Assert only managed stopped attempts acquired attribution.
	var attempts, source string
	const readAttempts = `SELECT group_concat(id||':'||outcome||':'||coalesce(stopped_by,'-') ORDER BY id)
 FROM managed_attempts`
	require.NoError(t, db.Reader.QueryRowContext(ctx, readAttempts).Scan(&attempts))
	require.Equal(t, "1:completed:-,2:failed:-,3:returned:-,4:stopped:user", attempts)
	const retained = `SELECT a.stopped_by FROM sessions s JOIN execution_attempts a ON a.session_id=s.id
 JOIN managed_events e ON e.owner=s.orchestrator_id JOIN session_activity x ON x.managed_event=e.id
 JOIN stop_exclusions f ON f.id=e.owner WHERE s.id='sess_keep' AND e.attempt_id=4 AND e.outcome='stopped'
 AND x.cursor=31 AND e.id=17 AND f.operation='op'`
	require.NoError(t, db.Reader.QueryRowContext(ctx, retained).Scan(&source))
	require.Equal(t, "parent", source)

	// Assert the child fence still identifies the delegated member and its Stop requester.
	const child = `SELECT m.stopped_by FROM managed_operations o
 JOIN stop_members m ON m.operation=o.id AND m.id=o.target AND m.owner=o.owner
 JOIN stop_exclusions x ON x.operation=o.id AND x.id=m.id
 WHERE o.id='child' AND o.owner='orch_keep' AND o.target='sess_keep' AND m.attempt=1`
	require.NoError(t, db.Reader.QueryRowContext(ctx, child).Scan(&source))
	require.Equal(t, "user", source)
}
