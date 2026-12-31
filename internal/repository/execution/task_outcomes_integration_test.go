//go:build integration

package execution_test

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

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

	// Arrange an explicit startup failure followed by a stopped turn from a later launch.
	_, err = writer.ExecContext(ctx, `INSERT INTO managed_events(id,owner,kind,item_id,outcome) VALUES
 (6,'orch-1','observation_lost','open','failed'),(7,'orch-1','turn_finished','stop','stopped');
 INSERT INTO session_activity(cursor,task_id,created_at_ms,managed_event) VALUES(108,'orch-1',8,6),(109,'orch-1',9,7);`)
	require.NoError(t, err)

	// Act once both root outcomes have been recorded.
	marks, err = reader.ListOutcomeRows(ctx)
	// Assert the stop raises attention but does not replace the earlier root failure mark.
	require.NoError(t, err)
	require.Equal(t, []webmonitor.OutcomeRow{{
		ID:              "orch-1",
		ProjectKey:      projectKey,
		GroupIDs:        []string{"grp_a", "grp_b"},
		Cursor:          109,
		AttentionCursor: 109,
		FailureCursor:   mo.Some[int64](108),
	}}, marks)
}
