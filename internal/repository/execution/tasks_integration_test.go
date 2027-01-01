//go:build integration

package execution_test

import (
	"context"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/pressly/goose/v3"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	mcpcontroller "github.com/n-r-w/subfleet/internal/controller/mcp"
	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
	store "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	"github.com/n-r-w/subfleet/internal/repository/registration"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	"github.com/n-r-w/subfleet/internal/usecase/catalog"
	"github.com/n-r-w/subfleet/internal/usecase/live"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
	"github.com/n-r-w/subfleet/internal/usecase/orchestrator"
	"github.com/n-r-w/subfleet/internal/usecase/status"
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
 ('parent',4,2,'session_suspended','{}',70),
 ('parent',5,2,'output','{"kind":"tool_call","tool":"subagent_wait","tool_id":"old"}',75);
 UPDATE sessions SET last_event_seq=5 WHERE id='parent';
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
	monitor := newCheckoutMonitor(queries, observations, nil, nil, "")
	query := web.TasksQuery{
		Archived:    false,
		ProjectSort: web.ProjectSortLatestChat,
		TaskSort:    web.TaskSortCreated,
		ParkedLast:  false,
		StageFilter: web.StageFilter{},
		Project:     mo.None[string](),
		GroupFilter: projectgroup.Filter{},
		Search:      mo.None[string](),
		SearchMode:  web.TaskSearchAll,
		Limit:       2,
		Offset:      0,
	}
	page, err := monitor.ListTasks(ctx, query)
	// Assert the union precedes paging. Historical identity is by run, never by directory.
	require.NoError(t, err)
	require.Equal(t, 4, page.Total)
	require.Equal(t, 4, page.Matching)
	require.Len(t, page.Tasks, 2)
	require.True(t, page.HasMore)
	managed, observed := page.Tasks[0], page.Tasks[1]

	require.Equal(t, managed.Project.Key, observed.Project.Key)
	require.Equal(t, "managed", managed.ID)
	require.Equal(t, "Review", managed.Configuration.MustGet())
	require.Equal(t, "Ledger", managed.Title)
	require.Len(t, page.Projects, 3)

	// Act by reading the remaining project groups, then combining filters before pagination.
	query.Offset = 2
	rest, err := monitor.ListTasks(ctx, query)
	// Assert a registered origin wins; without it the earlier workflow wins over the child.
	require.NoError(t, err)
	require.Len(t, rest.Tasks, 2)
	require.False(t, rest.HasMore)
	require.Equal(t, "orch-1", observed.ID)
	require.Equal(t, managed.Project, observed.Project)
	require.Equal(t, "/main", observed.PhysicalCWD.MustGet())
	require.Equal(t, 2, observed.ActiveCount)
	require.Equal(t, "old", rest.Tasks[0].ID)
	require.Equal(t, web.TaskExternal, rest.Tasks[0].Kind)
	require.Equal(t, "plan", rest.Tasks[0].Workflow.MustGet().StageID)
	require.Equal(t, int64(80), rest.Tasks[0].CreatedAt.UnixMilli())
	require.Equal(t, "/before", rest.Tasks[1].PhysicalCWD.MustGet())

	// Act with project grouping over a page boundary.
	query.Offset, query.Limit, query.ProjectSort = 0, 1, web.ProjectSortName
	query.Project = mo.Some(managed.Project.Key)
	grouped, err := monitor.ListTasks(ctx, query)
	// Assert two worktrees in one project contribute to a single group count, independent of page size.
	require.NoError(t, err)
	require.Len(t, grouped.Groups, 1)
	require.Equal(t, 2, grouped.Groups[0].Count)
	require.Len(t, grouped.Tasks, 1)
	require.Len(t, grouped.Projects, 3)
	require.Equal(t, managed.Project.Key, grouped.Tasks[0].Project.Key)

	// Act on an offset crossing from main into repo.
	query.Project, query.Offset, query.Limit = mo.None[string](), 1, 2
	across, err := monitor.ListTasks(ctx, query)
	// Assert each card carries its own membership, independent of global group totals.
	require.NoError(t, err)
	require.Len(t, across.Tasks, 2)
	require.Len(t, across.Groups, 3)
	require.Equal(t, 2, across.Groups[2].Count)
	require.Equal(t, "old", across.Tasks[0].ID)
	require.Equal(t, "managed", across.Tasks[1].ID)
	require.Equal(t, across.Groups[1].Key, across.Tasks[0].Project.Key)
	require.Equal(t, grouped.Tasks[0].Project.Key, across.Tasks[1].Project.Key)
	require.Equal(t, across.Groups[2].Key, across.Tasks[1].Project.Key)
	require.NotEqual(t, across.Tasks[0].Project.Key, across.Tasks[1].Project.Key)

	// Act with literal search, visibility and active workflow filters.
	query.Project, query.Offset, query.Limit = mo.Some(managed.Project.Key), 0, 1
	query.Search = mo.Some("PARENT 100%")
	filtered, err := monitor.ListTasks(ctx, query)
	// Assert only matching tasks contribute to project groups.
	require.NoError(t, err)
	require.Equal(t, 1, filtered.Matching)
	require.Equal(t, "orch-1", filtered.Tasks[0].ID)
	require.Equal(t, managed.Project.Key, filtered.Groups[0].Key)
	require.Equal(t, filtered.Groups[0].Key, filtered.Tasks[0].Project.Key)

	// Act with a non-matching search to assert empty match differs from empty installation.
	query.Search = mo.Some("nonexistent-token")
	hidden, err := monitor.ListTasks(ctx, query)
	// Assert no matches differs from an empty installation.
	require.NoError(t, err)
	require.Empty(t, hidden.Tasks)
	require.Equal(t, 4, hidden.Total)

	// Act by clearing just the search, retaining the project filter.
	query.Search = mo.None[string]()
	visible, err := monitor.ListTasks(ctx, query)
	// Assert the managed chat is visible again.
	require.NoError(t, err)
	require.Equal(t, "managed", visible.Tasks[0].ID)

	// Act by verifying ListTaskRows populates GroupMemberships in the pinned snapshot.
	mainKey := projectid.Key("/repo/.git", "/main")
	_, err = db.ExecContext(
		ctx,
		`INSERT INTO projects(key,name,root_path,git_common_dir,explicit,created_at_ms,updated_at_ms)
 VALUES(?1,'Repo','/main','/repo/.git',1,1,1);
 INSERT INTO project_groups(id,name,created_at_ms,updated_at_ms) VALUES('grp_repo','RepoGroup',1,1);
 INSERT INTO project_group_memberships(project_key,group_id,created_at_ms) VALUES(?1,'grp_repo',1);`,
		mainKey,
	)
	require.NoError(t, err)
	query.Project = mo.None[string]()
	query.GroupFilter = projectgroup.Filter{
		GroupIDs:         []string{"grp_repo"},
		IncludeUngrouped: false,
	}
	groupedByCatalog, err := monitor.ListTasks(ctx, query)
	// Assert only tasks in grp_repo are returned.
	require.NoError(t, err)
	require.Equal(t, 2, groupedByCatalog.Matching)
	query.GroupFilter = projectgroup.Filter{}

	// Act on direct links outside this page and fetch older entries using an exclusive cursor.
	selected := web.TaskQuery{
		ID: "orch-1",
		Page: web.TimelinePage{
			Before:       mo.None[int64](),
			After:        mo.None[int64](),
			AroundCursor: mo.None[int64](),
			Seek:         mo.None[int64](),
			Limit:        2,
		},
	}
	snapshot, err := monitor.GetTask(ctx, selected)
	// Assert repeated registrations and local IDs do not merge sessions. A later suspension is not an outcome.
	require.NoError(t, err)
	require.Len(t, snapshot.Sessions, 3)
	require.Len(t, snapshot.Timeline, 2)
	require.True(t, snapshot.HasBefore)
	require.Greater(t, snapshot.Cursor, snapshot.Timeline[1].Cursor)
	require.Equal(t, execution.Failed, snapshot.Timeline[0].Outcome.MustGet())
	require.Equal(t, execution.Completed, snapshot.Timeline[1].Outcome.MustGet())

	// Act by fetching earlier activity from the same direct link.
	selected.Page.Before = mo.Some(snapshot.Timeline[0].Cursor)
	earlier, err := monitor.GetTask(ctx, selected)
	// Assert the page excludes the boundary without moving the snapshot cursor.
	require.NoError(t, err)
	require.Len(t, earlier.Timeline, 1)
	require.Equal(t, "parent", earlier.Timeline[0].SessionID.MustGet())
	require.True(t, earlier.HasAfter)
	require.False(t, earlier.HasBefore)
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
	// Assert a later successful delegation advances freshness but not attention on an external task.
	require.NoError(t, err)
	require.Equal(t, observations.OutcomesCut().Format(), marks.OutcomesCut)
	require.Len(t, marks.Outcomes, 1)
	require.Equal(t, "orch-1", marks.Outcomes[0].ID)
	require.Equal(t, snapshot.Timeline[1].Cursor, marks.Outcomes[0].Cursor)
	require.Equal(t, snapshot.Timeline[0].Cursor, marks.Outcomes[0].AttentionCursor)
	require.Equal(t, snapshot.Timeline[0].Cursor, marks.Outcomes[0].FailureCursor.MustGet())

	// Act by reading migrated history alongside a new call with canonical server identity.
	_, err = db.ExecContext(ctx, `INSERT INTO session_events VALUES
 ('parent',6,2,'output','{"kind":"tool_call","tool_server":"subfleet","tool":"subagent_status","tool_id":"new"}',90);
 INSERT INTO session_activity(task_id,caller_id,session_id,seq) VALUES ('orch-1','orch-1','parent',6);
 UPDATE sessions SET last_event_seq=6 WHERE id='parent'`)
	require.NoError(t, err)
	detail, err := monitor.GetSessionDetail(ctx, web.SessionQuery{
		ID: "parent",
		Page: web.TimelinePage{
			Before:       mo.None[int64](),
			After:        mo.None[int64](),
			AroundCursor: mo.None[int64](),
			Seek:         mo.None[int64](),
			Limit:        50,
		},
	})
	// Assert the obsolete column is gone, old tools remain generic, and canonical identity drives new cards.
	require.NoError(t, err)
	var legacyColumns int
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT count(*) FROM pragma_table_info('sessions') WHERE name='legacy_tool_seq'`).Scan(&legacyColumns))
	require.Zero(t, legacyColumns)
	require.True(t, detail.History[len(detail.History)-2].Entry.MustGet().Subagent.IsNone())
	require.True(t, detail.History[len(detail.History)-1].Entry.MustGet().Subagent.IsSome())
	require.Equal(t, detail.Cursor, detail.History[len(detail.History)-1].Cursor)

	// Arrange rejected, stopped-before-acceptance and unconfirmed steering candidates after completion.
	_, err = db.ExecContext(ctx, `INSERT INTO session_events VALUES
 ('parent',7,3,'submission_failed','{}',91),
 ('parent',8,3,'submission_failed','{"outcome":"stopped","stopped_by":"user"}',92),
 ('parent',9,3,'steering_failed','{"outcome":"failed"}',93);
 INSERT INTO session_activity(task_id,caller_id,session_id,seq)
 SELECT 'orch-1','orch-1',session_id,seq FROM session_events WHERE session_id='parent' AND seq>=7 ORDER BY seq;
 UPDATE sessions SET last_event_seq=9 WHERE id='parent'`)
	require.NoError(t, err)

	// Act through the task, selected session and outcome summary for the same committed facts.
	selected.Page.Before, selected.Page.Limit = mo.None[int64](), 4
	settled, err := monitor.GetTask(ctx, selected)
	require.NoError(t, err)
	detail, err = monitor.GetSessionDetail(ctx, web.SessionQuery{
		ID: "parent",
		Page: web.TimelinePage{
			Before:       mo.None[int64](),
			After:        mo.None[int64](),
			AroundCursor: mo.None[int64](),
			Seek:         mo.None[int64](),
			Limit:        50,
		},
	})
	require.NoError(t, err)
	marks, err = monitor.ListTaskOutcomes(ctx)
	require.NoError(t, err)
	positions, found, err := queries.ReadSessionHistory(ctx, "parent")
	require.NoError(t, err)
	require.True(t, found)
	// Assert each settlement badge has the task cursor and disposition, including the unaccepted stop.
	require.Len(t, settled.Timeline, 4)
	outcomes := []execution.Outcome{execution.Completed, execution.Failed, execution.Stopped, execution.Failed}
	for i, outcome := range outcomes {
		item := settled.Timeline[i]
		require.Equal(t, mo.Some(outcome), item.Outcome)
		require.Equal(t, item.Outcome, positions.Positions[item.Seq.MustGet()].Settlement)
		var matches int
		for _, entry := range detail.History {
			if entry.Cursor == item.Cursor && entry.Outcome.IsSome() {
				require.Equal(t, item.Outcome, entry.Outcome)
				require.Equal(t, item.StoppedBy, entry.StoppedBy)
				matches++
			}
		}
		if outcome == execution.Completed {
			// The successful answer was already observed; its outcome-only marker belongs to the root view.
			require.Zero(t, matches)
		} else {
			require.Equal(t, 1, matches)
		}
	}
	require.Equal(t, mo.Some("user"), settled.Timeline[2].StoppedBy)
	require.Len(t, marks.Outcomes, 1)
	require.Equal(t, settled.Timeline[3].Cursor, marks.Outcomes[0].Cursor)
	require.Equal(t, marks.Outcomes[0].Cursor, marks.Outcomes[0].AttentionCursor)
	require.Equal(t, mo.Some(marks.Outcomes[0].Cursor), marks.Outcomes[0].FailureCursor)

	// Act by opening the historical run directly.
	selected.ID, selected.Page.Before = "old", mo.None[int64]()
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

	// Arrange an archived external root and standalone workflow.
	_, err = db.ExecContext(ctx, `UPDATE orchestrators SET archived_at_ms=200 WHERE id='orch-1';
 UPDATE workflow_runs SET archived_at_ms=200 WHERE id='old'`)
	require.NoError(t, err)
	// Act through the default Workbench task and outcome views.
	query.Search, query.Project, query.Offset = mo.None[string](), mo.None[string](), 0
	afterArchive, err := monitor.ListTasks(ctx, query)
	require.NoError(t, err)
	marks, err = monitor.ListTaskOutcomes(ctx)
	// Assert neither archived task nor its outcome contributes to the active list.
	require.NoError(t, err)
	require.Equal(t, 2, afterArchive.Total)
	require.Empty(t, marks.Outcomes)
	verifyArchivedReaders(t, ctx, state, queries, monitor)
}

// TestNestedWaitHistory exercises real credential verification, a partial wait and a timeout
// without writing an execution event for either observation.
func TestNestedWaitHistory(t *testing.T) {
	t.Parallel()
	// Arrange a running caller with two targets under its own registration.
	ctx := t.Context()
	db, writer := openStores(t)
	parent := reserveSession(t, store.New(db, nil))
	_, err := writer.ExecContext(ctx, `INSERT INTO sequences VALUES ('orchestrator',1);
	UPDATE sessions SET status='running',turn_started_at_ms=1,last_event_seq=3;
	UPDATE execution_attempts SET phase='acknowledged',evidence_seq=2 WHERE session_id='sf-1';
	INSERT INTO session_events VALUES
	('sf-1',2,1,'turn_accepted','{"prompt":"review"}',2),
	('sf-1',3,1,'output','{"kind":"tool_call","tool":"subagent_wait","tool_id":"native","tool_subject":"unrelated"}',3);
	INSERT INTO session_activity(task_id,caller_id,session_id,seq) VALUES
	('orch-1','orch-1','sf-1',2),('orch-1','orch-1','sf-1',3)`)
	require.NoError(t, err)
	source := live.New()
	identity := orchestrator.New(registration.New(db), nil, source, time.Now)
	token, _, err := identity.Initialize(ctx, mo.Some(parent.ID), mo.None[string]())
	require.NoError(t, err)
	creds := mcpcontroller.Caller{
		Credentials: delegation.Credentials{
			SessionID: mo.Some(parent.ID),
			Token:     token,
		},
		Binding:    mo.None[delegation.ManagedBinding](),
		WaitPolicy: delegation.WaitPolicy{},
	}
	seedOperatorSession(t, writer, "done", "reviewer", "/child", execution.Idle, time.Now())
	seedOperatorSession(t, writer, "busy", "reviewer", "/child", execution.Running, time.Now())
	_, err = writer.ExecContext(
		ctx,
		`UPDATE sessions SET orchestrator_id='orch-2',local_session_id='sf-1',outcome='completed',attempt_id=2
	WHERE id='done';
	INSERT INTO turn_results(session_id,prompt_number,outcome,response,completed_at_ms,duration_ms)
	VALUES('done',1,'completed','first answer',3,1);
	INSERT INTO execution_attempts(session_id,attempt_id,prompt_number,phase) VALUES
	('done',1,1,'acknowledged'),('done',2,2,'refused');
	UPDATE sessions SET orchestrator_id='orch-2',local_session_id='sf-2' WHERE id='busy'`,
	)
	require.NoError(t, err)
	reader := inspection.New(db.Reader)
	monitor := newCheckoutMonitor(reader, source, nil, nil, "")
	server := httptest.NewServer(
		web.New(monitor, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil),
	)
	defer server.Close()
	client, err := operator.NewClientWithResponses(server.URL)
	require.NoError(t, err)
	readSession := func() *operator.SessionDetailResponse {
		response, readErr := client.GetSessionDetailWithResponse(ctx, parent.ID, nil)
		require.NoError(t, readErr)
		require.NotNil(t, response.JSON200, string(response.Body))
		return response.JSON200
	}
	repo := store.New(db, nil)
	roles := catalog.New(config.Config{}, nil)
	tools := mcp.New(roles, identity, status.New(reader, repo, source, nil, time.Now), nil, nil, repo, source, nil)
	query := web.TaskQuery{
		ID: "orch-1",
		Page: web.TimelinePage{
			Before:       mo.None[int64](),
			After:        mo.None[int64](),
			AroundCursor: mo.None[int64](),
			Seek:         mo.None[int64](),
			Limit:        20,
		},
	}
	initial, err := monitor.GetTask(ctx, query)
	require.NoError(t, err)
	stream, err := monitor.OpenStream(ctx, web.StreamRequest{
		Monitor:     false,
		MonitorOnly: false,
		TaskDigest:  mo.None[string](),
		FleetCut:    mo.None[string](),
		OutcomesCut: mo.None[string](),
		TaskID:      mo.Some(query.ID),
		SessionID:   mo.None[string](),
		AfterSeq:    initial.Cursor,
	})
	require.NoError(t, err)
	defer stream.Close()
	callerStream, err := monitor.OpenStream(ctx, web.StreamRequest{
		Monitor:     false,
		MonitorOnly: false,
		TaskDigest:  mo.None[string](),
		FleetCut:    mo.None[string](),
		OutcomesCut: mo.None[string](),
		TaskID:      mo.None[string](),
		SessionID:   mo.Some(parent.ID),
		AfterSeq:    3,
	})
	require.NoError(t, err)
	defer callerStream.Close()

	// Act while the actual wait is in progress, before the observation returns.
	req := mcpcontroller.WaitRequest{
		LocalIDs: []string{"sf-2", "sf-1"},
		Timeout:  mo.Some(10 * time.Second),
	}
	var observed bool
	result, err := tools.WaitSubagents(ctx, creds, req, func(_ context.Context, _ mcpcontroller.WaitProgress) {
		observed = true
		pending := nextSessionPatch(t, ctx, callerStream)
		require.Len(t, pending.Actions, 1)
		require.True(t, pending.Actions[0].Action.Returned.IsNone())
		require.False(t, pending.Actions[0].Action.Targets[1].Inactive)
		// Act by admitting a steer while the same accepted caller is waiting.
		steer := parent.Admit()
		require.NoError(t, store.New(db, nil).AdmitAttempt(ctx, steer, 2, mo.None[string]()))
		active, e := monitor.GetSessionDetail(ctx, web.SessionQuery{
			ID: parent.ID,
			Page: web.TimelinePage{
				Before:       mo.None[int64](),
				After:        mo.None[int64](),
				AroundCursor: mo.None[int64](),
				Seek:         mo.None[int64](),
				Limit:        50,
			},
		})
		// Assert a similarly named native tool remains a diagnostic, not another action.
		require.NoError(t, e)
		require.True(t, active.Session.Summary.Waiting)
		require.Equal(t, mo.Some(int64(1)), active.ActiveTurn)
		require.True(t, active.History[2].Entry.MustGet().Subagent.IsNone())
		require.Equal(t, "unrelated", active.History[2].Entry.MustGet().Detail)
		require.Len(t, active.History, 4)
		require.True(t, active.History[3].Action.MustGet().Action.Returned.IsNone())
		// Act by refusing the candidate, leaving the accepted prompt unchanged.
		_, e = writer.ExecContext(
			ctx,
			`UPDATE execution_attempts SET phase='refused' WHERE session_id='sf-1' AND attempt_id=2`,
		)
		require.NoError(t, e)
		current := readSession()
		// Assert the wait survives admission and refusal, including a fresh reader.
		require.True(t, current.Session.Waiting)
		require.Equal(t, new(int64(1)), current.ActiveTurn)
		require.Nil(t, current.History[3].Action.Returned)
		task, readErr := client.GetTaskWithResponse(ctx, query.ID, &operator.GetTaskParams{})
		require.NoError(t, readErr)
		require.NotNil(t, task.JSON200)
		require.False(t, task.JSON200.Task.Waiting)
		require.Equal(t, parent.ID, task.JSON200.Sessions[0].Id)
		require.True(t, task.JSON200.Sessions[0].Waiting)
	})
	require.NoError(t, err)
	require.True(t, observed)
	require.Len(t, result.Results, 1)
	require.Equal(t, "first answer", result.Results[0].WaitResponse().MustGet())
	require.EqualValues(t, 2, result.Results[0].Version.AttemptID)

	first := nextSessionPatch(t, ctx, callerStream)
	require.Len(t, first.Actions, 1)
	if first.Actions[0].Action.Returned.IsNone() {
		first = nextSessionPatch(t, ctx, callerStream)
	}
	require.Len(t, first.Actions, 1)
	action := first.Actions[0].Action
	require.True(t, action.Returned.IsSome())

	// Act with an expired observation; a later target change must not rewrite either return.
	req.Timeout = mo.Some(time.Nanosecond)
	result, err = tools.WaitSubagents(ctx, creds, req, nil)
	require.NoError(t, err)
	require.True(t, result.TimedOut)
	require.Equal(t, []string{"sf-1"}, result.InactiveLocalIDs)
	_, err = writer.ExecContext(ctx, `UPDATE sessions SET outcome=NULL,status='running' WHERE id='done';
 INSERT INTO managed_calls(id,owner,epoch,tool) VALUES('root-marker','orch-1',0,'workflow_exit');
 INSERT INTO session_activity(task_id,call_id,phase,created_at_ms,diagnostic)
 VALUES('orch-1','root-marker','tool_result',10,'root marker')`)
	require.NoError(t, err)
	source.CallCommitted("orch-1")

	// Assert the root stream contains no nested wait phase before the committed marker.
	drain, cancelDrain := context.WithTimeout(ctx, 20*time.Second)
	for {
		event, e := stream.ReadNext(drain)
		require.NoError(t, e)
		if row, ok := event.Activity.Get(); ok {
			require.True(t, row.Action.IsNone())
			require.Equal(t, "root-marker", row.Chat.MustGet().CallID)
			break
		}
	}
	cancelDrain()
	reloaded := newCheckoutMonitor(inspection.New(db.Reader), live.New(), nil, nil, "")
	after, err := reloaded.GetTask(ctx, query)
	require.NoError(t, err)
	require.Equal(t, 3, after.Task.ActiveCount)
	for _, row := range after.Timeline {
		require.True(t, row.Action.IsNone())
	}
	require.Equal(t, parent.ID, action.CallerSessionID.MustGet())
	require.Equal(t, parent.Version.AttemptID, action.CallerAttempt.MustGet())
	require.Len(t, action.Targets, 2)
	require.Equal(t, "busy", action.Targets[0].SessionID.MustGet())
	require.True(t, action.Targets[0].Outcome.IsNone())
	require.Equal(t, "done", action.Targets[1].SessionID.MustGet())
	require.Equal(t, execution.Completed, action.Targets[1].Outcome.MustGet())
	require.EqualValues(t, 1, action.Targets[1].Attempt.MustGet())
	detail, err := reloaded.GetSessionDetail(ctx, web.SessionQuery{
		ID: parent.ID,
		Page: web.TimelinePage{
			Before:       mo.None[int64](),
			After:        mo.None[int64](),
			AroundCursor: mo.None[int64](),
			Seek:         mo.None[int64](),
			Limit:        50,
		},
	})
	require.NoError(t, err)
	require.False(t, detail.Session.Summary.Waiting)
	require.Equal(t, after.Cursor, detail.Cursor)
	require.Len(t, detail.History, 5)
	require.Equal(t, action, detail.History[3].Action.MustGet().Action)
	require.EqualValues(t, 3, detail.LastEventSeq)
	// Act by reloading over HTTP after both returns without a new transcript event.
	snapshot := readSession()
	// Assert each action stays with the caller; a partial result is distinct from a timeout.
	require.False(t, snapshot.Session.Waiting)
	require.Equal(t, detail.Cursor, snapshot.Cursor)
	require.Equal(t, detail.LastEventSeq, snapshot.LastEventSeq)
	require.Len(t, snapshot.History, 5)
	require.NotNil(t, snapshot.History[0].Entry)
	require.Zero(t, snapshot.History[0].Slot)
	partial := snapshot.History[3].Action
	require.Equal(t, action.ID, partial.Id)
	require.Equal(t, parent.ID, *partial.CallerSessionId)
	require.Nil(t, partial.Targets[0].Outcome)
	require.Equal(t, operator.WebSessionOutcomeCompleted, *partial.Targets[1].Outcome)
	require.Equal(t, new("first answer"), partial.Targets[1].Response)
	require.Nil(t, partial.Targets[0].Response)
	require.True(t, *snapshot.History[4].Action.TimedOut)
	require.Equal(t, new(true), snapshot.History[4].Action.Targets[1].Inactive)
	require.Nil(t, snapshot.History[4].Action.Canceled)
	require.Nil(t, snapshot.History[4].Outcome)
	for _, item := range after.Timeline {
		require.True(t, item.Outcome.IsNone())
	}
	marks, err := reloaded.ListTaskOutcomes(ctx)
	require.NoError(t, err)
	require.Empty(t, marks.Outcomes)

	// Act by completing a later accepted turn on the same child and reloading both surfaces.
	const followup = `INSERT INTO execution_attempts(session_id,attempt_id,prompt_number,phase)
 VALUES('done',3,2,'acknowledged');
 INSERT INTO turn_results(session_id,prompt_number,outcome,response,completed_at_ms,duration_ms)
 VALUES('done',2,'completed','second answer',4,1);
 UPDATE sessions SET outcome='completed',status='idle',prompt_number=2,attempt_id=3 WHERE id='done'`
	_, err = writer.ExecContext(ctx, followup)
	require.NoError(t, err)
	later := readSession()
	task, err := client.GetTaskWithResponse(ctx, query.ID, &operator.GetTaskParams{})
	require.NoError(t, err)
	require.NotNil(t, task.JSON200)

	// Assert the historical wait still has its original answer and stays absent from the root timeline.
	require.Equal(t, new("first answer"), later.History[3].Action.Targets[1].Response)
	require.Equal(t, new(true), later.History[4].Action.Targets[1].Inactive)
	for _, row := range task.JSON200.Timeline {
		require.Nil(t, row.Action)
	}

	// Wait for the owner's snapshot to publish a particular completed invocation.
	readReturn := func(local string) delegation.Action {
		t.Helper()
		waitCtx, cancelWait := context.WithTimeout(ctx, 20*time.Second)
		defer cancelWait()
		for {
			patch := nextSessionPatch(t, waitCtx, callerStream)
			for i := range patch.Actions {
				call := &patch.Actions[i].Action
				if call.Returned.IsSome() && len(call.Targets) == 1 && call.Targets[0].LocalID == local {
					return *call
				}
			}
		}
	}

	// Act with a verified but invalid target after draining the stream.
	req.LocalIDs, req.Timeout = []string{"sf-999"}, mo.Some(time.Second)
	_, err = tools.WaitSubagents(ctx, creds, req, nil)
	require.Error(t, err)
	// Assert the owner's live return preserves the original error without inventing a timeout or target.
	rejected := readReturn("sf-999")
	require.Equal(t, err.Error(), rejected.Diagnostic.MustGet())
	require.True(t, rejected.TimedOut.IsNone())
	require.False(t, rejected.Canceled)
	require.True(t, rejected.Targets[0].SessionID.IsNone())
	require.Greater(t, rejected.Returned.MustGet(), rejected.Invoked)
	invalid := readSession().History[5].Action
	require.Equal(t, err.Error(), *invalid.Diagnostic)
	require.Nil(t, invalid.Canceled)
	require.Nil(t, invalid.TimedOut)
	require.Nil(t, invalid.Targets[0].SessionId)

	// Act by canceling the observer during a live progress callback.
	canceled, stop := context.WithCancel(ctx)
	defer stop()
	req.LocalIDs = []string{"sf-2"}
	var pending *operator.WebAction
	_, err = tools.WaitSubagents(
		canceled,
		creds,
		req,
		func(_ context.Context, _ mcpcontroller.WaitProgress) {
			current := readSession()
			require.True(t, current.Session.Waiting)
			pending = current.History[len(current.History)-1].Action
			// Act by accepting another prompt before the old wait returns.
			_, e := writer.ExecContext(ctx, `UPDATE sessions SET attempt_id=3,prompt_number=2 WHERE id='sf-1';
 INSERT INTO execution_attempts(session_id,attempt_id,prompt_number,phase) VALUES('sf-1',3,2,'acknowledged')`)
			require.NoError(t, e)
			// Assert an outstanding call from prompt one is not inherited.
			require.False(t, readSession().Session.Waiting)
			stop()
		},
	)
	require.ErrorIs(t, err, context.Canceled)
	// Assert cancellation is absent at admission and visible in the owner's settled stream.
	interrupted := readReturn("sf-2")
	require.NotNil(t, pending)
	require.Equal(t, pending.Id, interrupted.ID)
	require.Nil(t, pending.Returned)
	require.Nil(t, pending.Canceled)
	require.Greater(t, interrupted.Returned.MustGet(), interrupted.Invoked)
	require.True(t, interrupted.Canceled)
	require.True(t, interrupted.Diagnostic.IsNone())
	require.True(t, interrupted.TimedOut.IsNone())
	require.True(t, interrupted.Targets[0].Outcome.IsNone())

	// Act by reading the completed call from durable storage and the Operator snapshot.
	var stored, noDiagnostic bool
	const completion = `SELECT c.canceled, r.diagnostic IS NULL FROM managed_calls c
 JOIN session_activity r ON r.call_id=c.id AND r.phase='tool_result' WHERE c.id=?`
	require.NoError(t, writer.QueryRowContext(ctx, completion, interrupted.ID).Scan(&stored, &noDiagnostic))
	history := readSession().History
	returned := history[len(history)-1].Action
	// Assert the same canceled state is persisted and projected without a diagnostic.
	require.True(t, stored)
	require.True(t, noDiagnostic)
	require.NotNil(t, returned)
	require.Equal(t, interrupted.ID, returned.Id)
	require.Equal(t, new(true), returned.Canceled)
	require.Nil(t, returned.Diagnostic)
	require.Nil(t, returned.TimedOut)
}
