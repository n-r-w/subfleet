//go:build !integration

package web

import (
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"testing/fstest"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/domain/workstage"
)

// expectedCSP pins the HTTP policy, including WebAssembly and blob workers for local diagrams.
const expectedCSP = "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; worker-src 'self' blob:; " +
	"style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; " +
	"connect-src 'self'; object-src 'none'; base-uri 'self'; frame-ancestors 'none'"

func makeSessionSummary(id string, now time.Time) SessionSummary {
	return SessionSummary{
		MemoryEligible:     false,
		TranscriptCursor:   0,
		Waiting:            false,
		StoppedBy:          mo.None[string](),
		ID:                 id,
		LocalID:            "loc-" + id,
		OrchestratorID:     "orch-1",
		RootOrchestratorID: "orch-1",
		ParentSessionID:    mo.None[string](),
		Agent:              "coder",
		Initiator:          "orchestrator",
		CWD:                "/repos/demo",
		PhysicalCWD:        "/repos/demo",
		Status:             execution.Idle,
		Outcome:            mo.Some(execution.Completed),
		Description:        "test session",
		HasWriteFault:      false,
		WriteFault:         mo.None[execution.FailureError](),
		Failure:            mo.None[execution.FailureError](),
		ContextUsage:       mo.None[execution.ContextUsage](),
		SessionUsage:       mo.None[execution.SessionUsage](),
		CreatedAt:          now,
		UpdatedAt:          now,
		LastTurnAt:         mo.Some(now),
		LastActivityAt:     mo.Some(now),
		LatestActivityAt:   now,
	}
}

func makeTranscriptEntry(index int, kind, status string, now time.Time) TranscriptEntry {
	return TranscriptEntry{
		NestedTools:         nil,
		Index:               index,
		Kind:                kind,
		Hidden:              false,
		TurnNumber:          1,
		CreatedAt:           now,
		CompletedAt:         mo.None[time.Time](),
		Settlement:          "",
		EventKind:           "",
		Outcome:             "",
		ToolName:            "",
		ToolServer:          "",
		WorkflowCall:        mo.None[WorkflowCall](),
		ToolState:           "",
		ToolBackground:      false,
		ToolPreview:         "",
		ToolPayloadDeferred: false,
		Text:                "",
		Detail:              "",
		Subject:             "",
		Result:              "",
		ToolArgs:            nil,
		FileLinks:           nil,
		Workflow:            mo.None[workflow.Event](),
		Subagent:            mo.None[TranscriptSubagentCall](),
		Status:              status,
	}
}

func makeSubagentCall(op, callState string) TranscriptSubagentCall {
	return TranscriptSubagentCall{
		Op:                     op,
		State:                  callState,
		TargetRole:             "",
		TargetSessionID:        "",
		SessionIDs:             nil,
		CWD:                    "",
		Description:            "",
		Prompt:                 "",
		Message:                "",
		TimeoutSeconds:         mo.None[float64](),
		RawResult:              "",
		ErrorText:              "",
		ListParsed:             false,
		StartedID:              "",
		WaitParsed:             false,
		WaitTimeout:            false,
		StatusParsed:           false,
		StopOutcome:            "",
		WaitResults:            nil,
		WaitInactiveSessionIDs: nil,
		Sessions:               nil,
		InitSubagents:          nil,
		ListItems:              nil,
		AvailableWorkflows:     nil,
	}
}

// TestTranscriptBackgroundWire verifies that both transcript wire shapes expose only a true background marker.
func TestTranscriptBackgroundWire(t *testing.T) {
	t.Parallel()
	// Arrange the same pending tool in foreground and background states.
	entry := makeTranscriptEntry(0, "tool", "info", time.Unix(1, 0).UTC())
	entry.ToolState = "pending"
	for _, background := range []bool{false, true} {
		entry.ToolBackground = background
		// Act by encoding the session history and direct transcript projections.
		for _, wire := range []any{mapSessionTranscriptEntry(&entry), mapTranscriptEntry(&entry)} {
			encoded, err := json.Marshal(wire)
			require.NoError(t, err)
			// Assert an unset marker is omitted rather than encoded as false.
			if background {
				require.Contains(t, string(encoded), `"tool_background":true`)
			} else {
				require.NotContains(t, string(encoded), `"tool_background"`)
			}
		}
	}
}

// TestGetSessionDetailOmitsInitRawResultAndPreservesEmptyStrings checks JSON parity and init raw_result omission.
func TestGetSessionDetailOmitsInitRawResultAndPreservesEmptyStrings(t *testing.T) {
	t.Parallel()
	// Arrange detail response with empty response, init subagent, wait result, tool args, and workflow event.
	ctrl := gomock.NewController(t)
	monitor := NewMockMonitorUsecase(ctrl)
	reloader := NewMockReloadUsecase(ctrl)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	initCall := makeSubagentCall("init", "succeeded")
	initCall.RawResult = `{"orchestrator_token":"must-not-appear"}`
	initCall.InitSubagents = []TranscriptSubagentListItem{{Name: "coder", Description: "writes code"}}
	initCall.AvailableWorkflows = []TranscriptSubagentWorkflowItem{{ID: "wf-1", Description: "coding flow"}}
	initEntry := makeTranscriptEntry(0, "subagent", "success", now)
	initEntry.Subagent = mo.Some(initCall)

	waitCall := makeSubagentCall("subagent_wait", "succeeded")
	waitCall.RawResult = `{"results":[]}`
	waitCall.WaitParsed = true
	waitCall.SessionIDs = []string{"sf-child-1", "sf-child-2"}
	waitCall.TimeoutSeconds = mo.Some(60.0)
	waitCall.WaitResults = []TranscriptSubagentWaitResult{
		{ID: "sf-child-1", Outcome: "completed", StoppedBy: mo.None[string](), Response: mo.Some("")},
		{ID: "sf-child-2", Outcome: "stopped", StoppedBy: mo.Some("user"), Response: mo.None[string]()},
	}
	waitCall.WaitInactiveSessionIDs = []string{"sf-child-3"}
	waitCall.Sessions = []TranscriptSubagentStatusSession{
		{ID: "sf-child-1", Subagent: "coder", Description: "d", Status: "idle", Outcome: "completed"},
	}
	waitEntry := makeTranscriptEntry(1, "subagent", "success", now)
	waitEntry.Subagent = mo.Some(waitCall)

	wfEntry := makeTranscriptEntry(2, "workflow", "info", now)
	wfEntry.Workflow = mo.Some(workflow.Event{
		RunID:      "run-1",
		WorkflowID: "wf-1",
		Revision:   1,
		Kind:       workflow.EventActivate,
		From:       mo.None[workflow.StageRef](),
		To: mo.Some(workflow.StageRef{
			ID:      "plan",
			Summary: "Plan work",
		}),
		Ground:            mo.None[string](),
		Basis:             mo.None[string](),
		Reason:            mo.None[string](),
		SuccessorID:       mo.None[string](),
		SuccessorWorkflow: mo.None[string](),
		SuccessorStage:    mo.None[workflow.StageRef](),
		CreatedAt:         now,
	})

	toolEntry := makeTranscriptEntry(3, "tool", "warning", now)
	toolEntry.Settlement = "interrupted"
	toolEntry.ToolName = "bash"
	toolEntry.ToolState = "failed"
	links := []TranscriptFileLink{{RawTarget: "x#L2", Token: "grant", LineStart: mo.Some(2), LineEnd: mo.None[int]()}}
	toolEntry.ToolArgs = []TranscriptToolArgument{{Key: "path", Value: "x#L2", FileLinks: links}}
	answer := makeTranscriptEntry(4, "answer", "success", now)
	answer.FileLinks = links

	page := TimelinePage{
		Before:       mo.None[int64](),
		After:        mo.None[int64](),
		AroundCursor: mo.None[int64](),
		Seek:         mo.None[int64](),
		Limit:        50,
	}
	var history []SessionActivity
	for i, entry := range []TranscriptEntry{initEntry, waitEntry, wfEntry, toolEntry, answer} {
		history = append(history, SessionActivity{
			Cursor:          int64(i + 1),
			Seq:             int64(i + 1),
			PromptNumber:    1,
			CreatedAt:       now,
			Kind:            execution.Output,
			Slot:            0,
			Entry:           mo.Some(entry),
			ChildSettlement: mo.None[ChildSettlement](),
			Action:          mo.None[SessionAction](),
			Outcome:         mo.None[execution.Outcome](),
			StoppedBy:       mo.None[string](),
		})
	}
	monitor.EXPECT().GetSessionDetail(gomock.Any(), SessionQuery{
		ID:   "sf-missing",
		Page: page,
	}).Return(SessionDetailView{}, ErrUnknownSession)
	monitor.EXPECT().GetSessionDetail(gomock.Any(), SessionQuery{
		ID:   "sf-err",
		Page: page,
	}).Return(SessionDetailView{}, errors.New("boom"))
	monitor.EXPECT().GetSessionDetail(gomock.Any(), SessionQuery{
		ID:   "sf-1",
		Page: page,
	}).Return(SessionDetailView{
		HomePath: mo.None[string](),
		HostUser: mo.Some("daemon-user"),
		Cursor:   0,
		History:  history,
		Position: HistoryPosition{
			Before:  0,
			Within:  5,
			After:   0,
			Indices: []int64{0, 1, 2, 3, 4},
		},
		ProjectKey:   "p_abc",
		LastEventSeq: 4,
		Session: SessionDetail{
			Summary:       makeSessionSummary("sf-1", now),
			Backend:       "local",
			Driver:        "pi_rpc",
			Model:         mo.Some("sonnet"),
			Thinking:      mo.Some("high"),
			LastEventSeq:  4,
			HasRuntime:    true,
			Response:      mo.Some(""),
			TurnStartedAt: mo.Some(now),
		},
		HasBefore:     false,
		HasAfter:      false,
		ActiveTurn:    mo.None[int64](),
		SubagentRoles: nil,
	}, nil)

	svc := New(
		monitor,
		NewMockFileUsecase(ctrl),
		reloader,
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
		nil, nil,
	)

	// Act for missing, failing, and present sessions.
	rec404 := httptest.NewRecorder()
	svc.ServeHTTP(
		rec404,
		httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/sessions/sf-missing", http.NoBody),
	)
	rec500 := httptest.NewRecorder()
	svc.ServeHTTP(
		rec500,
		httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/sessions/sf-err", http.NoBody),
	)
	rec200 := httptest.NewRecorder()
	svc.ServeHTTP(
		rec200,
		httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/sessions/sf-1", http.NoBody),
	)

	// Assert 404/500, non-null empty subagent_roles, omitted init raw_result, and explicit-empty response parity.
	require.Equal(t, http.StatusNotFound, rec404.Code)
	require.Equal(t, http.StatusInternalServerError, rec500.Code)
	require.Equal(t, http.StatusOK, rec200.Code)

	var body map[string]any
	require.NoError(t, json.Unmarshal(rec200.Body.Bytes(), &body))
	require.Equal(t, "daemon-user", body["host_user"])
	require.Equal(t, map[string]any{}, body["subagent_roles"])

	sessMap := body["session"].(map[string]any)
	respVal, hasResp := sessMap["response"]
	require.True(t, hasResp, "explicit empty session response must be present in JSON")
	require.Empty(t, respVal)

	require.NotContains(t, body, "entries")
	rows := body["history"].([]any)
	require.Len(t, rows, 5)
	entries := make([]any, 0, len(rows))
	for _, row := range rows {
		entry := row.(map[string]any)["entry"].(map[string]any)
		require.NotContains(t, entry, "index")
		entries = append(entries, entry)
	}
	wantLinks := []any{map[string]any{"raw_target": "x#L2", "token": "grant", "line_start": float64(2)}}
	require.Equal(t, wantLinks, entries[4].(map[string]any)["file_links"])
	require.Equal(t, wantLinks, entries[3].(map[string]any)["tool_args"].([]any)[0].(map[string]any)["file_links"])

	initSub := entries[0].(map[string]any)["subagent"].(map[string]any)
	_, hasInitRaw := initSub["raw_result"]
	require.False(t, hasInitRaw, "init subagent call must omit raw_result")

	waitSub := entries[1].(map[string]any)["subagent"].(map[string]any)
	require.JSONEq(t, `{"results":[]}`, waitSub["raw_result"].(string))
	require.NotContains(t, waitSub, "mode")
	require.Equal(t, []any{"sf-child-3"}, waitSub["wait_inactive_session_ids"])
	waitResults := waitSub["wait_results"].([]any)
	firstWait := waitResults[0].(map[string]any)
	firstWaitResp, hasFirstWaitResp := firstWait["response"]
	require.True(t, hasFirstWaitResp, "explicit empty wait result response must be present")
	require.Empty(t, firstWaitResp)
	secondWait := waitResults[1].(map[string]any)
	require.Equal(t, "user", secondWait["stopped_by"])
	_, hasSecondWaitResp := secondWait["response"]
	require.False(t, hasSecondWaitResp, "absent wait result response must be omitted")

	// Arrange another successful projection without host metadata.
	monitor.EXPECT().GetSessionDetail(gomock.Any(), SessionQuery{
		ID:   "sf-2",
		Page: page,
	}).Return(SessionDetailView{}, nil)

	// Act through the session route.
	unknown := workspaceHTTP(t, svc, http.MethodGet, "/api/v1/sessions/sf-2", "")

	// Assert the optional username is omitted from the wire response.
	require.Equal(t, http.StatusOK, unknown.Code)
	var unknownBody map[string]any
	require.NoError(t, json.Unmarshal(unknown.Body.Bytes(), &unknownBody))
	require.NotContains(t, unknownBody, "host_user")
}

// TestTaskWireOutcome verifies optional outcomes and work stages remain independent of lifecycle status.
func TestTaskWireOutcome(t *testing.T) {
	t.Parallel()
	// Arrange task headers whose lifecycle status is independent of the recorded outcome.
	for _, tc := range []struct {
		kind    TaskKind
		status  string
		outcome mo.Option[execution.Outcome]
	}{
		{kind: TaskManaged, status: "finished", outcome: mo.Some(execution.Stopped)},
		{kind: TaskManaged, status: "finished", outcome: mo.Some(execution.Completed)},
		{kind: TaskManaged, status: "failed", outcome: mo.Some(execution.Failed)},
		{kind: TaskExternal, status: "external", outcome: mo.None[execution.Outcome]()},
	} {
		task := Task{
			ArchivedAt:    mo.None[time.Time](),
			Waiting:       false,
			Background:    mo.None[chat.BackgroundProgress](),
			ID:            "task",
			Title:         "Task",
			Status:        tc.status,
			Outcome:       tc.outcome,
			Origin:        "unknown",
			Kind:          tc.kind,
			Configuration: mo.None[string](),
			Initiator:     mo.None[string](),
			CWD:           mo.None[string](),
			PhysicalCWD:   mo.None[string](),
			Project:       TaskProject{},
			Worktree:      mo.None[TaskWorktree](),
			WorkStage: mo.TupleToOption(workstage.Stage{
				ID:        "qa",
				Name:      "QA",
				Category:  workstage.CategoryWaiting,
				SortOrder: 1,
			}, tc.kind == TaskManaged),
			ActiveCount:      0,
			CreatedAt:        time.Time{},
			LatestActivityAt: time.Time{},
			Workflow:         mo.None[TaskWorkflow](),
		}

		// Act by mapping and encoding the shared task header.
		encoded, err := json.Marshal(mapTask(&task, false))
		require.NoError(t, err)
		var body map[string]any
		require.NoError(t, json.Unmarshal(encoded, &body))

		// Assert terminal values are preserved verbatim and absence means no key, not null.
		require.NotContains(t, body, "background")
		require.Equal(t, tc.status, body["status"])
		if outcome, ok := tc.outcome.Get(); ok {
			require.Equal(t, string(outcome), body["outcome"])
		} else {
			require.NotContains(t, body, "outcome")
		}
		if tc.kind == TaskManaged {
			require.Equal(
				t,
				map[string]any{"id": "qa", "name": "QA", "category": "waiting", "sort_order": float64(1)},
				body["work_stage"],
			)
		} else {
			require.NotContains(t, body, "work_stage")
		}
	}
}

// TestConversationReferences verifies the optional wire values for tasks and session headers.
func TestConversationReferences(t *testing.T) {
	t.Parallel()
	// Arrange managed and delegated identities in the same project.
	task := Task{
		ArchivedAt:       mo.None[time.Time](),
		Waiting:          false,
		Background:       mo.None[chat.BackgroundProgress](),
		ID:               "orch-1",
		Title:            "",
		Status:           "",
		Outcome:          mo.None[execution.Outcome](),
		Origin:           "",
		Kind:             TaskManaged,
		Configuration:    mo.None[string](),
		Initiator:        mo.None[string](),
		CWD:              mo.None[string](),
		PhysicalCWD:      mo.None[string](),
		Project:          TaskProject{},
		Worktree:         mo.None[TaskWorktree](),
		WorkStage:        mo.None[workstage.Stage](),
		ActiveCount:      0,
		CreatedAt:        time.Time{},
		LatestActivityAt: time.Time{},
		Workflow:         mo.None[TaskWorkflow](),
	}
	detail := SessionDetail{
		Summary:       makeSessionSummary("sf-1", time.Time{}),
		Backend:       "",
		Driver:        "",
		Model:         mo.None[string](),
		Thinking:      mo.None[string](),
		LastEventSeq:  0,
		HasRuntime:    false,
		Response:      mo.None[string](),
		TurnStartedAt: mo.None[time.Time](),
	}
	detail.Summary.MemoryEligible = true

	// Act and assert: when enabled, both summary and detail expose the same subagent reference.
	require.Equal(t, new("mref_EAEOXQ"), mapTask(&task, true).MemoryRef)
	require.Equal(t, new("mref_GAGH9A"), mapWebSessionSummary(&detail.Summary, true).MemoryRef)
	require.Equal(t, new("mref_GAGH9A"), mapWebSessionDetail(&detail, true).MemoryRef)

	// Act and assert: disabled memory suppresses even otherwise eligible references.
	require.Nil(t, mapTask(&task, false).MemoryRef)
	require.Nil(t, mapWebSessionDetail(&detail, false).MemoryRef)

	// Act and assert: enabled memory does not expose excluded or external conversations.
	task.Project.MemoryExcluded = true
	detail.Summary.MemoryEligible = false
	require.Nil(t, mapTask(&task, true).MemoryRef)
	require.Nil(t, mapWebSessionSummary(&detail.Summary, true).MemoryRef)
	task.Project.MemoryExcluded, task.Kind = false, TaskExternal
	require.Nil(t, mapTask(&task, true).MemoryRef)
}

// TestTaskWireBackground preserves zero counts and waiting in the shared list and detail header.
func TestTaskWireBackground(t *testing.T) {
	t.Parallel()
	// Arrange a working snapshot that has no outstanding work.
	task := Task{
		ArchivedAt:       mo.None[time.Time](),
		Waiting:          false,
		Background:       mo.Some(chat.BackgroundProgress{}),
		ID:               "",
		Title:            "",
		Status:           "",
		Outcome:          mo.None[execution.Outcome](),
		Origin:           "",
		Kind:             "",
		Configuration:    mo.None[string](),
		Initiator:        mo.None[string](),
		CWD:              mo.None[string](),
		PhysicalCWD:      mo.None[string](),
		Project:          TaskProject{},
		Worktree:         mo.None[TaskWorktree](),
		WorkStage:        mo.None[workstage.Stage](),
		ActiveCount:      0,
		CreatedAt:        time.Time{},
		LatestActivityAt: time.Time{},
		Workflow:         mo.None[TaskWorkflow](),
	}
	// Act through the same mapper used by both task endpoints.
	wire := mapTask(&task, false)
	// Assert present zero counts, distinct from a missing snapshot.
	require.Equal(t, &webapi.WebTaskBackground{
		Subagents: 0,
		Commands:  0,
	}, wire.Background)
	require.False(t, wire.Waiting)
}

// TestTasksProjectSort checks project and stage ordering, filtering, and validation at the HTTP boundary.
func TestTasksProjectSort(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		query       string
		sort        ProjectSort
		taskSort    TaskSort
		parkedLast  bool
		stageFilter StageFilter
		code        int
		hostUser    mo.Option[string]
	}{
		{"", ProjectSortLatestChat, TaskSortCreated, false, StageFilter{}, http.StatusOK, mo.Some("daemon-user")},
		{"?project_sort=name", ProjectSortName, TaskSortCreated, false, StageFilter{}, http.StatusOK, mo.None[string]()},
		{
			query: "?task_sort=stage&parked_last=true&stage=qa&stage=none&stage=None",
			sort:  ProjectSortLatestChat, taskSort: TaskSortStage, parkedLast: true, stageFilter: StageFilter{
				StageIDs:        []string{"qa", "None"},
				IncludeUnstaged: true,
			}, code: http.StatusOK, hostUser: mo.None[string](),
		},
		{"?project_sort=other", "", "", false, StageFilter{}, http.StatusBadRequest, mo.None[string]()},
		{"?project_sort=", "", "", false, StageFilter{}, http.StatusBadRequest, mo.None[string]()},
		{"?task_sort=other", "", "", false, StageFilter{}, http.StatusBadRequest, mo.None[string]()},
	} {
		// Arrange the HTTP boundary and accept only the expected query in the monitor.
		ctrl := gomock.NewController(t)
		monitor := NewMockMonitorUsecase(ctrl)
		svc := New(
			monitor,
			NewMockFileUsecase(ctrl),
			NewMockReloadUsecase(ctrl),
			nil,
			nil,
			nil,
			nil,
			nil,
			nil,
			nil,
			nil, nil, nil, nil, nil, nil,
			nil,
			nil, nil,
		)
		if tc.code == http.StatusOK {
			monitor.EXPECT().ListTasks(t.Context(), gomock.Cond(func(query TasksQuery) bool {
				sortMatches := query.ProjectSort == tc.sort && query.TaskSort == tc.taskSort &&
					query.ParkedLast == tc.parkedLast
				filterMatches := query.StageFilter.IncludeUnstaged == tc.stageFilter.IncludeUnstaged &&
					slices.Equal(query.StageFilter.StageIDs, tc.stageFilter.StageIDs)
				return sortMatches && filterMatches
			})).Return(TasksPage{
				FleetCut:                "",
				ArchivedCount:           0,
				ArchiveMatches:          mo.None[int32](),
				ArchiveScopeFingerprint: mo.None[string](),
				HomePath:                mo.None[string](),
				HostUser:                tc.hostUser,
				Activity:                FleetActivity{},
				Tasks:                   nil,
				Groups:                  nil,
				Projects:                nil,
				Total:                   0,
				Matching:                0,
				HasMore:                 false,
			}, nil)
		}

		// Act through the generated HTTP route.
		rec := httptest.NewRecorder()
		svc.ServeHTTP(rec, httptest.NewRequestWithContext(
			t.Context(), http.MethodGet, "/api/v1/web/tasks"+tc.query, http.NoBody,
		))

		// Assert valid requests reach the monitor and invalid requests stop at the boundary.
		require.Equal(t, tc.code, rec.Code, tc.query)
		if tc.code == http.StatusOK {
			var body map[string]any
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			if user, ok := tc.hostUser.Get(); ok {
				require.Equal(t, user, body["host_user"])
			} else {
				require.NotContains(t, body, "host_user")
			}
		}
	}
}

// TestTasksActivityWire checks that GET /api/v1/web/tasks serializes daemon-wide activity summaries accurately.
func TestTasksActivityWire(t *testing.T) {
	t.Parallel()
	// Arrange a monitor returning a populated activity summary.
	ctrl := gomock.NewController(t)
	monitor := NewMockMonitorUsecase(ctrl)
	svc := New(
		monitor,
		NewMockFileUsecase(ctrl),
		NewMockReloadUsecase(ctrl),
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil, nil, nil, nil, nil, nil,
		nil,
		nil, nil,
	)
	monitor.EXPECT().ListTasks(t.Context(), gomock.Any()).Return(TasksPage{
		FleetCut:                "boot:1:1",
		ArchivedCount:           0,
		ArchiveMatches:          mo.None[int32](),
		ArchiveScopeFingerprint: mo.None[string](),
		HomePath:                mo.None[string](),
		HostUser:                mo.None[string](),
		Activity: FleetActivity{
			RunningChats:    1,
			ActiveSubagents: 3,
			Items: []ActiveAgent{
				{
					ID:            "chat-1",
					Kind:          TaskManaged,
					Title:         "Implement header",
					Configuration: mo.Some("antigravity"),
					ProjectKey:    "proj-subfleet",
					ProjectName:   "subfleet",
					Worktree: mo.Some(ActiveAgentWorktree{
						Branch:  mo.Some("feat/topbar"),
						Removed: false,
					}),
					Workflow: mo.Some(ActiveAgentWorkflow{
						WorkflowID: "coding",
						StageID:    "implement",
					}),
					RunningChat:     true,
					ActiveSubagents: 2,
				},
				{
					ID:              "ext-1",
					Kind:            TaskExternal,
					Title:           "External CLI",
					Configuration:   mo.None[string](),
					ProjectKey:      "proj-docs",
					ProjectName:     "docs",
					Worktree:        mo.None[ActiveAgentWorktree](),
					Workflow:        mo.None[ActiveAgentWorkflow](),
					RunningChat:     false,
					ActiveSubagents: 1,
				},
			},
		},
		Tasks:    nil,
		Groups:   nil,
		Projects: nil,
		Total:    0,
		Matching: 0,
		HasMore:  false,
	}, nil)

	// Act by calling the generated list endpoint.
	rec := httptest.NewRecorder()
	svc.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/web/tasks", http.NoBody))

	// Assert activity counts, items, and optional metadata fields match the wire contract.
	require.Equal(t, http.StatusOK, rec.Code)
	var wire webapi.WebTasksResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &wire))
	require.Equal(t, 1, wire.Activity.RunningChats)
	require.Equal(t, 3, wire.Activity.ActiveSubagents)
	require.Len(t, wire.Activity.Items, 2)
	require.Equal(t, "chat-1", wire.Activity.Items[0].Id)
	require.Equal(t, webapi.WebTaskKindManaged, wire.Activity.Items[0].Kind)
	require.Equal(t, "Implement header", wire.Activity.Items[0].Title)
	require.Equal(t, new("antigravity"), wire.Activity.Items[0].Configuration)
	require.Equal(t, "proj-subfleet", wire.Activity.Items[0].ProjectKey)
	require.Equal(t, "subfleet", wire.Activity.Items[0].ProjectName)
	require.True(t, wire.Activity.Items[0].RunningChat)
	require.Equal(t, 2, wire.Activity.Items[0].ActiveSubagents)
	require.Equal(t, &webapi.WebActiveAgentWorktree{
		Branch:  new("feat/topbar"),
		Removed: false,
	}, wire.Activity.Items[0].Worktree)
	require.Equal(t, &webapi.WebActiveAgentWorkflow{
		WorkflowId: "coding",
		StageId:    "implement",
	}, wire.Activity.Items[0].Workflow)

	require.Equal(t, "ext-1", wire.Activity.Items[1].Id)
	require.Equal(t, webapi.WebTaskKindExternal, wire.Activity.Items[1].Kind)
	require.Nil(t, wire.Activity.Items[1].Configuration)
	require.Nil(t, wire.Activity.Items[1].Worktree)
	require.Nil(t, wire.Activity.Items[1].Workflow)
	require.False(t, wire.Activity.Items[1].RunningChat)
	require.Equal(t, 1, wire.Activity.Items[1].ActiveSubagents)
}

// TestTasksGroupAndSearchModeRoute verifies group decoding, search_mode validation,
// archive fingerprint serialization, and outcomes group metadata.
func TestTasksGroupAndSearchModeRoute(t *testing.T) {
	t.Parallel()
	// Arrange a monitor mock expecting decoded group tokens and search mode.
	ctrl := gomock.NewController(t)
	monitor := NewMockMonitorUsecase(ctrl)
	svc := New(monitor, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	monitor.EXPECT().ListTasks(t.Context(), TasksQuery{
		Archived:    true,
		ProjectSort: ProjectSortLatestChat,
		TaskSort:    TaskSortCreated,
		ParkedLast:  false,
		StageFilter: StageFilter{},
		Project:     mo.None[string](),
		GroupFilter: projectgroup.Filter{
			GroupIDs:         []string{"grp_a", "grp_b"},
			IncludeUngrouped: true,
		},
		Search:     mo.Some("auth"),
		SearchMode: TaskSearchProjects,
		Limit:      defaultSessionsLimit,
		Offset:     0,
	}).Return(TasksPage{
		FleetCut:                "boot:1:1",
		ArchivedCount:           2,
		ArchiveMatches:          mo.None[int32](),
		ArchiveScopeFingerprint: mo.Some("fp-123"),
		HomePath:                mo.None[string](),
		HostUser:                mo.None[string](),
		Activity:                FleetActivity{},
		Tasks:                   nil,
		Groups:                  nil,
		Projects:                nil,
		Total:                   2,
		Matching:                0,
		HasMore:                 false,
	}, nil)
	monitor.EXPECT().ListTaskOutcomes(t.Context()).Return(TaskOutcomes{
		OutcomesCut: "boot:2",
		Outcomes: []TaskOutcome{
			{
				ID:              "task-1",
				ProjectKey:      "proj-1",
				GroupIDs:        []string{"grp_a"},
				Cursor:          5,
				AttentionCursor: 5,
				FailureCursor:   mo.None[int64](),
				AlertCursor:     mo.Some[int64](5),
			},
			{
				ID:              "task-2",
				ProjectKey:      "proj-2",
				GroupIDs:        nil,
				Cursor:          6,
				AttentionCursor: 0,
				FailureCursor:   mo.None[int64](),
				AlertCursor:     mo.None[int64](),
			},
		},
	}, nil)

	// Act through valid tasks, invalid tasks, and outcomes routes.
	okRec := httptest.NewRecorder()
	svc.ServeHTTP(okRec, httptest.NewRequestWithContext(
		t.Context(),
		http.MethodGet,
		"/api/v1/web/tasks?archived=true&group=grp_b&group=ungrouped&group=grp_a&group=grp_b&q=auth&search_mode=projects",
		http.NoBody,
	))
	blankGroupRec := httptest.NewRecorder()
	svc.ServeHTTP(blankGroupRec, httptest.NewRequestWithContext(
		t.Context(),
		http.MethodGet,
		"/api/v1/web/tasks?group=%20%20",
		http.NoBody,
	))
	badModeRec := httptest.NewRecorder()
	svc.ServeHTTP(badModeRec, httptest.NewRequestWithContext(
		t.Context(),
		http.MethodGet,
		"/api/v1/web/tasks?search_mode=invalid",
		http.NoBody,
	))
	outcomesRec := httptest.NewRecorder()
	svc.ServeHTTP(outcomesRec, httptest.NewRequestWithContext(
		t.Context(),
		http.MethodGet,
		"/api/v1/web/tasks/outcomes",
		http.NoBody,
	))

	// Assert decoded parameters, boundary rejections, archive fingerprint, and outcome group metadata.
	require.Equal(t, http.StatusOK, okRec.Code)
	var tasksWire webapi.WebTasksResponse
	require.NoError(t, json.Unmarshal(okRec.Body.Bytes(), &tasksWire))
	require.Equal(t, new("fp-123"), tasksWire.ArchiveScopeFingerprint)
	require.Equal(t, http.StatusBadRequest, blankGroupRec.Code)
	require.Equal(t, http.StatusBadRequest, badModeRec.Code)
	require.Equal(t, http.StatusOK, outcomesRec.Code)
	var outcomesWire webapi.WebTaskOutcomesResponse
	require.NoError(t, json.Unmarshal(outcomesRec.Body.Bytes(), &outcomesWire))
	require.Len(t, outcomesWire.Outcomes, 2)
	require.Equal(t, "proj-1", outcomesWire.Outcomes[0].ProjectKey)
	require.Equal(t, &[]string{"grp_a"}, outcomesWire.Outcomes[0].GroupIds)
	require.Equal(t, new(int64(5)), outcomesWire.Outcomes[0].AlertCursor)
	require.Equal(t, "proj-2", outcomesWire.Outcomes[1].ProjectKey)
	require.Nil(t, outcomesWire.Outcomes[1].GroupIds)
	require.Nil(t, outcomesWire.Outcomes[1].AlertCursor)
}

// TestTimelineParametersRejectInvalidBounds verifies both HTTP detail routes share strict cursor validation.
func TestTimelineParametersRejectInvalidBounds(t *testing.T) {
	t.Parallel()
	// Arrange a server whose monitor must not be called for invalid pagination.
	ctrl := gomock.NewController(t)
	svc := New(
		NewMockMonitorUsecase(ctrl),
		NewMockFileUsecase(
			ctrl,
		),
		NewMockReloadUsecase(ctrl),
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
		nil, nil,
	)

	for _, path := range []string{"/api/v1/sessions/sf-1", "/api/v1/web/tasks/orch-1"} {
		for _, query := range []string{
			"before=0", "before=-1", "after=-1", "limit=0", "limit=201", "after=0&before=1", "after=no",
			"around_cursor=0", "around_cursor=1&before=2", "around_cursor=1&after=0", "around_cursor=1&seek=0",
		} {
			// Act through the generated HTTP router.
			rec := httptest.NewRecorder()
			svc.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path+"?"+query, http.NoBody))

			// Assert malformed and conflicting requests are client errors.
			require.Equal(t, http.StatusBadRequest, rec.Code, "%s?%s", path, query)
		}
	}
}

// TestPostReloadStatusesAndCrossOriginProtection verifies 200/400/503 responses and stdlib CSRF 403 protection.
func TestPostReloadStatusesAndCrossOriginProtection(t *testing.T) {
	t.Parallel()
	// Arrange reloader returning success+warning, invalid config error, and ErrReloadClosed.
	ctrl := gomock.NewController(t)
	monitor := NewMockMonitorUsecase(ctrl)
	reloader := NewMockReloadUsecase(ctrl)

	gomock.InOrder(
		reloader.EXPECT().Reload(gomock.Any()).Return(errors.New("stale agent warning"), nil),
		reloader.EXPECT().Reload(gomock.Any()).Return(nil, errors.New("invalid yaml")),
		reloader.EXPECT().Reload(gomock.Any()).Return(nil, policy.ErrReloadClosed),
		reloader.EXPECT().Reload(gomock.Any()).Return(nil, nil),
	)

	svc := New(
		monitor,
		NewMockFileUsecase(ctrl),
		reloader,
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
		nil, nil,
	)
	protected := http.NewCrossOriginProtection().Handler(svc)

	// Act & Assert 200 with warning, 400 on error, 503 on ErrReloadClosed.
	rec200 := httptest.NewRecorder()
	svc.ServeHTTP(rec200, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/reload", http.NoBody))
	require.Equal(t, http.StatusOK, rec200.Code)
	require.JSONEq(t, `{"applied":true,"warning":"stale agent warning"}`, rec200.Body.String())

	rec400 := httptest.NewRecorder()
	svc.ServeHTTP(rec400, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/reload", http.NoBody))
	require.Equal(t, http.StatusBadRequest, rec400.Code)
	require.JSONEq(t, `{"error":"invalid yaml"}`, rec400.Body.String())

	rec503 := httptest.NewRecorder()
	svc.ServeHTTP(rec503, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/reload", http.NoBody))
	require.Equal(t, http.StatusServiceUnavailable, rec503.Code)
	require.Contains(t, rec503.Body.String(), policy.ErrReloadClosed.Error())

	// Act & Assert http.NewCrossOriginProtection blocks cross-site, same-site, and mismatched Origin with 403.
	for _, tc := range []struct {
		name      string
		fetchSite string
		origin    string
	}{
		{name: "cross-site", fetchSite: "cross-site", origin: ""},
		{name: "same-site", fetchSite: "same-site", origin: ""},
		{name: "mismatched-origin", fetchSite: "", origin: "http://evil.example"},
	} {
		req := httptest.NewRequestWithContext(
			t.Context(), http.MethodPost, "http://192.168.1.5:7338/api/v1/reload", http.NoBody,
		)
		if tc.fetchSite != "" {
			req.Header.Set("Sec-Fetch-Site", tc.fetchSite)
		}
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		rec := httptest.NewRecorder()
		protected.ServeHTTP(rec, req)
		require.Equal(t, http.StatusForbidden, rec.Code, tc.name)
	}

	// Same-origin LAN POST is allowed through CrossOriginProtection.
	sameOriginReq := httptest.NewRequestWithContext(
		t.Context(), http.MethodPost, "http://192.168.1.5:7338/api/v1/reload", http.NoBody,
	)
	sameOriginReq.Header.Set("Origin", "http://192.168.1.5:7338")
	recSameOrigin := httptest.NewRecorder()
	protected.ServeHTTP(recSameOrigin, sameOriginReq)
	require.Equal(t, http.StatusOK, recSameOrigin.Code)
}

// TestSplitRoutingStaticSPA405And404 verifies API 405 preservation, path.Clean, static assets, SPA fallback, and 404s.
func TestSplitRoutingStaticSPA405And404(t *testing.T) {
	t.Parallel()
	// Arrange controller with a synthetic embedded FS containing index.html, favicon.ico, and assets/app.js.
	ctrl := gomock.NewController(t)
	monitor := NewMockMonitorUsecase(ctrl)
	reloader := NewMockReloadUsecase(ctrl)

	assets := fstest.MapFS{
		"index.html":    {Data: []byte("<html><body>SPA</body></html>"), Mode: 0o644, ModTime: time.Time{}, Sys: nil},
		"favicon.ico":   {Data: []byte("ICO"), Mode: 0o644, ModTime: time.Time{}, Sys: nil},
		"assets/app.js": {Data: []byte("console.log('ok');"), Mode: 0o644, ModTime: time.Time{}, Sys: nil},
	}
	svc := newWithAssets(
		monitor,
		NewMockFileUsecase(ctrl),
		reloader,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil, nil, nil, assets, nil, nil, nil, nil,
		nil,
		nil, nil,
	)

	// Assert API wrong methods return 405 with Allow header.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{method: http.MethodGet, path: "/api/v1/reload"},
		{method: http.MethodDelete, path: "/api/v1/sessions/sf-1"},
		{method: http.MethodPost, path: "/api/v1/web/stream"},
	} {
		rec := httptest.NewRecorder()
		svc.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), tc.method, tc.path, http.NoBody))
		require.Equal(t, http.StatusMethodNotAllowed, rec.Code, tc.method+" "+tc.path)
		require.NotEmpty(t, rec.Header().Get("Allow"), tc.method+" "+tc.path)
		require.Equal(t, expectedCSP, rec.Header().Get("Content-Security-Policy"))
	}

	// Assert fail-closed 404 on /api, unknown /api/*, /mcp, /health, /assets dir, missing /assets/*, and traversal.
	for _, target := range []string{
		"/api",
		"/api/v1/unknown",
		"/mcp",
		"/mcp/stream",
		"/health",
		"/health/live",
		"/assets",
		"/assets/",
		"/assets/missing.js",
		"/assets/app.js.br",
		"/tmp/../index.html.GZ",
		"/found.BR",
		"/assets/../mcp",
		"/foo/../health",
	} {
		rec := httptest.NewRecorder()
		svc.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, http.NoBody))
		require.Equal(t, http.StatusNotFound, rec.Code, target)
		require.Equal(t, expectedCSP, rec.Header().Get("Content-Security-Policy"), target)
	}

	// Assert non-GET/HEAD on static/SPA routes return 405 with Allow: GET, HEAD.
	recPostRoot := httptest.NewRecorder()
	svc.ServeHTTP(recPostRoot, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", http.NoBody))
	require.Equal(t, http.StatusMethodNotAllowed, recPostRoot.Code)
	require.Equal(t, "GET, HEAD", recPostRoot.Header().Get("Allow"))

	// Act by using HEAD and POST on a sidecar-like route that would otherwise fall back to the SPA.
	recHeadSidecar := httptest.NewRecorder()
	svc.ServeHTTP(
		recHeadSidecar,
		httptest.NewRequestWithContext(t.Context(), http.MethodHead, "/index.html.br", http.NoBody),
	)
	recPostSidecar := httptest.NewRecorder()
	svc.ServeHTTP(
		recPostSidecar,
		httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/index.html.br", http.NoBody),
	)
	// Assert method checks precede sidecar blocking.
	require.Equal(t, http.StatusNotFound, recHeadSidecar.Code)
	require.Equal(t, http.StatusMethodNotAllowed, recPostSidecar.Code)
	require.Equal(t, "GET, HEAD", recPostSidecar.Header().Get("Allow"))

	// Act by requesting the SPA at its root, index, and a client-side route.
	for _, target := range []string{"/", "/index.html", "/projects/p_123/sessions/sf-1"} {
		rec := httptest.NewRecorder()
		svc.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, http.NoBody))
		// Assert each entry point serves the SPA without a redirect and applies its CSP.
		require.Equal(t, http.StatusOK, rec.Code, target)
		require.Equal(t, expectedCSP, rec.Header().Get("Content-Security-Policy"), target)
		require.Equal(t, "no-cache", rec.Header().Get("Cache-Control"), target)
		require.Equal(t, "<html><body>SPA</body></html>", rec.Body.String(), target)
	}

	// Assert /assets/app.js serves static content with immutable cache header.
	recAsset := httptest.NewRecorder()
	svc.ServeHTTP(
		recAsset,
		httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/assets/app.js", http.NoBody),
	)
	require.Equal(t, http.StatusOK, recAsset.Code)
	require.Equal(t, "public, max-age=31536000, immutable", recAsset.Header().Get("Cache-Control"))
	require.Equal(t, "console.log('ok');", recAsset.Body.String())

	// Assert non-assets static file /favicon.ico serves directly instead of index.html.
	recFavicon := httptest.NewRecorder()
	svc.ServeHTTP(
		recFavicon,
		httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/favicon.ico", http.NoBody),
	)
	require.Equal(t, http.StatusOK, recFavicon.Code)
	require.Equal(t, "ICO", recFavicon.Body.String())
}

// TestNewWithAssetsPanicsWhenIndexMissing verifies startup fails fast when embedded index.html is absent.
func TestNewWithAssetsPanicsWhenIndexMissing(t *testing.T) {
	t.Parallel()
	// Arrange controller dependencies with an asset filesystem missing index.html.
	ctrl := gomock.NewController(t)
	monitor := NewMockMonitorUsecase(ctrl)
	reloader := NewMockReloadUsecase(ctrl)
	assets := fstest.MapFS{}

	// Act / Assert constructing the controller panics instead of serving empty HTML.
	require.Panics(t, func() {
		newWithAssets(
			monitor,
			NewMockFileUsecase(ctrl),
			reloader,
			nil,
			nil,
			nil,
			nil,
			nil,
			nil,
			nil, nil, nil, assets, nil, nil, nil, nil,
			nil,
			nil, nil,
		)
	})
}
