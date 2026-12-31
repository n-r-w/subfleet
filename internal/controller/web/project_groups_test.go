//go:build !integration

package web

import (
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
)

// TestProjectGroupRoutes exercises generated catalog routes and exact JSON response payloads.
func TestProjectGroupRoutes(t *testing.T) {
	t.Parallel()
	// Arrange catalog responses for list, create, rename, and delete.
	uc := NewMockProjectGroupUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, uc)
	ctx := t.Context()
	const path = "/api/v1/web/project-groups"

	work := ProjectGroupSummary{
		Group: projectgroup.Group{
			ID:          "grp_work",
			Name:        "Work",
			CreatedAtMs: 1,
			UpdatedAtMs: 1,
		},
		ProjectCount: 2,
		ProjectNames: []string{"api", "web"},
	}
	emptyGroup := ProjectGroupSummary{
		Group: projectgroup.Group{
			ID:          "grp_side",
			Name:        "Side",
			CreatedAtMs: 2,
			UpdatedAtMs: 2,
		},
		ProjectCount: 0,
		ProjectNames: nil,
	}
	uc.EXPECT().ListProjectGroups(ctx).Return(ProjectGroupCatalog{
		Groups:            []ProjectGroupSummary{emptyGroup, work},
		UngroupedCount:    1,
		TotalProjectCount: 3,
	}, nil)
	uc.EXPECT().CreateProjectGroup(ctx, "Side").Return(emptyGroup, nil)
	renamed := work
	renamed.Group.Name = "Work Core"
	uc.EXPECT().UpdateProjectGroup(ctx, "grp_work", "Work Core").Return(renamed, nil)
	uc.EXPECT().DeleteProjectGroup(ctx, "grp_work").Return(DeleteProjectGroupResult{
		DeletedID:    "grp_work",
		ClearedCount: 2,
	}, nil)

	// Act and assert GET /api/v1/web/project-groups.
	listRec := groupRequest(t, svc, http.MethodGet, path, "")
	require.Equal(t, http.StatusOK, listRec.Code)
	require.JSONEq(
		t,
		`{"groups":[
			{"id":"grp_side","name":"Side","project_count":0},
			{"id":"grp_work","name":"Work","project_count":2,"project_names":["api","web"]}
		],"ungrouped_count":1,"total_project_count":3}`,
		listRec.Body.String(),
	)

	// Act and assert POST /api/v1/web/project-groups.
	createRec := groupRequest(t, svc, http.MethodPost, path, `{"name":"Side"}`)
	require.Equal(t, http.StatusCreated, createRec.Code)
	require.JSONEq(t, `{"id":"grp_side","name":"Side","project_count":0}`, createRec.Body.String())

	// Act and assert PATCH /api/v1/web/project-groups/{id}.
	updateRec := groupRequest(t, svc, http.MethodPatch, path+"/grp_work", `{"name":"Work Core"}`)
	require.Equal(t, http.StatusOK, updateRec.Code)
	require.JSONEq(
		t,
		`{"id":"grp_work","name":"Work Core","project_count":2,"project_names":["api","web"]}`,
		updateRec.Body.String(),
	)

	// Act and assert DELETE /api/v1/web/project-groups/{id}.
	deleteRec := groupRequest(t, svc, http.MethodDelete, path+"/grp_work", "")
	require.Equal(t, http.StatusOK, deleteRec.Code)
	require.JSONEq(t, `{"deleted_id":"grp_work","cleared_count":2}`, deleteRec.Body.String())
}

// TestProjectGroupRouteErrors verifies catalog error status mapping and diagnostic preservation.
func TestProjectGroupRouteErrors(t *testing.T) {
	t.Parallel()
	// Arrange distinct domain and storage failures across all catalog routes.
	uc := NewMockProjectGroupUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, uc)
	ctx := t.Context()
	failure := errors.New("sqlite locked")
	const path = "/api/v1/web/project-groups"

	uc.EXPECT().ListProjectGroups(ctx).Return(ProjectGroupCatalog{}, failure)
	assertGroupError(t, groupRequest(t, svc, http.MethodGet, path, ""), http.StatusInternalServerError, failure)

	for _, tc := range []struct {
		cause  error
		status int
	}{
		{projectgroup.ErrInvalidName, http.StatusBadRequest},
		{projectgroup.ErrDuplicateName, http.StatusConflict},
		{failure, http.StatusInternalServerError},
	} {
		uc.EXPECT().CreateProjectGroup(ctx, gomock.Any()).Return(ProjectGroupSummary{}, tc.cause)
		// Act and assert create error status and message.
		assertGroupError(t, groupRequest(t, svc, http.MethodPost, path, `{"name":"x"}`), tc.status, tc.cause)
	}

	for _, tc := range []struct {
		cause  error
		status int
	}{
		{projectgroup.ErrInvalidName, http.StatusBadRequest},
		{projectgroup.ErrNotFound, http.StatusNotFound},
		{projectgroup.ErrDuplicateName, http.StatusConflict},
		{failure, http.StatusInternalServerError},
	} {
		uc.EXPECT().UpdateProjectGroup(ctx, "grp_1", gomock.Any()).Return(ProjectGroupSummary{}, tc.cause)
		// Act and assert update error status and message.
		assertGroupError(t, groupRequest(t, svc, http.MethodPatch, path+"/grp_1", `{"name":"x"}`), tc.status, tc.cause)
	}

	for _, tc := range []struct {
		cause  error
		status int
	}{
		{projectgroup.ErrNotFound, http.StatusNotFound},
		{failure, http.StatusInternalServerError},
	} {
		uc.EXPECT().DeleteProjectGroup(ctx, "grp_1").Return(DeleteProjectGroupResult{}, tc.cause)
		// Act and assert delete error status and message.
		assertGroupError(t, groupRequest(t, svc, http.MethodDelete, path+"/grp_1", ""), tc.status, tc.cause)
	}
}

func groupRequest(t *testing.T, svc *Service, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set(contentTypeHeader, jsonMedia)
	}
	svc.ServeHTTP(rec, req)
	return rec
}

func assertGroupError(t *testing.T, rec *httptest.ResponseRecorder, status int, cause error) {
	t.Helper()
	require.Equal(t, status, rec.Code)
	var detail webapi.ErrorDetail
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &detail))
	require.Equal(t, cause.Error(), detail.Error)
}
