//go:build integration

package inspection

import (
	"database/sql"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	"github.com/n-r-w/subfleet/internal/repository/taskroot"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// TestTaskActivityPlans verifies that history ranks, workflow adjacency and outcomes use bounded SQLite lookups.
func TestTaskActivityPlans(t *testing.T) {
	t.Parallel()
	// Arrange the current schema on the production SQLite driver.
	db, err := sqlite.New(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	t.Run("single root", func(t *testing.T) {
		t.Parallel()
		// Act by planning the same scoped metadata lookup, with a live fault ahead of the task bind.
		cte, args := buildFaultOverridesCTE([]webmonitor.FaultOverride{{
			SessionID: "child", Expected: execution.Version{}, Status: execution.Error,
		}})
		plan := explainTaskQuery(t, db, "WITH RECURSIVE "+cte+taskNavigation(taskroot.SingleRootCTE, "task_members"),
			append(args, "orch-1")...)
		// Assert both root sources and workflow membership start at indexed task keys.
		require.Contains(t, plan, "SEARCH o USING INDEX")
		require.Contains(t, plan, "SEARCH r USING INDEX")
		require.NotContains(t, plan, "SCAN task_owners")
	})
	t.Run("downward sessions", func(t *testing.T) {
		t.Parallel()
		// Act by planning the descendants of one root.
		plan := explainTaskQuery(t, db, taskSessionsQuery(), "orch-1")
		// Assert child registrations are probed by the parent index rather than through global lineage.
		require.Contains(t, plan, "registrations_by_parent")
		require.NotContains(t, plan, "lineage")
	})
	t.Run("outcomes", func(t *testing.T) {
		t.Parallel()
		// Act by planning the outcome projection.
		plan := explainTaskQuery(t, db, taskOutcomeQuery, outcomeWhitespace)
		// Assert the settlement arm walks only outcome-bearing events.
		require.Contains(t, plan, "SCAN m USING INDEX managed_events_outcome")
	})
	t.Run("adjacency", func(t *testing.T) {
		t.Parallel()
		// Act by planning a bounded forward activity slice.
		plan := explainTaskQuery(t, db, taskSliceQuery(false)+taskSliceFollowing, "orch-1", true, 0, 100, 5)
		// Assert the effect join uses a single rowid, not a nested scan across the task.
		require.Contains(t, plan, "SEARCH eff USING INTEGER PRIMARY KEY (rowid=?) LEFT-JOIN")
	})
	t.Run("ranks", func(t *testing.T) {
		t.Parallel()
		// Act by planning the REST cursor ranking query.
		plan := explainTaskQuery(t, db, taskCursorsQuery(), "orch-1", false)
		// Assert cursors come from the task index without looking up managed payloads.
		require.Contains(t, plan, "SEARCH a USING INDEX task_cursor")
		require.NotContains(t, plan, "SEARCH m ")
		require.NotContains(t, plan, "SCAN m ")
	})
}

// TestTaskActivityCursorParity checks that the REST ranker and both body readers agree on mixed activity.
func TestTaskActivityCursorParity(t *testing.T) {
	t.Parallel()
	// Arrange managed output, a verified journaled call, a standalone workflow event, and direct child history.
	const id = "orch-1"
	db, err := sqlite.New(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	const fixture = `
 INSERT INTO orchestrators(id,initialized_at_ms,physical_cwd) VALUES ('orch-1',1,'/project');
 INSERT INTO managed_chats(orchestrator_id,configuration) VALUES ('orch-1','Review');
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES ('orch-1','{}',1,1,'working');
 INSERT INTO managed_attempts(owner,id,delivery) VALUES ('orch-1',1,'acknowledged');
 INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,body) VALUES (1,'orch-1',1,'text','answer','Hello');
 INSERT INTO managed_calls(id,owner,epoch,attempt_id,tool) VALUES ('call','orch-1',0,1,'subagent_wait');
 INSERT INTO workflow_runs(id,workflow_id,initiator,cwd,physical_cwd,definition_json,route_json,visited_json,
 stage_id,revision,status,created_at_ms,updated_at_ms,orchestrator_id)
 VALUES ('run','flow','orch-1','/project','/project','{}','[]','{}','plan',1,'active',1,1,'orch-1');
 INSERT INTO workflow_events(run_id,revision,kind,workflow_id,to_stage_id,to_stage_summary,created_at_ms)
 VALUES ('run',1,'activate','flow','plan','Plan',1);
 INSERT INTO sessions(id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,
 description,status,prompt_number,last_event_seq,handler_id,installed_version,created_at_ms,updated_at_ms,
 last_activity_at_ms,launch_settings_json,driver_launch_json)
 VALUES ('sf-1','orch-1','sf-1','worker','local','pi_rpc','owner','/project','/project','child',
 'running',1,2,'h','1',1,2,2,'{}','{}');
 INSERT INTO session_events VALUES ('sf-1',1,1,'turn_accepted','{"prompt":"child task"}',1),
 ('sf-1',2,1,'output','{"kind":"text","text":"child output"}',2);
 INSERT INTO session_activity(cursor,task_id,created_at_ms,managed_event) VALUES (10,'orch-1',1,1);
 INSERT INTO session_activity(cursor,task_id,created_at_ms,call_id,phase)
 VALUES (20,'orch-1',2,'call','tool_call'),(40,'orch-1',4,'call','tool_result');
 INSERT INTO session_activity(cursor,task_id,created_at_ms,run_id,revision,workflow_subms_ns)
 VALUES (30,'orch-1',3,'run',1,0);
 INSERT INTO session_activity(cursor,task_id,caller_id,session_id,seq)
 VALUES (50,'orch-1','orch-1','sf-1',1),(60,'orch-1','orch-1','sf-1',2);
 INSERT INTO orchestrators(id,initialized_at_ms,physical_cwd,parent_session_id) VALUES ('nested',2,'/project','sf-1');
 INSERT INTO managed_chats(orchestrator_id,configuration) VALUES ('nested','Review');
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES ('nested','{}',1,1,'working');
 INSERT INTO managed_attempts(owner,id,delivery) VALUES ('nested',1,'acknowledged');
 INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,body) VALUES (2,'nested',1,'text','answer','Nested text');
 INSERT INTO session_activity(cursor,task_id,created_at_ms,managed_event) VALUES (70,'orch-1',5,2);
 INSERT INTO orchestrators(id,initialized_at_ms,physical_cwd) VALUES ('peer',1,'/project'),('cycle',1,'/unrelated');
 INSERT INTO managed_chats(orchestrator_id,configuration) VALUES ('peer','Review');
 INSERT INTO sessions(id,orchestrator_id,local_session_id,agent,backend,driver,initiator,cwd,physical_cwd,
 description,status,prompt_number,last_event_seq,handler_id,installed_version,created_at_ms,updated_at_ms,
 last_activity_at_ms,launch_settings_json,driver_launch_json)
 SELECT 'nested-session','nested','nested-local',agent,backend,driver,initiator,'/different','/different',
 description,status,0,0,handler_id,installed_version,3,3,3,'{}','{}' FROM sessions WHERE id='sf-1'
 UNION ALL
 SELECT 'cycle-session','cycle','cycle-local',agent,backend,driver,initiator,'/unrelated','/unrelated',
 description,status,0,0,handler_id,installed_version,4,4,4,'{}','{}' FROM sessions WHERE id='sf-1';
 UPDATE orchestrators SET parent_session_id='cycle-session' WHERE id='cycle';`
	require.NoError(t, db.Transact(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), fixture)
		return err
	}))
	repo := New(db.Reader)

	// Act by ranking the snapshot, reading the same REST window, and draining live activity.
	var cursors []int64
	var rest webmonitor.ActivityPage
	require.NoError(t, repo.WithReadSnapshot(t.Context(), func(s webmonitor.SessionReadSnapshot) error {
		cursors, err = s.ReadTaskCursors(t.Context(), id)
		if err != nil {
			return err
		}
		rest, err = s.ReadTaskBatch(t.Context(), webmonitor.TaskBatch{
			ID:        id,
			Boundary:  0,
			Through:   math.MaxInt64,
			Limit:     10,
			Direction: webmonitor.Forward,
			Evidence:  nil,
		})
		return err
	}))
	live, status, err := repo.ReadTaskActivity(t.Context(), id, 0, 10, 200)

	// Assert the same ordering and eligibility except for the verified result phase, which only live replays.
	require.NoError(t, err)
	require.Equal(t, webmonitor.TaskActivityOK, status)
	require.Equal(t, []int64{10, 20, 30, 50, 70}, cursors)
	require.Equal(t, cursors, activityCursors(rest))
	require.Equal(t, []int64{10, 20, 30, 40, 50, 70}, activityCursors(live))
	require.True(t, live.Rows[0].ActiveManagedRoot)
	require.False(t, live.Rows[5].ActiveManagedRoot)

	// Act and assert: both sides of the cap and an invalid source cursor are distinct from deletion.
	for _, tc := range []struct {
		after  int64
		maxGap int
		want   webmonitor.TaskActivityStatus
	}{
		{after: 0, maxGap: 6, want: webmonitor.TaskActivityOK},
		{after: 0, maxGap: 5, want: webmonitor.TaskActivityGap},
		{after: 60, maxGap: 1, want: webmonitor.TaskActivityOK}, // Child output is owned but not replayable.
		{after: 61, maxGap: 6, want: webmonitor.TaskActivityGap},
	} {
		_, status, err := repo.ReadTaskActivity(t.Context(), id, tc.after, 0, tc.maxGap)
		require.NoError(t, err)
		require.Equal(t, tc.want, status)
	}

	// Act by reading the scoped task with an unrelated live fault bind and a separate matching project root.
	var task webmonitor.TaskRecord
	var origins []webmonitor.CheckoutOrigin
	require.NoError(t, repo.WithReadSnapshot(t.Context(), func(read webmonitor.SessionReadSnapshot) error {
		var found bool
		var readErr error
		task, found, readErr = read.ReadTask(t.Context(), webmonitor.TaskRead{
			ID: id,
			Faults: []webmonitor.FaultOverride{{
				SessionID: "cycle-session", Expected: execution.Version{}, Status: execution.Error,
			}},
		})
		require.NoError(t, readErr)
		require.True(t, found)
		origins, readErr = read.ReadCheckoutOrigins(t.Context(), "", "/project")
		return readErr
	}))
	// Assert nested sessions inherit the direct ancestor's project and unrelated cycles stay outside the task.
	require.Len(t, task.Sessions, 2)
	require.Equal(t, "sf-1", task.Sessions[0].View.ID)
	require.Equal(t, "nested-session", task.Sessions[1].View.ID)
	require.Equal(t, "/project", task.Sessions[1].ProjectDir)
	require.Len(t, origins, 2)

	// Act by archiving the managed root before opening a fresh live read of its history.
	require.NoError(t, db.Transact(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), "UPDATE orchestrators SET archived_at_ms=1000 WHERE id=?", id)
		return err
	}))
	archived, status, err := repo.ReadTaskActivity(t.Context(), id, 0, 10, 200)

	// Assert archived output remains readable but cannot advance attention.
	require.NoError(t, err)
	require.Equal(t, webmonitor.TaskActivityOK, status)
	require.Equal(t, activityCursors(live), activityCursors(archived))
	require.False(t, archived.Rows[0].ActiveManagedRoot)
}

// activityCursors extracts the observed row positions in read order.
func activityCursors(page webmonitor.ActivityPage) []int64 {
	cursors := make([]int64, len(page.Rows))
	for i := range page.Rows {
		cursors[i] = page.Rows[i].Cursor
	}
	return cursors
}

// explainTaskQuery returns the plan details from the same SQLite driver as the repository.
func explainTaskQuery(t *testing.T, db *sqlite.Service, query string, args ...any) string {
	t.Helper()
	const explain = "EXPLAIN QUERY PLAN "
	rows, err := db.Reader.QueryContext(t.Context(), explain+query, args...)
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	var plan strings.Builder
	for rows.Next() {
		var id, parent, unused int
		var detail string
		require.NoError(t, rows.Scan(&id, &parent, &unused, &detail))
		plan.WriteString(detail)
		plan.WriteByte('\n')
	}
	require.NoError(t, rows.Err())
	return plan.String()
}
