//go:build integration

package inspection

import (
	"database/sql"
	"math"
	"strings"
	"testing"
	"time"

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
		plan := explainTaskQuery(t, db, taskOutcomeQuery(), outcomeWhitespace)
		// Assert the settlement arm walks only outcome-bearing events.
		require.Contains(t, plan, "SCAN m USING INDEX managed_events_outcome")
	})
	t.Run("activity slices", func(t *testing.T) {
		t.Parallel()
		// Arrange a separate database so ANALYZE does not change the other plan tests' statistics.
		t.Run("empty", func(t *testing.T) {
			t.Parallel()
			slicesDB, err := sqlite.New(t.Context(), t.TempDir())
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, slicesDB.Close()) })
			assertTaskSlicePlans(t, slicesDB)
		})

		// Arrange populated join tables and many managed rows with a sparse non-null journal call key.
		const fixture = `
 WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<64)
 INSERT INTO orchestrators(id,initialized_at_ms,physical_cwd) SELECT 'owner-'||i,1,'/project' FROM n;
 INSERT INTO managed_chats(orchestrator_id,configuration) SELECT id,'Review' FROM orchestrators WHERE id<>'orch-1';
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status)
 SELECT id,'{}',1,1,'working' FROM orchestrators WHERE id<>'orch-1';
 INSERT INTO managed_attempts(owner,id,delivery)
 SELECT id,1,'acknowledged' FROM orchestrators WHERE id<>'orch-1';
 INSERT INTO managed_calls(id,owner,epoch,attempt_id,tool)
 SELECT 'call-'||id,id,0,1,'other' FROM orchestrators WHERE id<>'orch-1';
 WITH RECURSIVE n(i) AS (VALUES(100) UNION ALL SELECT i+1 FROM n WHERE i<1099)
 INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,body)
 SELECT i,'orch-1',1,CASE i%3 WHEN 0 THEN 'text' WHEN 1 THEN 'outgoing_change' ELSE 'steer_admitted' END,i,'output'
 FROM n;
 INSERT INTO session_activity(task_id,created_at_ms,managed_event,visibility)
 SELECT owner,id,id,id%3 FROM managed_events WHERE id>=100;
 ANALYZE;`
		t.Run("analyzed", func(t *testing.T) {
			t.Parallel()
			slicesDB, err := sqlite.New(t.Context(), t.TempDir())
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, slicesDB.Close()) })
			// Discard the connection opened on startup so the reader loads the persisted statistics.
			slicesDB.Reader.SetMaxIdleConns(0)
			seedTaskToolActivity(t, slicesDB, fixture)
			assertTaskSlicePlans(t, slicesDB)
			assertTaskRankPlans(t, slicesDB)
		})
	})
	t.Run("ranks", func(t *testing.T) {
		t.Parallel()
		assertTaskRankPlans(t, db)
	})
}

// assertTaskRankPlans checks the payload-free history and live continuity ranks.
func assertTaskRankPlans(t *testing.T, db *sqlite.Service) {
	t.Helper()
	// Act by planning both the REST ranking and bounded live continuity reads.
	history := explainTaskQuery(t, db, taskCursorsQuery(), "orch-1", false)
	live := explainTaskQuery(t, db, `SELECT count(*) FROM (`+taskCursorCandidates(` AND a.cursor>?3`)+` LIMIT ?4)`,
		"orch-1", true, 0, 201)
	// Assert both use the task index without looking up managed payloads.
	for _, plan := range []string{history, live} {
		require.Contains(t, plan, "SEARCH a USING INDEX task_cursor")
		require.NotContains(t, plan, "managed_events")
		require.NotContains(t, plan, "SEARCH m ")
		require.NotContains(t, plan, "SCAN m ")
	}
}

// assertTaskSlicePlans checks both directions of live and historical reads for indexed lookups.
func assertTaskSlicePlans(t *testing.T, db *sqlite.Service) {
	t.Helper()
	for _, stream := range []bool{false, true} {
		// Act by planning the bounded backward and forward slices on the production driver.
		query := taskSliceQuery(stream)
		previous := explainTaskQuery(t, db, query+taskSlicePrevious, "orch-1", stream, 100, 5)
		following := explainTaskQuery(t, db, query+taskSliceFollowing, "orch-1", stream, 0, 100, 5)
		// Assert neither direction scans a table or builds an automatic index.
		for _, plan := range []string{previous, following} {
			require.NotContains(t, plan, "SCAN ", "stream=%v", stream)
			require.NotContains(t, plan, "AUTOMATIC", "stream=%v", stream)
			require.Regexp(t, `(?m)^SEARCH call_start USING INDEX [^\n]+\(call_id=\? AND phase=\?\)$`, plan)
			require.Contains(t, plan, "SEARCH eff USING INTEGER PRIMARY KEY (rowid=?) LEFT-JOIN")
			if stream {
				require.Contains(t, plan, "SEARCH k USING INDEX managed_tools")
			}
		}
	}
}

// TestTaskLiveToolEvidence verifies isolated observations read only background evidence known at their own event.
func TestTaskLiveToolEvidence(t *testing.T) {
	t.Parallel()
	// Arrange an original call, a later background marker, and a completion without its own background flag.
	db, err := sqlite.New(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	seedTaskToolActivity(t, db, "")
	repo := New(db.Reader)

	// Act by reading only the original call from a database that already contains the marker.
	early, status, err := repo.ReadTaskActivity(t.Context(), "orch-1", 0, 1, 200)
	// Assert the marker is not visible in an earlier observation.
	require.NoError(t, err)
	require.Equal(t, webmonitor.TaskActivityOK, status)
	require.Equal(t, []int64{10}, activityCursors(early))
	require.False(t, early.Rows[0].Chat.MustGet().ToolBackground)

	// Act by resuming after the marker and reading a native result and a journaled diagnostic result.
	live, status, err := repo.ReadTaskActivity(t.Context(), "orch-1", 20, 10, 200)
	// Assert the native result carries the original anchor and background evidence but keeps its own cursor.
	require.NoError(t, err)
	require.Equal(t, webmonitor.TaskActivityOK, status)
	require.Equal(t, []int64{30, 50}, activityCursors(live))
	require.EqualValues(t, 10, live.Rows[0].ToolFirstCursor)
	require.True(t, live.Rows[0].Chat.MustGet().ToolBackground)
	// Assert the indexed journal lookup still supplies the diagnostic result's duration.
	result := live.Rows[1]
	require.Equal(t, "diagnostic", result.Chat.MustGet().Diagnostic)
	require.Equal(t, time.UnixMilli(4000).UTC(), result.CreatedAt)
	require.Equal(t, time.Second, result.CompletedAt.MustGet().Sub(result.CreatedAt))
}

// seedTaskToolActivity inserts the invocation, background, settlement and journal facts shared by the tests.
func seedTaskToolActivity(t *testing.T, db *sqlite.Service, extra string) {
	t.Helper()
	const fixture = `
 INSERT INTO orchestrators(id,initialized_at_ms,physical_cwd) VALUES ('orch-1',1,'/project');
 INSERT INTO managed_chats(orchestrator_id,configuration) VALUES ('orch-1','Review');
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES ('orch-1','{}',1,1,'working');
 INSERT INTO managed_attempts(owner,id,delivery) VALUES ('orch-1',1,'acknowledged');
 INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,tool_id,tool,tool_background) VALUES
 (1,'orch-1',1,'tool_call','start','native','shell',0),
 (2,'orch-1',1,'tool_call','background','native','shell',1),
 (3,'orch-1',1,'tool_result','completion','native','shell',0);
 INSERT INTO session_activity(cursor,task_id,created_at_ms,managed_event) VALUES
 (10,'orch-1',1000,1),(20,'orch-1',2000,2),(30,'orch-1',3000,3);
 INSERT INTO managed_calls(id,owner,epoch,attempt_id,tool) VALUES ('diagnostic-call','orch-1',0,1,'other');
 INSERT INTO session_activity(cursor,task_id,created_at_ms,call_id,phase,diagnostic) VALUES
 (40,'orch-1',4000,'diagnostic-call','tool_call',NULL),(50,'orch-1',5000,'diagnostic-call','tool_result','diagnostic');`
	require.NoError(t, db.Transact(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), fixture+extra)
		return err
	}))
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
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES ('orch-1','{}',1,2,'working');
 INSERT INTO managed_attempts(owner,id,delivery,outcome,queued,queue_revision) VALUES
 ('orch-1',1,'canceled','stopped',1,NULL),('orch-1',2,'acknowledged',NULL,1,7);
 INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,body) VALUES (1,'orch-1',2,'text','answer','Hello');
 INSERT INTO managed_calls(id,owner,epoch,attempt_id,tool) VALUES ('call','orch-1',0,2,'subagent_wait');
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
 INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,body) VALUES
 (3,'orch-1',1,'ordinary_posted','returned',NULL),
 (4,'orch-1',1,'outgoing_change','','{"origin":"ordinary","attempt_id":1,"returned":true}');
 INSERT INTO session_activity(cursor,task_id,created_at_ms,managed_event,visibility) VALUES
 (65,'orch-1',6,3,2),(66,'orch-1',7,4,1);
 INSERT INTO managed_messages(owner,id,revision,body,pending,accepted_at_ms)
 VALUES ('orch-1',1,1,'ordinary body',0,2);
 INSERT INTO managed_members(owner,attempt_id,position,message_id,item_id) VALUES ('orch-1',2,0,1,'answer');
 INSERT INTO managed_operations(id,kind,target,digest,owner,epoch,attempt_id,item_id,disposition,input,accepted_at_ms)
 VALUES ('queued','queue','orch-1','','orch-1',1,NULL,1,'done',NULL,2),
 ('edit','edit','orch-1','','orch-1',1,NULL,1,'done',NULL,NULL),
 ('answer','steer','orch-1','','orch-1',1,2,NULL,'done','correction body',3);
 INSERT INTO managed_events(id,owner,attempt_id,kind,item_id) VALUES
 (5,'orch-1',2,'ordinary_posted','answer'),(6,'orch-1',2,'steer_posted','answer');
 INSERT INTO session_activity(cursor,task_id,created_at_ms,managed_event) VALUES
 (75,'orch-1',50,5),(76,'orch-1',60,6);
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
	require.Equal(t, []int64{10, 20, 30, 50, 70, 75, 76}, cursors)
	require.Equal(t, cursors, activityCursors(rest))
	require.Equal(t, []int64{10, 20, 30, 40, 50, 66, 70, 75, 76}, activityCursors(live))
	require.True(t, live.Rows[0].ActiveManagedRoot)
	require.False(t, live.Rows[6].ActiveManagedRoot)
	require.True(t, live.Rows[5].OutgoingChange.MustGet().Returned)
	ordinary, steer := &rest.Rows[5], &rest.Rows[6]
	require.Equal(t, "queued", ordinary.Outgoing.OperationID)
	require.EqualValues(t, 7, ordinary.Outgoing.QueueRevision)
	require.Equal(t, ordinary.Outgoing.QueueRevision, live.Rows[7].Outgoing.QueueRevision)
	require.Zero(t, steer.Outgoing.QueueRevision)
	require.Equal(t, "ordinary body", ordinary.Chat.MustGet().Text)
	require.EqualValues(t, 2, ordinary.Outgoing.AcceptedAt.MustGet().UnixMilli())
	require.Equal(t, "correction body", steer.Chat.MustGet().Text)
	require.EqualValues(t, 3, steer.Outgoing.AcceptedAt.MustGet().UnixMilli())

	// Act by reading the folded spans for the task.
	require.NoError(t, repo.WithReadSnapshot(t.Context(), func(read webmonitor.SessionReadSnapshot) error {
		spans, err := read.ReadTaskItemSpans(t.Context(), id)
		// Assert posted prompts do not contribute to spans even with a shared raw ID.
		require.NoError(t, err)
		require.Empty(t, spans)
		return nil
	}))

	// Act by looking up the exact suppressed ordinary cursor.
	require.NoError(t, repo.WithReadSnapshot(t.Context(), func(read webmonitor.SessionReadSnapshot) error {
		returned, err := read.ReadReturnedAttempt(t.Context(), id, 66)
		// Assert the exact suppressed cursor proves a return.
		require.NoError(t, err)
		require.EqualValues(t, 1, returned.MustGet())

		// Act by looking up the next cursor.
		unrelated, err := read.ReadReturnedAttempt(t.Context(), id, 67)
		// Assert a neighboring cursor cannot prove a return.
		require.NoError(t, err)
		require.True(t, unrelated.IsNone())
		return nil
	}))

	for _, tc := range []struct {
		after  int64
		maxGap int
		want   webmonitor.TaskActivityStatus
	}{
		{after: 0, maxGap: 9, want: webmonitor.TaskActivityOK},
		{after: 0, maxGap: 8, want: webmonitor.TaskActivityGap},
		{after: 60, maxGap: 4, want: webmonitor.TaskActivityOK}, // Child output is owned but not replayable.
		{after: 61, maxGap: 6, want: webmonitor.TaskActivityGap},
	} {
		// Act by reading activity with a cursor and replay cap.
		_, status, err := repo.ReadTaskActivity(t.Context(), id, tc.after, 0, tc.maxGap)
		// Assert each replay status is distinct from deletion.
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
