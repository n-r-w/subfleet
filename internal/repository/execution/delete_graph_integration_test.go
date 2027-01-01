//go:build integration

package execution_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	store "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/lifecycle"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	uc "github.com/n-r-w/subfleet/internal/usecase/lifecycle"
)

// deletedGraph seeds a managed chat plus its complete nested session and workflow history.
const deletedGraph = `
 INSERT INTO sequences(name,last_value) VALUES ('orchestrator',9),('session',11);
 INSERT INTO orchestrators(id,token_hash,initialized_at_ms,managed_epoch,physical_cwd,archived_at_ms)
 VALUES ('orch-1','root',1,1,'/main',200);
 INSERT INTO managed_chats(orchestrator_id,configuration) VALUES ('orch-1','fixture');
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES ('orch-1','{}',1,1,'released');
 INSERT INTO managed_attempts(owner,id,delivery,outcome) VALUES ('orch-1',1,'acknowledged','stopped');
 INSERT INTO managed_messages(owner,id,revision,body,pending) VALUES ('orch-1',1,1,'fixture',0);
 INSERT INTO managed_members(owner,attempt_id,position,message_id,item_id) VALUES ('orch-1',1,0,1,'input');
 INSERT INTO managed_image_blobs(owner,part_id,content) VALUES ('orch-1','image',x'1234');
 INSERT INTO managed_operations(id,kind,target,digest,owner,epoch,attempt_id,disposition)
 VALUES ('operation','stop','orch-1','digest','orch-1',1,1,'done');
 INSERT INTO stop_members(operation,id,name,epoch,attempt,owner,local_id,preparing,disposition)
 VALUES ('operation','sf-1','first',0,1,'orch-1','first',0,'stopped');
 INSERT INTO stop_exclusions(operation,id) VALUES ('operation','orch-1');
 INSERT INTO managed_events(id,owner,attempt_id,kind,item_id) VALUES (10,'orch-1',1,'output','response');

 INSERT INTO sessions(id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,description,
 status,outcome,prompt_number,last_event_seq,handler_id,installed_version,created_at_ms,updated_at_ms,
 last_activity_at_ms,turn_started_at_ms,launch_settings_json,driver_launch_json)
 VALUES ('sf-1','orch-1','first','coder','mock','mock','orchestrator','/main','/main','first','suspended','stopped',1,1,
 'first','1',1,1,1,1,'{}','{}');
 INSERT INTO orchestrators(id,token_hash,parent_session_id,initialized_at_ms) VALUES ('orch-2','nested','sf-1',1);
 INSERT INTO sessions(id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,description,
 status,outcome,prompt_number,last_event_seq,handler_id,installed_version,created_at_ms,updated_at_ms,
 last_activity_at_ms,turn_started_at_ms,launch_settings_json,driver_launch_json)
 VALUES ('sf-2','orch-2','second','coder','mock','mock','orchestrator','/main','/main','second','suspended','stopped',
 1,1,'second','1',1,1,1,1,'{}','{}');
 INSERT INTO orchestrators(id,token_hash,parent_session_id,initialized_at_ms) VALUES ('orch-3','deep','sf-2',1);
 INSERT INTO execution_attempts(session_id,attempt_id,prompt_number,phase)
 VALUES ('sf-1',1,1,'acknowledged'),('sf-2',1,1,'acknowledged');
 INSERT INTO turn_results(session_id,prompt_number,outcome,completed_at_ms,duration_ms)
 VALUES ('sf-1',1,'stopped',2,1),('sf-2',1,'stopped',2,1);
 INSERT INTO session_events(session_id,seq,prompt_number,kind,payload_json,created_at_ms)
 VALUES ('sf-1',1,1,'turn_finished','{}',2),('sf-2',1,1,'turn_finished','{}',2);
 INSERT INTO managed_calls(id,owner,epoch,tool,caller_session)
 VALUES ('call','orch-2',0,'subagent_send','sf-1');
 INSERT INTO call_targets(call_id,ordinal,local_id,session_id) VALUES ('call',1,'second','sf-2');
 INSERT INTO workflow_runs(id,workflow_id,initiator,cwd,physical_cwd,definition_json,route_json,visited_json,
 stage_id,revision,status,created_at_ms,updated_at_ms,orchestrator_id,session_id) VALUES
 ('run-1','check','orchestrator','/main','/main','{}','[]','{}','work',1,'active',1,1,'orch-3',NULL),
 ('run-2','check','orchestrator','/main','/main','{}','[]','{}','work',1,'active',1,1,NULL,'sf-2');
 INSERT INTO workflow_events(run_id,revision,kind,workflow_id,created_at_ms)
 VALUES ('run-1',1,'enter','check',1),('run-2',1,'enter','check',1);
 INSERT INTO session_activity(task_id,caller_id,session_id,seq)
 VALUES ('orch-1','orch-1','sf-1',1),('orch-1','orch-2','sf-2',1);
 INSERT INTO session_activity(task_id,caller_id,run_id,revision,created_at_ms,workflow_subms_ns)
 VALUES ('orch-1','orch-3','run-1',1,1,0);
 INSERT INTO session_activity(task_id,caller_id,session_id,seq,run_id,revision,
 prompt_number,created_at_ms,workflow_subms_ns)
 VALUES ('orch-1','orch-2','sf-2',2,'run-2',1,1,1,0);
 UPDATE sessions SET last_event_seq=2 WHERE id='sf-2';
 INSERT INTO session_activity(task_id,caller_id,managed_event,created_at_ms) VALUES ('orch-1','orch-1',10,1);
 INSERT INTO session_activity(task_id,caller_id,call_id,phase,created_at_ms)
 VALUES ('orch-1','orch-2','call','effect',1);
`

// withDeleteDB populates a private migrated database with the delete scenario's rows.
func withDeleteDB(t *testing.T, seed string) *sqlite.Service {
	t.Helper()
	db := store.OpenSeededTestDB(t, t.TempDir())
	writeDeleteFixture(t, db, seed)
	return db
}

// writeDeleteFixture applies a disconnected database mutation at a controlled test boundary.
func writeDeleteFixture(t *testing.T, db *sqlite.Service, statement string) {
	t.Helper()
	require.NoError(t, db.Transact(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), statement)
		return err
	}))
}

// TestDeleteManagedGraph exercises the recursive closure, rejects undrained work, and verifies all dependent tables.
func TestDeleteManagedGraph(t *testing.T) {
	t.Parallel()
	// Arrange an archived managed chat with nested owners, both kinds of run and history in each dependent table.
	db := withDeleteDB(t, deletedGraph)
	repo := lifecycle.New(db, store.New(db, nil))
	ctx := t.Context()
	selection := uc.Selection{
		Task:             "orch-1",
		Project:          "",
		RestoringIDs:     mo.None[[]string](),
		Groups:           projectgroup.Filter{},
		ScopeFingerprint: mo.None[string](),
	}
	admitted, err := uc.AdmitDelete(ctx, repo, selection, false, false, false)
	require.NoError(t, err)
	require.Equal(t, []string{"orch-1"}, admitted.IDs)

	// Act by using SQLite to model a launch reservation that escaped the drain.
	writeDeleteFixture(t, db, `INSERT INTO launch_reservations(id,owner,name) VALUES ('launch','orch-3','starting')`)
	_, err = uc.FinalizeDelete(ctx, repo, admitted, false)

	// Assert that deletion refuses to discard live launch and recovery evidence.
	require.ErrorIs(t, err, branch.ErrFenced)
	var count int
	require.NoError(
		t,
		db.Reader.QueryRowContext(ctx, `SELECT count(*) FROM launch_reservations WHERE id='launch'`).Scan(&count),
	)
	require.Equal(t, 1, count)
	require.NoError(t, db.Reader.QueryRowContext(ctx, `SELECT count(*) FROM sessions`).Scan(&count))
	require.Equal(t, 2, count)

	// Act once drain has removed the launch reservation.
	writeDeleteFixture(t, db, `DELETE FROM launch_reservations WHERE id='launch'`)
	result, err := uc.FinalizeDelete(ctx, repo, admitted, false)

	// Assert exact nested identities, all dependent tables empty, valid constraints, and unchanged sequences.
	require.NoError(t, err)
	require.Equal(t, uc.Deleted{
		TaskIDs:             []string{"orch-1"},
		SessionIDs:          []string{"sf-1", "sf-2"},
		RunIDs:              []string{"run-1", "run-2"},
		ProjectDeleted:      mo.None[string](),
		OrphanedDirectories: []string{"/main"},
	}, result)
	verifyDeletedGraph(t, ctx, db.Reader)
}

// TestLifecycleRejectsUnfinishedBranchStop holds child-only cancellation across both parent admissions.
func TestLifecycleRejectsUnfinishedBranchStop(t *testing.T) {
	t.Parallel()
	// Arrange an active managed root and fence a running descendant without dispatching the stop.
	ctx := t.Context()
	db := withDeleteDB(t, deletedGraph+`
 UPDATE orchestrators SET archived_at_ms=NULL WHERE id='orch-1';
 UPDATE sessions SET status='running',outcome=NULL WHERE id='sf-2';`)
	execution := store.New(db, nil)
	repo := lifecycle.New(db, execution)
	svc := stopService(execution)
	scope, err := svc.InspectBranch(ctx, branch.Target{
		Task:    "orch-1",
		Session: "sf-2",
	})
	require.NoError(t, err)
	_, dispatch, err := svc.Fence(ctx, chat.Intent{
		ID:     "branch-stop",
		Kind:   branch.Stop,
		Target: "sf-2",
		Digest: "reviewed",
	}, scope)
	require.NoError(t, err)
	require.Len(t, dispatch.Members, 1)
	require.NotContains(t, dispatch.Excluded, "orch-1")
	selection := uc.Selection{
		Task:             "orch-1",
		Project:          "",
		RestoringIDs:     mo.None[[]string](),
		Groups:           projectgroup.Filter{},
		ScopeFingerprint: mo.None[string](),
	}

	// Act and assert neither lifecycle mutation admits a concurrent drain or leaves a guard behind.
	_, err = uc.AdmitArchive(ctx, repo, selection, true)
	require.ErrorIs(t, err, branch.ErrFenced)
	_, err = uc.AdmitDelete(ctx, repo, selection, false, true, false)
	require.ErrorIs(t, err, branch.ErrFenced)

	// Act after the interrupt has finished with a retained resource.
	member := dispatch.Members[0]
	require.NoError(t, execution.FinishStopMember(ctx, member, branch.Result{
		ID:          member.ID,
		Name:        member.Name,
		Attempt:     member.Attempt,
		Disposition: branch.Failed,
		StoppedBy:   mo.None[string](),
		Diagnostic:  mo.Some("interrupt failed"),
		Retained:    true,
	}, classifyDrain))
	admitted, err := uc.AdmitArchive(ctx, repo, selection, true)

	// Assert completed failure is retryable and the root can be guarded again.
	require.NoError(t, err)
	require.Equal(t, []string{"orch-1"}, admitted.IDs)
	require.NoError(t, repo.Abort(ctx, admitted))
}

// verifyDeletedGraph asserts the fixture left no dependent data and did not reuse identifiers.
func verifyDeletedGraph(t *testing.T, ctx context.Context, db *sql.DB) {
	t.Helper()
	const remaining = `SELECT
 (SELECT count(*) FROM orchestrators)+(SELECT count(*) FROM sessions)+
 (SELECT count(*) FROM session_activity)+(SELECT count(*) FROM session_events)+
 (SELECT count(*) FROM managed_chats)+(SELECT count(*) FROM managed_conversations)+
 (SELECT count(*) FROM managed_messages)+(SELECT count(*) FROM managed_image_blobs)+
 (SELECT count(*) FROM managed_operations)+(SELECT count(*) FROM managed_attempts)+
 (SELECT count(*) FROM managed_members)+(SELECT count(*) FROM managed_calls)+
 (SELECT count(*) FROM managed_events)+(SELECT count(*) FROM call_targets)+
 (SELECT count(*) FROM workflow_runs)+(SELECT count(*) FROM workflow_events)+
 (SELECT count(*) FROM stop_members)+(SELECT count(*) FROM stop_exclusions)+
 (SELECT count(*) FROM execution_attempts)+(SELECT count(*) FROM turn_results)+
 (SELECT count(*) FROM launch_reservations)`
	var count int
	require.NoError(t, db.QueryRowContext(ctx, remaining).Scan(&count))
	require.Zero(t, count)
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM pragma_foreign_key_check`).Scan(&count))
	require.Zero(t, count)
	require.NoError(
		t,
		db.QueryRowContext(ctx, `SELECT count(*) FROM sequences WHERE (name='orchestrator' AND last_value=9)
 OR (name='session' AND last_value=11)`).Scan(&count),
	)
	require.Equal(t, 2, count)
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM sequences`).Scan(&count))
	require.Equal(t, 2, count)
}
