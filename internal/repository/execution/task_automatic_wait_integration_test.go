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
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	store "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	"github.com/n-r-w/subfleet/internal/usecase/live"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
)

// TestAutomaticWaitJournal keeps private observations out of task timelines while retaining their evidence.
func TestAutomaticWaitJournal(t *testing.T) {
	t.Parallel()
	// Arrange an active managed generation and a visible history row.
	db, writer := openStores(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	repo := store.New(db, nil)
	source := live.New()
	monitor := newCheckoutMonitor(inspection.New(db.Reader), source, nil, nil, "")
	const active = `UPDATE orchestrators SET managed_epoch=7,physical_cwd='' WHERE id='orch-1';
 INSERT INTO managed_chats(orchestrator_id,configuration) VALUES('orch-1','Review');
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES('orch-1','{}',1,1,'working');
 INSERT INTO managed_attempts(owner,id,delivery) VALUES('orch-1',1,'acknowledged');
 INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,body) VALUES(1,'orch-1',1,'text','note','Visible note');
 INSERT INTO session_activity(task_id,created_at_ms,managed_event) VALUES('orch-1',1,1);`
	_, err := writer.ExecContext(ctx, active)
	require.NoError(t, err)
	query := web.TaskQuery{
		ID: "orch-1",
		Page: web.TimelinePage{
			Before:       mo.None[int64](),
			After:        mo.None[int64](),
			AroundCursor: mo.None[int64](),
			Seek:         mo.None[int64](),
			Limit:        30,
		},
	}
	owner := mcp.CallOwner{
		Owner: query.ID,
		Epoch: mo.Some[int64](7),
	}
	call := mcp.Invocation{
		Tool:     delegation.AutomaticWait,
		LocalIDs: []string{"sf-1"},
		Timeout:  time.Second,
	}

	// Act by opening an automatic wait without a response.
	_, err = repo.BeginCall(ctx, owner, "timed-out", call)
	require.NoError(t, err)
	open, err := monitor.GetTask(ctx, query)

	// Assert the active call advances the watermark without masquerading as manual waiting.
	require.NoError(t, err)
	require.Len(t, open.Timeline, 1)
	require.Greater(t, open.Cursor, open.Timeline[0].Cursor)
	require.False(t, open.Task.Waiting)

	// Arrange a stream at the nonzero durable watermark with the accepted task digest.
	changes, err := monitor.OpenStream(ctx, web.StreamRequest{
		Monitor:     false,
		MonitorOnly: false,
		TaskDigest:  mo.Some(open.MetadataDigest),
		FleetCut:    mo.None[string](),
		OutcomesCut: mo.None[string](),
		TaskID:      mo.Some(query.ID),
		SessionID:   mo.None[string](),
		AfterSeq:    open.Cursor,
	})
	require.NoError(t, err)
	t.Cleanup(changes.Close)
	// Act by reading the opening frame.
	sync, err := changes.ReadNext(ctx)
	// Assert the nonzero snapshot is confirmed without a task invalidation.
	require.NoError(t, err)
	require.Equal(t, web.StreamEventStreamSynced, sync.Kind)
	require.Equal(t, mo.Some(true), sync.Sync.MustGet().TaskSynced)

	// Act by publishing an authoritative zero snapshot and reading the Operator detail response.
	source.PublishBackgroundProgress(query.ID, 7, 1, chat.BackgroundProgress{})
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
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/web/tasks/orch-1", nil))
	working, err := operator.ParseGetTaskResponse(response.Result())

	// Assert zero counts are present without new durable activity and only a cursor-free invalidation is produced.
	require.NoError(t, err)
	require.NotNil(t, working.JSON200, string(working.Body))
	require.Equal(t, open.Cursor, working.JSON200.Cursor)
	require.Equal(t, &operator.WebTaskBackground{
		Commands:  0,
		Subagents: 0,
	}, working.JSON200.Task.Background)
	require.False(t, working.JSON200.Task.Waiting)
	for _, kind := range []web.StreamEventKind{web.StreamEventFleetChanged, web.StreamEventTaskChanged} {
		event, readErr := changes.ReadNext(ctx)
		require.NoError(t, readErr)
		require.Equal(t, kind, event.Kind)
		require.True(t, event.Activity.IsNone())
	}

	// Act by entering a wait for both sources with a Research stage and read list, detail, and board responses.
	const (
		allTasksPath      = "/api/v1/web/tasks"
		filteredTasksPath = "/api/v1/web/tasks?stage=research&stage=none"
		detailTaskPath    = "/api/v1/web/tasks/orch-1"
		boardPath         = "/api/v1/web/board"
	)
	_, err = writer.ExecContext(ctx, `UPDATE work_stages SET sort_order=3 WHERE id='research';
 UPDATE orchestrators SET work_stage_id='research' WHERE id='orch-1';`)
	require.NoError(t, err)
	parked := chat.BackgroundProgress{
		Waiting:   true,
		Subagents: 2,
		Commands:  1,
	}
	source.PublishBackgroundProgress(query.ID, 7, 1, parked)
	allTasksRec := httptest.NewRecorder()
	handler.ServeHTTP(allTasksRec, httptest.NewRequestWithContext(ctx, http.MethodGet, allTasksPath, nil))
	allTasks, err := operator.ParseGetTasksResponse(allTasksRec.Result())
	require.NoError(t, err)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequestWithContext(ctx, http.MethodGet, filteredTasksPath, nil))
	tasks, err := operator.ParseGetTasksResponse(response.Result())
	require.NoError(t, err)
	detailRec := httptest.NewRecorder()
	handler.ServeHTTP(detailRec, httptest.NewRequestWithContext(ctx, http.MethodGet, detailTaskPath, nil))
	detailResp, err := operator.ParseGetTaskResponse(detailRec.Result())
	require.NoError(t, err)
	boardRec := httptest.NewRecorder()
	handler.ServeHTTP(boardRec, httptest.NewRequestWithContext(ctx, http.MethodGet, boardPath, nil))
	boardResp, err := operator.ParseGetBoardResponse(boardRec.Result())
	require.NoError(t, err)

	// Assert list, detail, and board carry live background/waiting with work_stage; board groups by stage category.
	wantBackground := &operator.WebTaskBackground{
		Commands:  1,
		Subagents: 2,
	}
	wantStage := &operator.WebTaskWorkStage{
		Id:        "research",
		Name:      "Research",
		Category:  operator.WebWorkStageCategoryResearch,
		SortOrder: 3,
	}
	for _, listResp := range []*operator.GetTasksResponse{allTasks, tasks} {
		require.NotNil(t, listResp.JSON200, string(listResp.Body))
		require.Len(t, listResp.JSON200.Tasks, 1)
		require.Equal(t, wantBackground, listResp.JSON200.Tasks[0].Task.Background)
		require.True(t, listResp.JSON200.Tasks[0].Task.Waiting)
		require.Equal(t, wantStage, listResp.JSON200.Tasks[0].Task.WorkStage)
	}
	require.NotNil(t, detailResp.JSON200, string(detailResp.Body))
	require.Equal(t, wantBackground, detailResp.JSON200.Task.Background)
	require.True(t, detailResp.JSON200.Task.Waiting)
	require.Equal(t, wantStage, detailResp.JSON200.Task.WorkStage)
	require.NotNil(t, boardResp.JSON200, string(boardResp.Body))
	require.Equal(t, 1, boardResp.JSON200.Counts.Research)
	require.Equal(t, 0, boardResp.JSON200.Counts.Waiting)
	require.Len(t, boardResp.JSON200.Lanes, 1)
	require.Len(t, boardResp.JSON200.Lanes[0].Research.Tasks, 1)
	require.Equal(t, wantBackground, boardResp.JSON200.Lanes[0].Research.Tasks[0].Background)
	require.True(t, boardResp.JSON200.Lanes[0].Research.Tasks[0].Waiting)
	require.Equal(t, wantStage, boardResp.JSON200.Lanes[0].Research.Tasks[0].WorkStage)
	source.ClearBackgroundProgress(query.ID, 7)

	// Act by finishing one observation with accounting and another with an original error.
	require.NoError(t, repo.FinishCall(ctx, "timed-out", mcp.CallCompletion{
		Wait: mo.Some(mcp.WaitResult{
			Results:          nil,
			InactiveLocalIDs: call.LocalIDs,
			TimedOut:         true,
		}),
		Canceled:   false,
		Diagnostic: "",
	}))
	_, err = repo.BeginCall(ctx, owner, "failed-read", call)
	require.NoError(t, err)
	const diagnostic = "automatic observation failure"
	require.NoError(t, repo.FinishCall(ctx, "failed-read", mcp.CallCompletion{
		Wait:       mo.None[mcp.WaitResult](),
		Canceled:   false,
		Diagnostic: diagnostic,
	}))

	// Assert diagnostics, target accounting and the activity watermark survive without visible actions.
	var timedOut, inactive bool
	require.NoError(t, writer.QueryRowContext(ctx, `SELECT timed_out,inactive FROM managed_calls
 JOIN call_targets ON call_id=id WHERE id='timed-out'`).Scan(&timedOut, &inactive))
	require.True(t, timedOut)
	require.True(t, inactive)
	var saved string
	require.NoError(t, writer.QueryRowContext(ctx, `SELECT diagnostic FROM session_activity
 WHERE call_id='failed-read' AND phase='tool_result'`).Scan(&saved))
	require.Equal(t, diagnostic, saved)
	failed, err := monitor.GetTask(ctx, query)
	require.NoError(t, err)
	require.Len(t, failed.Timeline, 1)
	require.True(t, failed.Task.Background.IsNone())
	require.Greater(t, failed.Cursor, open.Cursor)

	// Act by retiring the proof and committing a visible request failure after the hidden rows.
	const retired = `UPDATE orchestrators SET token_hash=NULL,managed_epoch=NULL WHERE id='orch-1';
 UPDATE managed_conversations SET status='failed' WHERE owner='orch-1';
 INSERT INTO managed_events(id,owner,attempt_id,kind,item_id,outcome,diagnostic)
 VALUES(2,'orch-1',1,'turn_finished','failed','failed','Request failed');
 INSERT INTO session_activity(task_id,created_at_ms,managed_event) VALUES('orch-1',2,2);`
	_, err = writer.ExecContext(ctx, retired)
	require.NoError(t, err)
	query.Page.After = mo.Some(open.Timeline[0].Cursor)
	next, err := monitor.GetTask(ctx, query)

	// Assert pagination and stream resume skip hidden actions without dropping visible activity.
	require.NoError(t, err)
	require.Len(t, next.Timeline, 1)
	require.Equal(t, execution.TurnFinished, next.Timeline[0].Kind)
	require.Equal(t, "Request failed", next.Timeline[0].Chat.MustGet().Diagnostic)
	stream, err := monitor.OpenStream(ctx, web.StreamRequest{
		Monitor:     false,
		MonitorOnly: false,
		TaskDigest:  mo.None[string](),
		FleetCut:    mo.None[string](),
		OutcomesCut: mo.None[string](),
		TaskID:      mo.Some(query.ID),
		SessionID:   mo.None[string](),
		AfterSeq:    failed.Cursor,
	})
	require.NoError(t, err)
	t.Cleanup(stream.Close)
	require.Equal(t, next.Timeline[0].Cursor, nextManagedActivity(t, ctx, stream).Cursor)
}
