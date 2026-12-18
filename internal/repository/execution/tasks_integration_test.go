//go:build integration

package execution_test

import (
	"os"
	"testing"
	"time"

	"github.com/pressly/goose/v3"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	"github.com/n-r-w/subfleet/internal/usecase/live"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// TestTaskBrowsing upgrades mixed history and browses across repeated registrations, local IDs and worktrees.
func TestTaskBrowsing(t *testing.T) {
	t.Parallel()
	// Arrange an idle ancestor with two registrations, a separate owner and a standalone run without an owner.
	ctx := t.Context()
	dir := t.TempDir()
	db := openMigrationDB(t, dir)
	provider, err := goose.NewProvider(
		goose.DialectSQLite3,
		db,
		os.DirFS("../sqlite/migrations"),
		goose.WithDisableGlobalRegistry(true),
	)
	require.NoError(t, err)
	_, err = provider.UpTo(ctx, 8)
	require.NoError(t, err)
	for _, id := range []string{"orch-1", "orch-2", "empty", "managed"} {
		seedOrchestrator(t, db, id, mo.None[string]())
	}
	for _, id := range []string{"parent", "one", "two", "other"} {
		seedOperatorSession(t, db, id, "orchestrator", "/child", execution.Idle, time.UnixMilli(1))
	}
	for _, id := range []string{"a", "b"} {
		seedOrchestrator(t, db, id, mo.Some("parent"))
	}
	const seed = `UPDATE orchestrators SET physical_cwd='/main',cwd='/main',git_common_dir='/repo/.git' WHERE id='orch-1';
 UPDATE orchestrators SET physical_cwd='/worktree',cwd='/worktree',git_common_dir='/repo/.git',initialized_at_ms=90
 WHERE id='managed';
 UPDATE sessions SET orchestrator_id='a',status='running' WHERE id='one';
 UPDATE sessions SET orchestrator_id='b',status='starting' WHERE id='two';
 UPDATE sessions SET orchestrator_id='orch-2',description='Other' WHERE id='other';
 UPDATE sessions SET description='Parent 100%' WHERE id='parent';
 UPDATE sessions SET local_session_id='sf-1',last_event_seq=1;
 INSERT INTO session_events VALUES ('parent',1,1,'session_created','{}',10), ('one',1,1,'session_created','{}',20),
 ('two',1,1,'session_created','{}',30),('other',1,1,'session_created','{}',40),
 ('parent',2,1,'turn_finished','{"outcome":"failed"}',50),('parent',3,2,'turn_finished','{"outcome":"completed"}',60),
 ('parent',4,2,'session_suspended','{}',70);
 UPDATE sessions SET last_event_seq=4 WHERE id='parent';
 INSERT INTO session_activity(session_id,seq) SELECT session_id,seq FROM session_events;
 INSERT INTO workflow_runs(id,workflow_id,initiator,cwd,physical_cwd,definition_json,route_json,visited_json,
 stage_id,revision,status,created_at_ms,updated_at_ms,orchestrator_id) VALUES
 ('old','legacy','orchestrator','/main','/main','{}','[]','{}','plan',1,'active',80,80,NULL),
 ('known','audit','orchestrator','/before','/before','{}','[]','{}','work',1,'active',5,5,'orch-2');
 INSERT INTO workflow_events(run_id,revision,kind,workflow_id,to_stage_id,to_stage_summary,created_at_ms)
 SELECT id,1,'activate',workflow_id,stage_id,'Summary',created_at_ms FROM workflow_runs;`
	_, err = db.ExecContext(ctx, seed)
	require.NoError(t, err)

	// Act through startup, then add a managed identity without any sessions or workflows.
	state, err := sqlite.New(ctx, dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, state.Close()) })
	_, err = db.ExecContext(
		ctx,
		`INSERT INTO managed_chats(orchestrator_id,configuration,title) VALUES('managed','Review','Ledger')`,
	)
	require.NoError(t, err)
	queries := inspection.New(state.Reader)
	observations := live.New()
	monitor := webmonitor.New(queries, observations, nil, nil, "")
	query := web.TasksQuery{
		Grouping:       web.GroupFeed,
		Project:        mo.None[string](),
		Search:         mo.None[string](),
		HideExternal:   false,
		ActiveWorkflow: false,
		Limit:          2,
		Offset:         0,
	}
	page, err := monitor.ListTasks(ctx, query)
	// Assert the union precedes paging. Historical identity is by run, never by directory.
	require.NoError(t, err)
	require.Equal(t, 4, page.Total)
	require.Equal(t, 4, page.Matching)
	require.Len(t, page.Tasks, 2)
	require.True(t, page.HasMore)
	managed, old := page.Tasks[0], page.Tasks[1]
	require.Equal(t, "managed", managed.ID)
	require.Equal(t, "Review", managed.Configuration.MustGet())
	require.Equal(t, "Ledger", managed.Title)
	require.Equal(t, "old", old.ID)
	require.Equal(t, web.TaskExternal, old.Kind)
	require.Equal(t, "plan", old.Workflow.MustGet().StageID)
	require.Len(t, page.Projects, 3)

	// Act by reading the rest of the feed, then combining filters before pagination.
	query.Offset = 2
	rest, err := monitor.ListTasks(ctx, query)
	// Assert a registered origin wins; without it the earlier workflow wins over the child.
	require.NoError(t, err)
	require.Len(t, rest.Tasks, 2)
	require.False(t, rest.HasMore)
	require.Equal(t, "orch-1", rest.Tasks[0].ID)
	require.Equal(t, managed.Project, rest.Tasks[0].Project)
	require.Equal(t, "/main", rest.Tasks[0].PhysicalCWD.MustGet())
	require.Equal(t, 2, rest.Tasks[0].ActiveCount)
	require.Equal(t, "/before", rest.Tasks[1].PhysicalCWD.MustGet())

	// Act with project grouping over a page boundary.
	query.Offset, query.Limit, query.Grouping = 0, 1, web.GroupProject
	query.Project = mo.Some(managed.Project.Key)
	grouped, err := monitor.ListTasks(ctx, query)
	// Assert two worktrees in one project contribute to a single group count, independent of page size.
	require.NoError(t, err)
	require.Len(t, grouped.Groups, 1)
	require.Equal(t, 2, grouped.Groups[0].Count)
	require.Len(t, grouped.Tasks, 1)
	require.Len(t, grouped.Projects, 3)

	// Act with literal search, visibility and active workflow filters.
	query.Grouping, query.Search = web.GroupActivity, mo.Some("PARENT 100%")
	filtered, err := monitor.ListTasks(ctx, query)
	// Assert only matching tasks contribute to activity groups.
	require.NoError(t, err)
	require.Equal(t, 1, filtered.Matching)
	require.Equal(t, "orch-1", filtered.Tasks[0].ID)
	require.Equal(t, "external", filtered.Groups[0].Key)

	// Act by hiding the only match.
	query.HideExternal = true
	hidden, err := monitor.ListTasks(ctx, query)
	// Assert no matches differs from an empty installation.
	require.NoError(t, err)
	require.Empty(t, hidden.Tasks)
	require.Equal(t, 4, hidden.Total)

	// Act by clearing just the search, retaining project and visibility filters.
	query.Search = mo.None[string]()
	visible, err := monitor.ListTasks(ctx, query)
	// Assert the managed chat is visible again.
	require.NoError(t, err)
	require.Equal(t, "managed", visible.Tasks[0].ID)

	// Act by switching to active workflows across all projects.
	query.HideExternal, query.ActiveWorkflow, query.Project = false, true, mo.None[string]()
	active, err := monitor.ListTasks(ctx, query)
	// Assert both workflow-only history and the registered run count.
	require.NoError(t, err)
	require.Equal(t, 2, active.Matching)

	// Act on direct links outside this page and fetch older entries using an exclusive cursor.
	selected := web.TaskQuery{
		ID:     "orch-1",
		Limit:  2,
		Before: mo.None[int64](),
	}
	snapshot, err := monitor.GetTask(ctx, selected)
	// Assert repeated registrations and local IDs do not merge sessions. A later suspension is not an outcome.
	require.NoError(t, err)
	require.Len(t, snapshot.Sessions, 3)
	require.Len(t, snapshot.Timeline, 2)
	require.True(t, snapshot.HasMore)
	require.Greater(t, snapshot.Cursor, snapshot.Timeline[1].Cursor)
	require.Equal(t, execution.Failed, snapshot.Timeline[0].Outcome.MustGet())
	require.Equal(t, execution.Completed, snapshot.Timeline[1].Outcome.MustGet())

	// Act by fetching earlier activity from the same direct link.
	selected.Before = mo.Some(snapshot.Timeline[0].Cursor)
	earlier, err := monitor.GetTask(ctx, selected)
	// Assert the page excludes the boundary without moving the snapshot cursor.
	require.NoError(t, err)
	require.Len(t, earlier.Timeline, 2)
	require.Equal(t, "one", earlier.Timeline[0].SessionID.MustGet())
	require.Equal(t, "two", earlier.Timeline[1].SessionID.MustGet())
	require.Equal(t, snapshot.Cursor, earlier.Cursor)

	// Arrange a matching write fault for one nested session.
	views, err := queries.ReadSessions(ctx, "a", "sf-1")
	require.NoError(t, err)
	require.Len(t, views, 1)
	fault := views[0]
	fault.Status = execution.Error
	observations.PublishFault(fault)

	// Act with both the matching and a stale observation.
	affected, err := monitor.GetTask(ctx, selected)
	// Assert the count and selected tree agree without advancing the durable cursor.
	require.NoError(t, err)
	require.Equal(t, 1, affected.Task.ActiveCount)
	require.True(t, affected.Sessions[1].HasWriteFault)
	require.Equal(t, snapshot.Cursor, affected.Cursor)

	// Act after the fault no longer matches the durable attempt.
	fault.Version.AttemptID++
	observations.PublishFault(fault)
	stale, err := monitor.GetTask(ctx, selected)
	// Assert an old observation cannot hide live work.
	require.NoError(t, err)
	require.Equal(t, 2, stale.Task.ActiveCount)
	require.False(t, stale.Sessions[1].HasWriteFault)

	// Act without any navigation filters.
	marks, err := monitor.ListTaskOutcomes(ctx)
	// Assert an unseen failure survives a later successful result in the same task.
	require.NoError(t, err)
	require.Len(t, marks, 1)
	require.Equal(t, "orch-1", marks[0].ID)
	require.Equal(t, snapshot.Timeline[1].Cursor, marks[0].Cursor)
	require.Equal(t, snapshot.Timeline[0].Cursor, marks[0].FailureCursor.MustGet())

	// Act by opening the historical run directly.
	selected.ID, selected.Before = "old", mo.None[int64]()
	history, err := monitor.GetTask(ctx, selected)
	// Assert its own activity is available without merging a matching path.
	require.NoError(t, err)
	require.Empty(t, history.Sessions)
	require.Len(t, history.Timeline, 1)
	require.Equal(t, "old", history.Timeline[0].Workflow.MustGet().RunID)

	// Act on a nested registration rather than a root.
	selected.ID = "a"
	_, err = monitor.GetTask(ctx, selected)
	// Assert it has no independent task card.
	require.ErrorIs(t, err, web.ErrUnknownTask)
}
