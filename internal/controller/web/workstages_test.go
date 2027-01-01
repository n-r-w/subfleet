//go:build !integration

package web

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/workstage"
)

// TestWorkStageRoutes exercises generated routes and successful catalog and assignment response payloads.
func TestWorkStageRoutes(t *testing.T) {
	t.Parallel()
	// Arrange the catalog and exact commands consumed by the monitor.
	uc := NewMockWorkStageUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, nil, nil, nil, uc, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	ctx := t.Context()
	stage := workstage.Stage{
		ID:        "qa",
		Name:      "QA",
		Category:  workstage.CategoryWaiting,
		SortOrder: 1,
	}
	summary := WorkStageSummary{
		Stage:             stage,
		ActiveTaskCount:   2,
		ArchivedTaskCount: 1,
	}
	catalog := []WorkStageSummary{summary}
	wireStage := webapi.WebWorkStage{
		Id:                "qa",
		Name:              "QA",
		Category:          webapi.WebWorkStageCategoryWaiting,
		SortOrder:         1,
		ActiveTaskCount:   2,
		ArchivedTaskCount: 1,
	}
	wireCatalog := webapi.WebWorkStagesResponse{Stages: []webapi.WebWorkStage{wireStage}}
	const path = "/api/v1/web/work-stages"
	const task = "/api/v1/web/tasks/chat/work-stage"
	uc.EXPECT().ListWorkStages(ctx).Return(catalog, nil)
	uc.EXPECT().CreateWorkStage(ctx, CreateWorkStageRequest{
		Name:     "QA",
		Category: workstage.CategoryWaiting,
	}).Return(summary, nil)
	uc.EXPECT().UpdateWorkStage(ctx, UpdateWorkStageRequest{
		ID:       "qa",
		Name:     mo.None[string](),
		Category: mo.Some(workstage.CategoryWaiting),
	}).Return(summary, nil)
	uc.EXPECT().ReorderWorkStages(ctx, ReorderWorkStagesRequest{
		Category: workstage.CategoryWaiting,
		StageIDs: []string{"qa"},
	}).Return(catalog, nil)
	uc.EXPECT().DeleteWorkStage(ctx, "qa").Return(DeleteWorkStageResult{
		DeletedID:    "qa",
		ClearedCount: 3,
	}, nil)
	uc.EXPECT().SetTaskWorkStage(ctx, "chat", mo.Some("qa")).Return(SetTaskWorkStageResult{
		TaskID:    "chat",
		WorkStage: mo.Some(stage),
	}, nil)
	uc.EXPECT().SetTaskWorkStage(ctx, "chat", mo.None[string]()).Return(SetTaskWorkStageResult{
		TaskID:    "chat",
		WorkStage: mo.None[workstage.Stage](),
	}, nil).Times(2)

	for _, tc := range []struct {
		method, path, body string
		status             int
		result             any
	}{
		{http.MethodGet, path, "", http.StatusOK, wireCatalog},
		{http.MethodPost, path, `{"name":"QA","category":"waiting"}`, http.StatusCreated, wireStage},
		{http.MethodPatch, path + "/qa", `{"category":"waiting"}`, http.StatusOK, wireStage},
		{http.MethodPut, path + "/order", `{"category":"waiting","stage_ids":["qa"]}`, http.StatusOK, wireCatalog},
		{http.MethodDelete, path + "/qa", "", http.StatusOK, webapi.WebWorkStageDeleteResult{
			DeletedId:    "qa",
			ClearedCount: 3,
		}},
		{http.MethodPut, task, `{"stage_id":"qa"}`, http.StatusOK, webapi.WebTaskWorkStageResult{
			TaskId: "chat",
			WorkStage: &webapi.WebTaskWorkStage{
				Id:        "qa",
				Name:      "QA",
				Category:  webapi.WebWorkStageCategoryWaiting,
				SortOrder: 1,
			},
		}},
		{http.MethodPut, task, `{}`, http.StatusOK, webapi.WebTaskWorkStageResult{
			TaskId:    "chat",
			WorkStage: nil,
		}},
		{http.MethodPut, task, `{"stage_id":""}`, http.StatusOK, webapi.WebTaskWorkStageResult{
			TaskId:    "chat",
			WorkStage: nil,
		}},
	} {
		// Act over the generated HTTP routes.
		response := stageRequest(t, svc, tc.method, tc.path, tc.body)
		// Assert status and wire representation.
		require.Equal(t, tc.status, response.Code, tc.path)
		expected, err := json.Marshal(tc.result)
		require.NoError(t, err)
		require.JSONEq(t, string(expected), response.Body.String())
	}
}

// TestWorkStageRouteErrors verifies error status mapping and diagnostic preservation.
func TestWorkStageRouteErrors(t *testing.T) {
	t.Parallel()
	// Arrange distinct domain, lifecycle, and unexpected errors for every operation.
	uc := NewMockWorkStageUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, nil, nil, nil, uc, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	ctx := t.Context()
	failure := errors.New("write unavailable")
	const path = "/api/v1/web/work-stages"
	uc.EXPECT().ListWorkStages(ctx).Return(nil, failure)
	for _, tc := range []struct {
		cause  error
		status int
	}{
		{workstage.ErrInvalidName, 400},
		{workstage.ErrInvalidCategory, 400},
		{workstage.ErrDuplicateName, 409},
		{failure, 500},
	} {
		uc.EXPECT().CreateWorkStage(ctx, gomock.Any()).Return(WorkStageSummary{}, tc.cause)
		// Act and assert creation status and diagnostics.
		assertStageError(t, stageRequest(t, svc, http.MethodPost, path, `{}`), tc.status, tc.cause)
	}
	for _, tc := range []struct {
		cause  error
		status int
	}{
		{ErrEmptyWorkStageUpdate, 400},
		{workstage.ErrInvalidName, 400},
		{workstage.ErrInvalidCategory, 400},
		{workstage.ErrUnknownStage, 404},
		{workstage.ErrDuplicateName, 409},
		{failure, 500},
	} {
		uc.EXPECT().UpdateWorkStage(ctx, gomock.Any()).Return(WorkStageSummary{}, tc.cause)
		// Act and assert update status and diagnostics.
		assertStageError(t, stageRequest(t, svc, http.MethodPatch, path+"/qa", `{}`), tc.status, tc.cause)
	}
	for _, tc := range []struct {
		cause  error
		status int
	}{
		{workstage.ErrInvalidCategory, 400}, {workstage.ErrOrderMismatch, 409}, {failure, 500},
	} {
		uc.EXPECT().ReorderWorkStages(ctx, gomock.Any()).Return(nil, tc.cause)
		// Act and assert reorder status and diagnostics.
		assertStageError(t, stageRequest(t, svc, http.MethodPut, path+"/order", `{}`), tc.status, tc.cause)
	}
	for _, tc := range []struct {
		cause  error
		status int
	}{{workstage.ErrUnknownStage, 404}, {failure, 500}} {
		uc.EXPECT().DeleteWorkStage(ctx, "qa").Return(DeleteWorkStageResult{}, tc.cause)
		// Act and assert deletion status and diagnostics.
		assertStageError(t, stageRequest(t, svc, http.MethodDelete, path+"/qa", ""), tc.status, tc.cause)
	}
	for _, tc := range []struct {
		cause  error
		status int
	}{
		{ErrUnknownTask, 404},
		{workstage.ErrUnknownStage, 404},
		{ErrWorkStageTaskArchived, 409},
		{fmt.Errorf("check guard: %w", branch.ErrFenced), 409},
		{failure, 500},
	} {
		uc.EXPECT().SetTaskWorkStage(ctx, "chat", gomock.Any()).Return(SetTaskWorkStageResult{}, tc.cause)
		// Act and assert assignment status and diagnostics.
		assertStageError(
			t,
			stageRequest(t, svc, http.MethodPut, "/api/v1/web/tasks/chat/work-stage", `{}`),
			tc.status,
			tc.cause,
		)
	}
	// Act and assert an unexpected catalog read failure.
	assertStageError(t, stageRequest(t, svc, http.MethodGet, path, ""), 500, failure)

	// Act with a malformed assignment and assert it is rejected before the use case.
	rec := stageRequest(t, svc, http.MethodPut, "/api/v1/web/tasks/chat/work-stage", `{"stage_id":`)
	require.Equal(t, http.StatusBadRequest, rec.Code)
}

func stageRequest(t *testing.T, svc *Service, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	svc.ServeHTTP(rec, req)
	return rec
}

func assertStageError(t *testing.T, rec *httptest.ResponseRecorder, status int, cause error) {
	t.Helper()
	require.Equal(t, status, rec.Code)
	var detail webapi.ErrorDetail
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &detail))
	require.Equal(t, cause.Error(), detail.Error)
}
