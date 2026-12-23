//go:build !integration

package web

import (
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

const expectedCSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; object-src 'none'; " +
	"base-uri 'self'; frame-ancestors 'none'"

func makeSessionSummary(id string, now time.Time) SessionSummary {
	return SessionSummary{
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
		CreatedAt:          now,
		UpdatedAt:          now,
		LastTurnAt:         mo.Some(now),
		LastActivityAt:     mo.Some(now),
		LatestActivityAt:   now,
		ContextOnly:        false,
	}
}

func makeTranscriptEntry(index int, kind, status string, now time.Time) TranscriptEntry {
	return TranscriptEntry{
		Index:        index,
		Kind:         kind,
		Hidden:       false,
		TurnNumber:   1,
		CreatedAt:    now,
		CompletedAt:  mo.None[time.Time](),
		Settlement:   "",
		EventKind:    "",
		Outcome:      "",
		ToolName:     "",
		ToolServer:   "",
		WorkflowCall: mo.None[WorkflowCall](),
		ToolState:    "",
		Text:         "",
		Detail:       "",
		Subject:      "",
		Result:       "",
		ToolArgs:     nil,
		FileLinks:    nil,
		Workflow:     mo.None[workflow.Event](),
		Subagent:     mo.None[TranscriptSubagentCall](),
		Status:       status,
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

// TestGetProjectsReturnsListenerMetadataAndNonNilArray checks controller web_mode/web_addr, empty array, and 500 error.
func TestGetProjectsReturnsListenerMetadataAndNonNilArray(t *testing.T) {
	t.Parallel()
	// Arrange a monitor returning nil projects, populated projects, and a backend error.
	ctrl := gomock.NewController(t)
	monitor := NewMockMonitorUsecase(ctrl)
	reloader := NewMockReloadUsecase(ctrl)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	gomock.InOrder(
		monitor.EXPECT().ListProjects(gomock.Any()).Return(nil, nil),
		monitor.EXPECT().ListProjects(gomock.Any()).Return([]ProjectSummary{
			{
				Key:              "p_1",
				Name:             "demo",
				Path:             "/repos/demo",
				Kind:             ProjectKindGit,
				TotalCount:       2,
				ActiveCount:      1,
				ErrorCount:       0,
				FaultCount:       0,
				LatestActivityAt: now,
			},
		}, nil),
		monitor.EXPECT().ListProjects(gomock.Any()).Return(nil, errors.New("db offline")),
	)

	svc := New(policy.WebModeLAN, "0.0.0.0:7338", monitor, NewMockFileUsecase(ctrl), reloader, nil, nil, nil)

	// Act & Assert 200 JSON with empty array, no-store, and CSP headers.
	recEmpty := httptest.NewRecorder()
	svc.ServeHTTP(
		recEmpty,
		httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/projects", http.NoBody),
	)
	require.Equal(t, http.StatusOK, recEmpty.Code)
	require.Equal(t, "no-store", recEmpty.Header().Get("Cache-Control"))
	require.Equal(t, expectedCSP, recEmpty.Header().Get("Content-Security-Policy"))
	require.Equal(t, "nosniff", recEmpty.Header().Get("X-Content-Type-Options"))
	require.Equal(t, "no-referrer", recEmpty.Header().Get("Referrer-Policy"))
	require.JSONEq(t, `{"web_mode":"lan","web_addr":"0.0.0.0:7338","projects":[]}`, recEmpty.Body.String())

	// Act & Assert 200 JSON with populated project.
	recPop := httptest.NewRecorder()
	svc.ServeHTTP(recPop, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/projects", http.NoBody))
	require.Equal(t, http.StatusOK, recPop.Code)
	require.Contains(t, recPop.Body.String(), `"key":"p_1"`)

	// Act & Assert 500 JSON on monitor error.
	rec500 := httptest.NewRecorder()
	svc.ServeHTTP(rec500, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/projects", http.NoBody))
	require.Equal(t, http.StatusInternalServerError, rec500.Code)
	require.JSONEq(t, `{"error":"db offline"}`, rec500.Body.String())
}

// TestGetProjectSessionsValidationAndErrors checks query bounds, syntax errors, status enum, 404/500, and mapping.
func TestGetProjectSessionsValidationAndErrors(t *testing.T) {
	t.Parallel()
	// Arrange mock monitor for unknown project, empty page, populated page with faults, and 500 error.
	ctrl := gomock.NewController(t)
	monitor := NewMockMonitorUsecase(ctrl)
	reloader := NewMockReloadUsecase(ctrl)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	parentContextSummary := makeSessionSummary("sf-parent", now)
	parentContextSummary.OrchestratorID = "orch-1"
	parentContextSummary.RootOrchestratorID = "orch-1"
	parentContextSummary.Status = execution.Suspended
	parentContextSummary.ContextOnly = true

	faultedSummary := makeSessionSummary("sf-child", now)
	faultedSummary.OrchestratorID = "orch-sub-1"
	faultedSummary.RootOrchestratorID = "orch-1"
	faultedSummary.ParentSessionID = mo.Some("sf-parent")
	faultedSummary.HasWriteFault = true
	faultedSummary.Failure = mo.Some(execution.FailureError{
		Code:           "turn_failed",
		Cause:          errors.New("boom"),
		Uncertain:      false,
		MayHaveEffects: false,
	})
	faultedSummary.WriteFault = mo.Some(execution.FailureError{
		Code:           "storage_error",
		Cause:          errors.New("disk full"),
		Uncertain:      true,
		MayHaveEffects: true,
	})

	monitor.EXPECT().ListProjectSessions(gomock.Any(), ProjectSessionsQuery{
		ProjectKey: "p_missing",
		Status:     mo.None[execution.Status](),
		Role:       mo.None[string](),
		Query:      mo.None[string](),
		Limit:      50,
		Offset:     0,
	}).Return(ProjectSessionsPage{}, ErrUnknownProject)

	monitor.EXPECT().ListProjectSessions(gomock.Any(), ProjectSessionsQuery{
		ProjectKey: "p_err",
		Status:     mo.None[execution.Status](),
		Role:       mo.None[string](),
		Query:      mo.None[string](),
		Limit:      50,
		Offset:     0,
	}).Return(ProjectSessionsPage{}, errors.New("read failed"))

	monitor.EXPECT().ListProjectSessions(gomock.Any(), ProjectSessionsQuery{
		ProjectKey: "p_ok",
		Status:     mo.Some(execution.Error),
		Role:       mo.Some("coder"),
		Query:      mo.Some("bug"),
		Limit:      20,
		Offset:     10,
	}).Return(ProjectSessionsPage{
		Project: ProjectSummary{
			Key:              "p_ok",
			Name:             "demo",
			Path:             "/repos/demo",
			Kind:             ProjectKindGit,
			TotalCount:       1,
			ActiveCount:      0,
			ErrorCount:       1,
			FaultCount:       1,
			LatestActivityAt: now,
		},
		Summary: ProjectSessionsSummary{
			Total:   1,
			Active:  0,
			Errored: 1,
			Faulted: 1,
		},
		AvailableRoles: nil,
		Sessions:       []SessionSummary{parentContextSummary, faultedSummary},
		TotalMatching:  1,
		TotalGroups:    1,
		HasMore:        false,
	}, nil)

	svc := New(policy.WebModeLocal, "127.0.0.1:7337", monitor, NewMockFileUsecase(ctrl), reloader, nil, nil, nil)

	// Act & Assert 400 on invalid bounds, invalid status, binding error, and malformed raw query.
	for _, target := range []string{
		"/api/v1/projects/p_ok/sessions?limit=0",
		"/api/v1/projects/p_ok/sessions?limit=201",
		"/api/v1/projects/p_ok/sessions?offset=-1",
		"/api/v1/projects/p_ok/sessions?limit=abc",
		"/api/v1/projects/p_ok/sessions?status=bogus",
		"/api/v1/projects/p_ok/sessions?q=%ZZ",
	} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, http.NoBody)
		rec := httptest.NewRecorder()
		svc.ServeHTTP(rec, req)
		require.Equal(t, http.StatusBadRequest, rec.Code, target)
		var detail map[string]string
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &detail), target)
		require.NotEmpty(t, detail["error"], target)
	}

	// Act & Assert 404 on unknown project and 500 on internal error.
	rec404 := httptest.NewRecorder()
	svc.ServeHTTP(
		rec404,
		httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/projects/p_missing/sessions", http.NoBody),
	)
	require.Equal(t, http.StatusNotFound, rec404.Code)

	rec500 := httptest.NewRecorder()
	svc.ServeHTTP(
		rec500,
		httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/projects/p_err/sessions", http.NoBody),
	)
	require.Equal(t, http.StatusInternalServerError, rec500.Code)

	// Act & Assert 200 with non-nil empty available_roles and populated faulted session summary.
	rec200 := httptest.NewRecorder()
	svc.ServeHTTP(
		rec200,
		httptest.NewRequestWithContext(
			t.Context(),
			http.MethodGet,
			"/api/v1/projects/p_ok/sessions?status=error&role=coder&q=bug&limit=20&offset=10",
			http.NoBody,
		),
	)
	require.Equal(t, http.StatusOK, rec200.Code)
	var body map[string]any
	require.NoError(t, json.Unmarshal(rec200.Body.Bytes(), &body))
	require.Equal(t, []any{}, body["available_roles"])
	require.EqualValues(t, 1, body["total_groups"])
	sessions := body["sessions"].([]any)
	require.Len(t, sessions, 2)
	parent := sessions[0].(map[string]any)
	require.Equal(t, "sf-parent", parent["id"])
	require.Equal(t, "orch-1", parent["orchestrator_id"])
	require.Equal(t, "orch-1", parent["root_orchestrator_id"])
	require.Equal(t, true, parent["context_only"])
	_, parentHasParent := parent["parent_session_id"]
	require.False(t, parentHasParent)

	child := sessions[1].(map[string]any)
	require.Equal(t, "sf-child", child["id"])
	require.Equal(t, "orch-sub-1", child["orchestrator_id"])
	require.Equal(t, "orch-1", child["root_orchestrator_id"])
	require.Equal(t, "sf-parent", child["parent_session_id"])
	_, childHasContextOnly := child["context_only"]
	require.False(t, childHasContextOnly)
	require.Equal(t, true, child["has_write_fault"])
	require.NotNil(t, child["write_fault"])
	require.NotNil(t, child["failure"])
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
		Before: mo.None[int64](),
		After:  mo.None[int64](),
		Limit:  50,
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
		HomePath:     mo.None[string](),
		Cursor:       0,
		History:      history,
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

	svc := New(policy.WebModeLocal, "127.0.0.1:7337", monitor, NewMockFileUsecase(ctrl), reloader, nil, nil, nil)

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
}

// TestTaskWireOutcome preserves managed outcomes without changing status or adding an external outcome.
func TestTaskWireOutcome(t *testing.T) {
	t.Parallel()
	// Arrange task headers whose grouping status is independent of the recorded outcome.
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
			ArchivedAt:       mo.None[time.Time](),
			Waiting:          false,
			ID:               "task",
			Title:            "Task",
			Status:           tc.status,
			Outcome:          tc.outcome,
			Origin:           "unknown",
			Kind:             tc.kind,
			Configuration:    mo.None[string](),
			Initiator:        mo.None[string](),
			CWD:              mo.None[string](),
			PhysicalCWD:      mo.None[string](),
			Project:          TaskProject{},
			ActiveCount:      0,
			CreatedAt:        time.Time{},
			LatestActivityAt: time.Time{},
			Workflow:         mo.None[TaskWorkflow](),
		}

		// Act by mapping and encoding the shared task header.
		encoded, err := json.Marshal(mapTask(&task))
		require.NoError(t, err)
		var body map[string]any
		require.NoError(t, json.Unmarshal(encoded, &body))

		// Assert terminal values are preserved verbatim and absence means no key, not null.
		require.Equal(t, tc.status, body["status"])
		if outcome, ok := tc.outcome.Get(); ok {
			require.Equal(t, string(outcome), body["outcome"])
		} else {
			require.NotContains(t, body, "outcome")
		}
	}
}

// TestTimelineParametersRejectInvalidBounds verifies both HTTP detail routes share strict cursor validation.
func TestTimelineParametersRejectInvalidBounds(t *testing.T) {
	t.Parallel()
	// Arrange a server whose monitor must not be called for invalid pagination.
	ctrl := gomock.NewController(t)
	svc := New(policy.WebModeLocal, "127.0.0.1:7337", NewMockMonitorUsecase(ctrl),
		NewMockFileUsecase(ctrl), NewMockReloadUsecase(ctrl), nil, nil, nil)

	for _, path := range []string{"/api/v1/sessions/sf-1", "/api/v1/web/tasks/orch-1"} {
		for _, query := range []string{
			"before=0", "before=-1", "after=-1", "limit=0", "limit=201", "after=0&before=1", "after=no",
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

	svc := New(policy.WebModeLAN, "0.0.0.0:7338", monitor, NewMockFileUsecase(ctrl), reloader, nil, nil, nil)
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
		policy.WebModeLocal,
		"127.0.0.1:7337",
		monitor,
		NewMockFileUsecase(ctrl),
		reloader,
		nil,
		nil,
		nil,
		assets,
	)

	// Assert API wrong methods return 405 with Allow header.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{method: http.MethodGet, path: "/api/v1/reload"},
		{method: http.MethodPost, path: "/api/v1/projects"},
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

	// Assert / and /index.html serve index directly via http.ServeContent (200, NO 301 redirect) with no-cache.
	for _, target := range []string{"/", "/index.html", "/projects/p_123/sessions/sf-1"} {
		rec := httptest.NewRecorder()
		svc.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, http.NoBody))
		require.Equal(t, http.StatusOK, rec.Code, target)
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
			policy.WebModeLocal,
			"127.0.0.1:7337",
			monitor,
			NewMockFileUsecase(ctrl),
			reloader,
			nil,
			nil,
			nil,
			assets,
		)
	})
}
