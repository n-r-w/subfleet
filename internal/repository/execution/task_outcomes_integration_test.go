//go:build integration

package execution_test

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
	store "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// TestManagedTaskOutcomeMarks checks that only root replies and root outcomes raise managed attention.
func TestManagedTaskOutcomeMarks(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	// Arrange a managed root and its delegated session.
	db, writer := openStores(t)
	child := reserveSession(t, store.New(db, nil))
	reader := inspection.New(db.Reader)
	_, err := writer.ExecContext(
		ctx,
		`INSERT INTO managed_chats(orchestrator_id,configuration) VALUES('orch-1','Review');
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES('orch-1','{}',1,1,'working');
 INSERT INTO managed_attempts(owner,id,delivery) VALUES('orch-1',1,'acknowledged');
 INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,body) VALUES
 (1,'orch-1',1,'thinking','thought','Reasoning'),(2,'orch-1',1,'tool_call','tool','Tool body'),
 (3,'orch-1',1,'text','blank',char(9,10,13,32,160,8195));
 INSERT INTO session_activity(cursor,task_id,created_at_ms,managed_event)
 VALUES(101,'orch-1',1,1),(102,'orch-1',2,2),(103,'orch-1',3,3);`,
	)
	require.NoError(t, err)

	// Act before the root has published a reply or any work has settled.
	marks, err := reader.ListOutcomeRows(ctx)
	// Assert thinking, tools and Unicode whitespace do not produce a row.
	require.NoError(t, err)
	require.Empty(t, marks)

	// Arrange a reply followed by a whitespace-only delta and an internal failure.
	_, err = writer.ExecContext(ctx, `INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,body,delta) VALUES
 (4,'orch-1',1,'text','reply','Checking now',1),(5,'orch-1',1,'text','reply',char(10,160),1);
 INSERT INTO session_activity(cursor,task_id,created_at_ms,managed_event) VALUES(104,'orch-1',4,4),(105,'orch-1',5,5);`)
	require.NoError(t, err)
	_, err = writer.ExecContext(ctx, `INSERT INTO session_events VALUES (?1,2,1,'submission_failed','{}',6);
 INSERT INTO session_activity(cursor,task_id,caller_id,session_id,seq) VALUES (106,'orch-1','orch-1',?1,2);`, child.ID)
	require.NoError(t, err)

	// Act after the child settles.
	marks, err = reader.ListOutcomeRows(ctx)
	// Assert only the nonblank reply raises attention, whereas the child advances freshness without an alert.
	require.NoError(t, err)
	projectKey := projectid.Key("", "/physical")
	childMarks := webmonitor.OutcomeRow{
		ID:              "orch-1",
		ProjectKey:      projectKey,
		GroupIDs:        nil,
		Cursor:          106,
		AttentionCursor: 104,
		FailureCursor:   mo.None[int64](),
		AlertCursor:     mo.None[int64](),
	}
	require.Equal(t, []webmonitor.OutcomeRow{childMarks}, marks)

	// Arrange project group memberships for the task's canonical project.
	_, err = writer.ExecContext(
		ctx,
		`INSERT INTO projects(key,name,root_path,explicit,created_at_ms,updated_at_ms)
 VALUES(?1,'Physical','/physical',1,1,1);
 INSERT INTO project_groups(id,name,created_at_ms,updated_at_ms) VALUES('grp_b','Beta',1,1),('grp_a','Alpha',1,1);
 INSERT INTO project_group_memberships(project_key,group_id,created_at_ms) VALUES(?1,'grp_b',1),(?1,'grp_a',1);`,
		projectKey,
	)
	require.NoError(t, err)
	childMarks.GroupIDs = []string{"grp_a", "grp_b"}

	// Arrange the managed root's explicit workflow exit.
	_, err = writer.ExecContext(
		ctx,
		`INSERT INTO workflow_runs(id,workflow_id,initiator,cwd,physical_cwd,definition_json,
 route_json,visited_json,stage_id,revision,status,created_at_ms,updated_at_ms,orchestrator_id)
 VALUES ('root-run','review','orchestrator','/physical','/physical','{}','[]','{}','work',2,'exited',1,7,'orch-1');
 INSERT INTO workflow_events(run_id,revision,kind,workflow_id,created_at_ms) VALUES('root-run',2,'exit','review',7);
 INSERT INTO session_activity(cursor,task_id,caller_id,run_id,revision,created_at_ms,workflow_subms_ns)
 VALUES(107,'orch-1','orch-1','root-run',2,7,0);`,
	)
	require.NoError(t, err)

	// Act after the root exits its workflow.
	marks, err = reader.ListOutcomeRows(ctx)
	// Assert a managed workflow exit advances freshness alone, even at the root.
	require.NoError(t, err)
	childMarks.Cursor = 107
	require.Equal(t, []webmonitor.OutcomeRow{childMarks}, marks)

	// Arrange a failed startup once the chat stops working, followed by a stopped turn from a later launch.
	_, err = writer.ExecContext(ctx, `UPDATE managed_conversations SET status='failed' WHERE owner='orch-1';
 INSERT INTO managed_events(id,owner,kind,item_id,outcome) VALUES
 (6,'orch-1','observation_lost','open','failed');
 INSERT INTO session_activity(cursor,task_id,created_at_ms,managed_event) VALUES(108,'orch-1',8,6);`)
	require.NoError(t, err)

	// Act after the startup failure settles and stops the chat.
	marks, err = reader.ListOutcomeRows(ctx)
	// Assert failed startup raises both failure and terminal alert cursors.
	require.NoError(t, err)
	require.Equal(t, []webmonitor.OutcomeRow{{
		ID:              "orch-1",
		ProjectKey:      projectKey,
		GroupIDs:        []string{"grp_a", "grp_b"},
		Cursor:          108,
		AttentionCursor: 108,
		FailureCursor:   mo.Some[int64](108),
		AlertCursor:     mo.Some[int64](108),
	}}, marks)

	// Arrange a later manual stop that releases the chat.
	_, err = writer.ExecContext(ctx, `UPDATE managed_conversations SET status='released' WHERE owner='orch-1';
 INSERT INTO managed_events(id,owner,kind,item_id,outcome) VALUES
 (7,'orch-1','turn_finished','stop','stopped');
 INSERT INTO session_activity(cursor,task_id,created_at_ms,managed_event) VALUES(109,'orch-1',9,7);`)
	require.NoError(t, err)

	// Act once the manual stop has been recorded.
	marks, err = reader.ListOutcomeRows(ctx)
	// Assert the stop raises quiet attention, keeps the earlier failure mark, and suppresses terminal alerts.
	require.NoError(t, err)
	require.Equal(t, []webmonitor.OutcomeRow{{
		ID:              "orch-1",
		ProjectKey:      projectKey,
		GroupIDs:        []string{"grp_a", "grp_b"},
		Cursor:          109,
		AttentionCursor: 109,
		FailureCursor:   mo.Some[int64](108),
		AlertCursor:     mo.None[int64](),
	}}, marks)
}

// TestTaskOutcomeAlertCursorLifecycle checks terminal alert suppression while working and triggers across root kinds.
func TestTaskOutcomeAlertCursorLifecycle(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	// Arrange a managed chat that finishes turn 1 while queued turn 2 keeps it working,
	// an external session with a delegated failure, and a standalone workflow that exits.
	db, writer := openStores(t)
	s := store.New(db, nil)
	child := reserveSession(t, s)
	reader := inspection.New(db.Reader)
	_, err := writer.ExecContext(
		ctx,
		`INSERT INTO orchestrators(id,initialized_at_ms,physical_cwd) VALUES('managed-1',1,'/managed');
 INSERT INTO managed_chats(orchestrator_id,configuration) VALUES('managed-1','Review');
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES('managed-1','{}',1,2,'working');
 INSERT INTO managed_attempts(owner,id,delivery,outcome) VALUES
 ('managed-1',1,'acknowledged','completed'),
 ('managed-1',2,'preparing',NULL);
 INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,outcome) VALUES
 (1,'managed-1',1,'turn_finished','response','completed');
 INSERT INTO session_activity(cursor,task_id,created_at_ms,managed_event) VALUES(201,'managed-1',1,1);
 INSERT INTO session_events VALUES (?1,2,1,'turn_finished','{"outcome":"failed"}',2);
 INSERT INTO session_activity(cursor,task_id,caller_id,session_id,seq) VALUES (202,'orch-1','orch-1',?1,2);
 INSERT INTO workflow_runs(id,workflow_id,initiator,cwd,physical_cwd,definition_json,
  route_json,visited_json,stage_id,revision,status,created_at_ms,updated_at_ms)
 VALUES ('standalone-1','review','cli','/standalone','/standalone','{}','[]','{}','done',2,'exited',1,3);
 INSERT INTO workflow_events(run_id,revision,kind,workflow_id,created_at_ms) VALUES('standalone-1',2,'exit','review',3);
 INSERT INTO session_activity(cursor,task_id,caller_id,run_id,revision,created_at_ms,workflow_subms_ns)
 VALUES(203,'standalone-1',NULL,'standalone-1',2,3,0);`,
		child.ID,
	)
	require.NoError(t, err)

	// Act while managed-1 still runs its queued follow-up turn.
	marks, err := reader.ListOutcomeRows(ctx)
	// Assert queued continuation suppresses managed alerts while external failure and standalone exit alert.
	require.NoError(t, err)
	managedRow := requireOutcomeRow(t, marks, "managed-1")
	require.Equal(t, int64(201), managedRow.AttentionCursor)
	require.Equal(t, mo.None[int64](), managedRow.AlertCursor)
	orchRow := requireOutcomeRow(t, marks, "orch-1")
	require.Equal(t, mo.Some[int64](202), orchRow.AlertCursor)
	require.Equal(t, mo.Some[int64](202), orchRow.FailureCursor)
	standaloneRow := requireOutcomeRow(t, marks, "standalone-1")
	require.Equal(t, mo.Some[int64](203), standaloneRow.AlertCursor)
	require.Equal(t, mo.None[int64](), standaloneRow.FailureCursor)

	// Arrange an admitted compaction keeping managed-1 busy after turn 2 completes.
	_, err = writer.ExecContext(ctx, `UPDATE managed_conversations SET status=?1 WHERE owner='managed-1';
 INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,outcome) VALUES
 (2,'managed-1',2,'turn_finished','response','completed');
 INSERT INTO session_activity(cursor,task_id,created_at_ms,managed_event) VALUES(204,'managed-1',4,2);
 INSERT INTO managed_operations(id,kind,target,digest,owner,epoch,disposition)
 VALUES('op-compact',?2,'managed-1','d','managed-1',1,?3);`,
		chat.Ready, chat.Compact, chat.Admitted,
	)
	require.NoError(t, err)

	// Act while compaction is still active.
	marks, err = reader.ListOutcomeRows(ctx)
	// Assert active compaction still holds back the terminal alert.
	require.NoError(t, err)
	managedRow = requireOutcomeRow(t, marks, "managed-1")
	require.Equal(t, mo.None[int64](), managedRow.AlertCursor)

	// Arrange compaction completion alongside an admitted native command keeping managed-1 busy.
	_, err = writer.ExecContext(ctx, `UPDATE managed_operations SET disposition=?1 WHERE id='op-compact';
 INSERT INTO managed_operations(id,kind,target,digest,owner,epoch,disposition)
 VALUES('op-native',?2,'managed-1','d','managed-1',1,?3);`,
		chat.Done, chat.Native, chat.Admitted,
	)
	require.NoError(t, err)

	// Act while the native command is still admitted.
	marks, err = reader.ListOutcomeRows(ctx)
	// Assert active native command also holds back the terminal alert through chat.State.HasWork.
	require.NoError(t, err)
	managedRow = requireOutcomeRow(t, marks, "managed-1")
	require.Equal(t, mo.None[int64](), managedRow.AlertCursor)

	// Arrange native command completion so the managed chat has fully stopped working.
	_, err = writer.ExecContext(
		ctx,
		`UPDATE managed_operations SET disposition=?1 WHERE id='op-native';`,
		chat.Done,
	)
	require.NoError(t, err)

	// Act once all work on managed-1 has stopped.
	marks, err = reader.ListOutcomeRows(ctx)
	// Assert the latest completion raises the terminal alert cursor without a failure mark.
	require.NoError(t, err)
	managedRow = requireOutcomeRow(t, marks, "managed-1")
	require.Equal(t, int64(204), managedRow.AttentionCursor)
	require.Equal(t, mo.None[int64](), managedRow.FailureCursor)
	require.Equal(t, mo.Some[int64](204), managedRow.AlertCursor)

	// Arrange a later turn failure on managed-1 that retains a ready handle.
	_, err = writer.ExecContext(ctx, `INSERT INTO managed_attempts(owner,id,delivery,outcome)
 VALUES('managed-1',3,'acknowledged','failed');
 INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,outcome)
 VALUES(3,'managed-1',3,'turn_finished','response','failed');
 INSERT INTO session_activity(cursor,task_id,created_at_ms,managed_event) VALUES(205,'managed-1',5,3);`)
	require.NoError(t, err)

	// Act after the root failure settles.
	marks, err = reader.ListOutcomeRows(ctx)
	// Assert the root failure raises both alert and failure cursors.
	require.NoError(t, err)
	managedRow = requireOutcomeRow(t, marks, "managed-1")
	require.Equal(t, mo.Some[int64](205), managedRow.AlertCursor)
	require.Equal(t, mo.Some[int64](205), managedRow.FailureCursor)
}

// requireOutcomeRow locates an expected outcome row by task ID or fails the test immediately.
func requireOutcomeRow(t *testing.T, marks []webmonitor.OutcomeRow, id string) webmonitor.OutcomeRow {
	t.Helper()
	for _, mark := range marks {
		if mark.ID == id {
			return mark
		}
	}
	t.Fatalf("missing outcome row for task %q", id)
	return webmonitor.OutcomeRow{}
}
