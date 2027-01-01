//go:build integration

package execution_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/repository/activity"
	"github.com/n-r-w/subfleet/internal/usecase/live"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// TestManagedToolProjection verifies pagination and live changes against the same SQLite evidence.
func TestManagedToolProjection(t *testing.T) {
	t.Parallel()
	// Arrange a task with one pending workflow call and its server-side admission.
	repo, writer := openOperatorRepo(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	seedOrchestrator(t, writer, "managed", mo.None[string]())
	const pending = `INSERT INTO managed_chats(orchestrator_id,configuration) VALUES('managed','Review');
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES('managed','{}',1,1,'working');
 INSERT INTO managed_attempts(owner,id,delivery) VALUES('managed',1,'acknowledged');
 INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,tool_id,tool_server,tool,tool_args)
 VALUES(1,'managed',1,'tool_call','native','native','subfleet','workflow_activate','{"workflow_id":"review"}');
 INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,body) VALUES(10,'managed',1,'text','note','Earlier note');
 INSERT INTO managed_calls(id,owner,epoch,attempt_id,tool,target_id)
 VALUES('activate','managed',0,1,'workflow_activate','run');
 INSERT INTO session_activity(task_id,created_at_ms,managed_event) VALUES('managed',1,10),('managed',2,1);
 INSERT INTO session_activity(task_id,created_at_ms,call_id,phase) VALUES('managed',2,'activate','tool_call');`
	_, err := writer.ExecContext(ctx, pending)
	require.NoError(t, err)
	source := live.New()
	monitor := newCheckoutMonitor(repo, source, nil, nil, "")
	stream, err := monitor.OpenStream(ctx, web.StreamRequest{
		Monitor:     false,
		MonitorOnly: false,
		TaskDigest:  mo.None[string](),
		FleetCut:    mo.None[string](),
		OutcomesCut: mo.None[string](),
		TaskID:      mo.Some("managed"),
		SessionID:   mo.None[string](),
		AfterSeq:    0,
	})
	require.NoError(t, err)
	t.Cleanup(stream.Close)

	// Act by opening the live task stream before the effect exists.
	note := nextManagedActivity(t, ctx, stream)
	first := nextManagedActivity(t, ctx, stream)
	// Assert the native call is visible and the admission does not appear as a journal row.
	require.Equal(t, "native", first.Chat.MustGet().ToolID)
	require.False(t, first.Hidden)

	// Arrange a snapshot from before the tool emits its background confirmation.
	query := web.TaskQuery{
		ID: "managed",
		Page: web.TimelinePage{
			Before:       mo.None[int64](),
			After:        mo.None[int64](),
			AroundCursor: mo.None[int64](),
			Seek:         mo.None[int64](),
			Limit:        10,
		},
	}
	before, err := monitor.GetTask(ctx, query)
	require.NoError(t, err)

	// Act by recording an output-only background marker before a verified effect exists.
	const confirming = `INSERT INTO managed_events(
 id,owner,attempt_id,kind,item_id,tool_id,tool_server,tool,tool_background)
 VALUES(5,'managed',1,'tool_call','native','native','subfleet','workflow_activate',1);
 INSERT INTO session_activity(task_id,created_at_ms,managed_event) VALUES('managed',2,5);
 UPDATE managed_conversations SET revision=revision+1 WHERE owner='managed';`
	_, err = writer.ExecContext(ctx, confirming)
	require.NoError(t, err)
	source.CallCommitted("managed")
	confirmed := nextManagedActivity(t, ctx, stream)
	afterMarker, err := monitor.GetTask(ctx, query)

	// Assert the confirmation advances live output and the returned revision without invalidating metadata.
	require.NoError(t, err)
	require.Equal(t, before.MetadataDigest, afterMarker.MetadataDigest)
	require.Equal(t, confirmed.Cursor, afterMarker.Cursor)
	require.Equal(t, before.Chat.MustGet().Version.Revision+1, afterMarker.Chat.MustGet().Version.Revision)
	require.Equal(t, first.Chat.MustGet().ToolID, confirmed.Chat.MustGet().ToolID)
	require.Greater(t, confirmed.Cursor, first.Cursor)
	require.False(t, confirmed.Hidden)
	require.True(t, confirmed.Chat.MustGet().ToolBackground)

	// Act by committing the workflow event together with its effect, without a native result.
	const effect = `INSERT INTO workflow_runs(id,workflow_id,initiator,cwd,physical_cwd,
 definition_json,route_json,visited_json,stage_id,revision,status,created_at_ms,updated_at_ms,orchestrator_id)
 VALUES('run','review','managed','/project','/project','{}','[]','[]','plan',1,'active',3,3,'managed');
 INSERT INTO workflow_events(run_id,revision,kind,workflow_id,to_stage_id,to_stage_summary,created_at_ms)
 VALUES('run',1,'activate','review','plan','Plan',3);
 INSERT INTO session_activity(task_id,created_at_ms,call_id,phase) VALUES('managed',3,'activate','tool_effect');
 INSERT INTO session_activity(task_id,created_at_ms,run_id,revision,workflow_subms_ns) VALUES('managed',3,'run',1,0);
 INSERT INTO session_activity(task_id,created_at_ms,call_id,phase) VALUES('managed',4,'activate','tool_result');`
	_, err = writer.ExecContext(ctx, effect)
	require.NoError(t, err)
	source.CallCommitted("managed")
	correction := nextManagedActivity(t, ctx, stream)
	card := nextManagedActivity(t, ctx, stream)
	// Assert the old position retracts and the next durable row is the workflow event.
	require.True(t, correction.Hidden)
	require.True(t, correction.Update)
	require.Equal(t, confirmed.Cursor, correction.Cursor)
	require.Equal(t, "native", correction.Chat.MustGet().ToolID)
	require.True(t, correction.Chat.MustGet().ToolBackground)
	require.Equal(t, execution.WorkflowEvent, card.Kind)

	// Act by paging back from the workflow card with a limit of one.
	older, err := monitor.GetTask(ctx, web.TaskQuery{
		ID: "managed",
		Page: web.TimelinePage{
			Before:       mo.Some(card.Cursor),
			After:        mo.None[int64](),
			AroundCursor: mo.None[int64](),
			Seek:         mo.None[int64](),
			Limit:        1,
		},
	})
	// Assert the hidden invocation is omitted without forcing an empty visible page.
	require.NoError(t, err)
	require.Len(t, older.Timeline, 1)
	require.Equal(t, note.Cursor, older.Timeline[0].Cursor)
	require.False(t, older.Timeline[0].Hidden)
	require.False(t, older.HasBefore)

	// Act by recording two workflow journal failures, only one of which has a native echo.
	const failures = `INSERT INTO managed_calls(id,owner,epoch,attempt_id,tool)
 VALUES('no-echo','managed',0,1,'workflow_exit'),('with-echo','managed',0,1,'workflow_transition');
 INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,tool_id,tool_server,tool,tool_subject,tool_args)
 VALUES(2,'managed',1,'tool_call','failed','failed','subfleet','workflow_transition','advance',
 '{"to":"done","orchestrator_token":"redact-me","run_id":"opaque","revision":4}');
 INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,tool_id,body,tool_failed)
 VALUES(3,'managed',1,'tool_result','failed','failed','native rejection',1),
 (4,'managed',1,'tool_result','schema','schema','schema rejection',1);
 UPDATE managed_events SET tool_server='subfleet',tool='workflow_transition' WHERE id=4;
 INSERT INTO session_activity(task_id,created_at_ms,call_id,phase,diagnostic) VALUES
 ('managed',5,'no-echo','tool_call',NULL),('managed',6,'no-echo','tool_result','unobserved rejection');
 INSERT INTO session_activity(task_id,created_at_ms,managed_event) VALUES('managed',6,4);
 INSERT INTO session_activity(task_id,created_at_ms,call_id,phase)
 VALUES('managed',7,'with-echo','tool_call');
 INSERT INTO session_activity(task_id,created_at_ms,managed_event) VALUES('managed',8,2);
 INSERT INTO session_activity(task_id,created_at_ms,call_id,phase,diagnostic)
 VALUES('managed',9,'with-echo','tool_result','operator rejection for opaque at revision 4');
 INSERT INTO session_activity(task_id,created_at_ms,managed_event) VALUES('managed',10,3);`
	_, err = writer.ExecContext(ctx, failures)
	require.NoError(t, err)
	for _, limit := range []int{1, 2} {
		// Act by fetching a page containing the complete failing invocation.
		snapshot, readErr := monitor.GetTask(ctx, web.TaskQuery{
			ID: "managed",
			Page: web.TimelinePage{
				Before:       mo.None[int64](),
				After:        mo.None[int64](),
				AroundCursor: mo.None[int64](),
				Seek:         mo.None[int64](),
				Limit:        limit,
			},
		})
		// Assert the failed echo retains its identity, redacted request and distinct original diagnostic.
		require.NoError(t, readErr)
		require.True(t, snapshot.HasBefore)
		require.Len(t, snapshot.Timeline, limit+1)
		result := snapshot.Timeline[len(snapshot.Timeline)-1]
		echo := result.Chat.MustGet()
		require.False(t, result.Hidden)
		require.True(t, echo.ToolFailed)
		require.Equal(t, "subfleet", echo.ToolServer)
		require.Equal(t, "workflow_transition", echo.Tool)
		require.Equal(t, "advance", echo.ToolSubject)
		require.Equal(t, map[string]any{"to": "done"}, echo.ToolArgs)
		require.Equal(t, "operator rejection for opaque at revision 4", echo.Diagnostic)
		require.Equal(t, execution.EventKind(execution.ToolCall), snapshot.Timeline[len(snapshot.Timeline)-2].Kind)
	}

	// Act across the full snapshot and across a forward page with more than one visible row.
	all, err := monitor.GetTask(ctx, web.TaskQuery{
		ID: "managed",
		Page: web.TimelinePage{
			Before:       mo.None[int64](),
			After:        mo.None[int64](),
			AroundCursor: mo.None[int64](),
			Seek:         mo.None[int64](),
			Limit:        30,
		},
	})
	page, status, pageErr := repo.ReadTaskActivity(ctx, "managed", 0, 1, 200)
	// Assert only meaningful rows and one unmatched operator diagnostic remain, with an accurate drain flag.
	require.NoError(t, err)
	require.Len(t, all.Timeline, 6)
	require.Equal(t, "schema", all.Timeline[3].Chat.MustGet().ToolID)
	require.Empty(t, all.Timeline[3].Chat.MustGet().Diagnostic)
	require.Equal(t, time.UnixMilli(6).UTC(), all.Timeline[3].CreatedAt)
	require.True(t, all.Timeline[3].CompletedAt.IsNone())
	require.Equal(t, "unobserved rejection", all.Timeline[2].Chat.MustGet().Diagnostic)
	require.Equal(t, time.UnixMilli(5).UTC(), all.Timeline[2].CreatedAt)
	require.Equal(t, mo.Some(time.UnixMilli(6).UTC()), all.Timeline[2].CompletedAt)
	require.False(t, all.Timeline[2].Hidden)
	require.NoError(t, pageErr)
	require.Equal(t, webmonitor.TaskActivityOK, status)
	require.True(t, page.More)

	// Arrange a search that replaces the pending argument object and removes the directory filter.
	const read = `INSERT INTO managed_events(
 id,owner,attempt_id,kind,item_id,tool_id,tool_server,tool,body,tool_output,tool_subject,tool_args)
 VALUES(9,'managed',1,'tool_call','search','search','subfleet','workflow_find','',NULL,'/old','{"cwd":"/old"}'),
 (11,'managed',1,'tool_result','search','search','subfleet','workflow_find','raw envelope','{"runs":[]}',NULL,'{}');
 INSERT INTO session_activity(task_id,created_at_ms,managed_event) VALUES('managed',11,9),('managed',12,11);`
	_, err = writer.ExecContext(ctx, read)
	require.NoError(t, err)

	// Act by requesting task activity through the generated HTTP contract.
	handler := web.New(
		monitor,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
	)
	request := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/web/tasks/managed?limit=1", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	parsed, err := operator.ParseGetTaskResponse(response.Result())
	// Assert canonical identity, an explicit success flag, and a parsed empty list are present on the wire.
	require.NoError(t, err)
	require.NotNil(t, parsed.JSON200, string(parsed.Body))
	require.Len(t, parsed.JSON200.Timeline, 2)
	result := parsed.JSON200.Timeline[1]
	require.NotNil(t, result.Chat)
	require.Equal(t, time.UnixMilli(11).UTC(), result.CreatedAt)
	require.Equal(t, new(time.UnixMilli(12).UTC()), result.CompletedAt)
	require.Equal(t, new("subfleet"), result.Chat.ToolServer)
	require.Equal(t, new(false), result.Chat.ToolFailed)
	require.NotNil(t, result.WorkflowCall)
	require.Equal(t, "succeeded", string(result.WorkflowCall.State))
	require.Equal(t, new([]operator.WorkflowCallRun{}), result.WorkflowCall.Runs)
	require.Nil(t, result.Chat.ToolSubject)
	require.Equal(t, map[string]any{}, result.Chat.ToolArgs)
	require.Nil(t, result.WorkflowCall.Cwd)

	// Act by reading the same pair with another logical item.
	request = httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/web/tasks/managed?limit=2", nil)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	full, err := operator.ParseGetTaskResponse(response.Result())
	// Assert the pending scope is present only on the call; the settled view doesn't depend on paging.
	require.NoError(t, err)
	require.NotNil(t, full.JSON200, string(full.Body))
	require.Greater(t, len(full.JSON200.Timeline), 2)
	paired := full.JSON200.Timeline[len(full.JSON200.Timeline)-2:]
	require.Equal(t, new("/old"), paired[0].Chat.ToolSubject)
	require.Equal(t, new("/old"), paired[0].WorkflowCall.Cwd)
	require.Equal(t, result, paired[1])

	// Arrange another admitted call whose native failure reaches the stream first.
	const late = `INSERT INTO managed_calls(id,owner,epoch,attempt_id,tool)
 VALUES('late','managed',0,1,'workflow_transition');
 INSERT INTO session_activity(task_id,created_at_ms,call_id,phase) VALUES('managed',12,'late','tool_call');
 INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,tool_id,tool_server,tool,body,tool_failed)
 VALUES(12,'managed',1,'tool_result','late','late','subfleet','workflow_transition','native failure',1);
 INSERT INTO session_activity(task_id,created_at_ms,managed_event) VALUES('managed',13,12);`
	_, err = writer.ExecContext(ctx, late)
	require.NoError(t, err)
	source.CallCommitted("managed")
	// Act by waiting for the native failure before committing the journal diagnostic.
	native := nextManagedActivity(t, ctx, stream)
	for native.Chat.OrEmpty().ToolID != "late" {
		native = nextManagedActivity(t, ctx, stream)
	}
	// Assert the native failure initially has no operator diagnostic.
	require.Empty(t, native.Chat.MustGet().Diagnostic)

	// Act by committing the delayed journal result without another native event.
	_, err = writer.ExecContext(ctx, `INSERT INTO session_activity(task_id,created_at_ms,call_id,phase,diagnostic)
 VALUES('managed',14,'late','tool_result','delayed operator rejection');`)
	require.NoError(t, err)
	source.CallCommitted("managed")
	updated := nextManagedActivity(t, ctx, stream)
	// Assert an in-place correction retains the diagnostic before the duplicate journal row is hidden.
	require.True(t, updated.Update)
	require.Equal(t, native.Cursor, updated.Cursor)
	require.Equal(t, "delayed operator rejection", updated.Chat.MustGet().Diagnostic)
	require.True(t, nextManagedActivity(t, ctx, stream).Hidden)

	// Arrange a regular shell invocation observed before it moves to the background.
	const regular = `INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,tool_id,tool,tool_subject,tool_args)
 VALUES(13,'managed',1,'tool_call','shell','shell','bash','original command','{"command":"run"}');
 INSERT INTO session_activity(task_id,created_at_ms,managed_event) VALUES('managed',15,13);`
	_, err = writer.ExecContext(ctx, regular)
	require.NoError(t, err)
	source.CallCommitted("managed")
	call := nextManagedActivity(t, ctx, stream)

	// Act by writing the background confirmation through the managed event writer.
	tx, err := writer.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	marker := chat.Item{
		NestedTools:         nil,
		ID:                  "shell",
		AttemptID:           1,
		ToolID:              "shell",
		Tool:                "bash",
		ToolBackground:      true,
		InterruptedAnswerID: mo.None[string](),
		ToolArgs:            nil,
		ToolFailed:          false,
		Images:              nil,
		MessageID:           0,
		Text:                "",
		CallID:              "",
		TargetID:            "",
		Diagnostic:          "",
		Delivery:            "",
		Delta:               false,
		ToolServer:          "",
		ToolSubject:         "",
		ToolOutput:          "",
	}
	err = activity.Managed(ctx, tx, "managed", execution.EventKind(execution.ToolCall), marker, "")
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `UPDATE session_activity SET created_at_ms=16 WHERE managed_event=14`)
	require.NoError(t, err)
	require.NoError(t, tx.Commit())
	source.CallCommitted("managed")
	background := nextManagedActivity(t, ctx, stream)

	// Assert the second row is a non-terminal observation of the original invocation.
	require.Equal(t, execution.EventKind(execution.ToolCall), background.Kind)
	require.Equal(t, call.Chat.MustGet().ToolID, background.Chat.MustGet().ToolID)
	require.True(t, background.Chat.MustGet().ToolBackground)
	require.False(t, background.Hidden)
	require.True(t, background.CompletedAt.IsNone())

	// Act by delivering a late result without repeated arguments and subject.
	const lateResult = `INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,tool_id,tool_output)
 VALUES(15,'managed',1,'tool_result','shell','shell','done');
 INSERT INTO session_activity(task_id,created_at_ms,managed_event) VALUES('managed',17,15);`
	_, err = writer.ExecContext(ctx, lateResult)
	require.NoError(t, err)
	source.CallCommitted("managed")
	settled := nextManagedActivity(t, ctx, stream)

	// Assert the late result uses the original call's context and starts at the original call's timestamp.
	require.Equal(t, "bash", settled.Chat.MustGet().Tool)
	require.Equal(t, "original command", settled.Chat.MustGet().ToolSubject)
	require.Equal(t, map[string]any{"command": "run"}, settled.Chat.MustGet().ToolArgs)
	require.Equal(t, "done", settled.Chat.MustGet().Text)
	require.False(t, settled.Hidden)
	require.True(t, call.CompletedAt.IsNone())
	require.Equal(t, call.CreatedAt, settled.CreatedAt)
	require.Equal(t, time.UnixMilli(15).UTC(), settled.CreatedAt)
	require.Equal(t, mo.Some(time.UnixMilli(17).UTC()), settled.CompletedAt)
	for _, limit := range []int{1, 2} {
		// Act by paging the result with its invocation at both logical limits.
		page, pageErr := monitor.GetTask(ctx, web.TaskQuery{
			ID: "managed",
			Page: web.TimelinePage{
				Before:       mo.None[int64](),
				After:        mo.None[int64](),
				AroundCursor: mo.None[int64](),
				Seek:         mo.None[int64](),
				Limit:        limit,
			},
		})
		// Assert summary timing and sticky background state are independent of page size.
		require.NoError(t, pageErr)
		require.Len(t, page.Timeline, limit+2)
		for i, observed := range []web.TaskActivity{call, background, settled} {
			row := page.Timeline[len(page.Timeline)-3+i]
			require.Equal(t, observed.Cursor, row.Cursor)
			require.Equal(t, observed.Kind, row.Kind)
			require.Equal(t, call.CreatedAt, row.CreatedAt)
			require.Equal(t, settled.CompletedAt, row.CompletedAt)
			require.True(t, row.Chat.MustGet().ToolBackground)
			require.Equal(t, "original command", row.ToolPreview)
			require.Equal(t, observed.Chat.MustGet().Text, row.Chat.MustGet().Text)
		}
	}

	// Act and assert both directions reproduce canonical REST replay across all logical limits.
	assertTaskPageReplay(t, monitor, "managed")
}

// assertTaskPageReplay compares the complete raw rows, not just visible tool summaries.
func assertTaskPageReplay(t *testing.T, monitor *webmonitor.Service, id string) {
	t.Helper()
	q := web.TaskQuery{
		ID: id,
		Page: web.TimelinePage{
			Before:       mo.None[int64](),
			After:        mo.Some(int64(0)),
			AroundCursor: mo.None[int64](),
			Seek:         mo.None[int64](),
			Limit:        200,
		},
	}
	full, err := monitor.GetTask(t.Context(), q)
	require.NoError(t, err)
	require.False(t, full.HasAfter)
	for _, limit := range []int{1, 2, 50} {
		for _, forward := range []bool{true, false} {
			q.Page = web.TimelinePage{
				Before:       mo.None[int64](),
				After:        mo.TupleToOption(int64(0), forward),
				AroundCursor: mo.None[int64](),
				Seek:         mo.None[int64](),
				Limit:        limit,
			}
			var all []web.TaskActivity
			for {
				page, err := monitor.GetTask(t.Context(), q)
				require.NoError(t, err)
				require.NotEmpty(t, page.Timeline)
				if forward {
					all = append(all, page.Timeline...)
					if !page.HasAfter {
						break
					}
					q.Page.After = mo.Some(page.Timeline[len(page.Timeline)-1].Cursor)
				} else {
					all = append(page.Timeline, all...)
					if !page.HasBefore {
						break
					}
					q.Page.Before = mo.Some(page.Timeline[0].Cursor)
				}
				require.Less(t, len(all), len(full.Timeline), "pagination did not progress")
			}
			require.Equal(t, full.Timeline, all, "limit=%d forward=%t", limit, forward)
		}
	}
}

// nextManagedActivity ignores notification-only frames while collecting task activity.
func nextManagedActivity(t *testing.T, ctx context.Context, stream web.TranscriptStream) web.TaskActivity {
	t.Helper()
	for {
		event, err := stream.ReadNext(ctx)
		require.NoError(t, err)
		if activity, ok := event.Activity.Get(); ok {
			return activity
		}
	}
}

// TestManagedToolIndexesAndServerInheritance verifies tool lookup indexes exist and server
// inheritance keeps first-call precedence when querying native subfleet evidence.
func TestManagedToolIndexesAndServerInheritance(t *testing.T) {
	t.Parallel()
	// Arrange a migrated repository with direct, inherited, and overridden-first-call tool events.
	repo, writer := openOperatorRepo(t)
	ctx := t.Context()
	seedOrchestrator(t, writer, "indexed", mo.None[string]())
	const seed = `INSERT INTO managed_chats(orchestrator_id,configuration) VALUES('indexed','Review');
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES('indexed','{}',1,1,'ready');
 INSERT INTO managed_attempts(owner,id,delivery) VALUES('indexed',1,'acknowledged');
 INSERT INTO managed_calls(id,owner,epoch,attempt_id,tool) VALUES
 ('call-inh','indexed',0,1,'workflow_transition'),
 ('call-oth','indexed',0,1,'workflow_transition');
 INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,tool_id,tool_server,tool,tool_args) VALUES
 (1,'indexed',1,'tool_call','a','tool-inherited','subfleet','workflow_transition','{"to":"done"}'),
 (2,'indexed',1,'tool_call','b','tool-other-first','other','workflow_transition','{"to":"other"}'),
 (3,'indexed',1,'tool_call','b','tool-other-first','subfleet','workflow_transition','{"to":"late"}'),
 (4,'indexed',1,'tool_call','c','tool-regular',NULL,'bash','{"command":"echo hi"}');
 INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,tool_id,body,tool_failed) VALUES
 (5,'indexed',1,'tool_result','a','tool-inherited','inherited failure',1),
 (6,'indexed',1,'tool_result','b','tool-other-first','other failure',1),
 (7,'indexed',1,'tool_result','c','tool-regular','hi',0);
 INSERT INTO session_activity(task_id,created_at_ms,call_id,phase) VALUES
 ('indexed',1,'call-inh','tool_call'),
 ('indexed',2,'call-oth','tool_call');
 INSERT INTO session_activity(task_id,created_at_ms,managed_event) VALUES
 ('indexed',3,1),('indexed',4,2),('indexed',5,3),('indexed',6,4);
 INSERT INTO session_activity(task_id,created_at_ms,call_id,phase,diagnostic) VALUES
 ('indexed',7,'call-inh','tool_result','journal inherited'),
 ('indexed',8,'call-oth','tool_result','journal unmatched');
 INSERT INTO session_activity(task_id,created_at_ms,managed_event) VALUES
 ('indexed',9,5),('indexed',10,6),('indexed',11,7);`
	_, err := writer.ExecContext(ctx, seed)
	require.NoError(t, err)

	// Act by inspecting SQLite indexes created for managed_events.
	rows, err := writer.QueryContext(
		ctx,
		`SELECT name FROM sqlite_master WHERE type='index' AND tbl_name='managed_events'`,
	)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	var indexes []string
	for rows.Next() {
		var name string
		require.NoError(t, rows.Scan(&name))
		indexes = append(indexes, name)
	}
	require.NoError(t, rows.Err())

	// Assert both tool lookup indexes exist.
	require.Contains(t, indexes, "managed_tools")
	require.Contains(t, indexes, "managed_tool_server")

	// Act by reading raw attempt evidence directly to confirm readNativeAttempts excludes other-first results.
	activity, status, err := repo.ReadTaskActivity(ctx, "indexed", 0, 50, 200)
	require.NoError(t, err)
	require.Equal(t, webmonitor.TaskActivityOK, status)

	// Assert native attempt evidence includes inherited subfleet rows and direct subfleet rows only.
	nativeTools := make([]string, 0, len(activity.Attempts[1].Native))
	for _, fact := range activity.Attempts[1].Native {
		nativeTools = append(nativeTools, string(fact.Kind)+":"+fact.Item.ToolID)
	}
	require.Equal(
		t,
		[]string{"tool_call:tool-inherited", "tool_call:tool-other-first", "tool_result:tool-inherited"},
		nativeTools,
	)

	// Act by projecting the task page through the web monitor.
	monitor := newCheckoutMonitor(repo, live.New(), nil, nil, "")
	page, err := monitor.GetTask(ctx, web.TaskQuery{
		ID: "indexed",
		Page: web.TimelinePage{
			Before:       mo.None[int64](),
			After:        mo.None[int64](),
			AroundCursor: mo.None[int64](),
			Seek:         mo.None[int64](),
			Limit:        50,
		},
	})
	require.NoError(t, err)

	// Assert only the inherited subfleet result pairs with the journal diagnostic while other-first does not.
	byItem := make(map[string]web.TaskActivity, len(page.Timeline))
	for i := range page.Timeline {
		row := page.Timeline[i]
		if row.Kind == execution.EventKind(execution.ToolResult) && row.Chat.OrEmpty().ToolID != "" {
			byItem[row.Chat.OrEmpty().ToolID] = row
		}
	}
	inherited := byItem["tool-inherited"]
	require.Equal(t, "subfleet", inherited.Chat.MustGet().ToolServer)
	require.Equal(t, "journal inherited", inherited.Chat.MustGet().Diagnostic)
	otherFirst := byItem["tool-other-first"]
	require.Equal(t, "other", otherFirst.Chat.MustGet().ToolServer)
	require.Empty(t, otherFirst.Chat.MustGet().Diagnostic)
}
