//go:build !integration

package web

import (
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/api/operator/webapi"
)

// TestDeleteTaskRoute passes stop confirmation through the query and returns committed IDs.
func TestDeleteTaskRoute(t *testing.T) {
	t.Parallel()
	// Arrange a task deletion confirmed by the operator.
	lifecycle := NewMockLifecycleUsecase(gomock.NewController(t))
	svc := New("local", "localhost", nil, nil, nil, nil, nil, lifecycle)
	lifecycle.EXPECT().DeleteTask(gomock.Any(), "orch-1", true).Return([]string{"orch-1"}, nil)
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodDelete,
		"/api/v1/web/tasks/orch-1?stop_active=true",
		nil,
	)

	// Act through the generated route.
	result := httptest.NewRecorder()
	svc.ServeHTTP(result, req)

	// Assert the committed IDs are exposed on the wire.
	require.Equal(t, http.StatusOK, result.Code)
	var response webapi.WebTaskDeleteResult
	require.NoError(t, json.Unmarshal(result.Body.Bytes(), &response))
	require.Equal(t, []string{"orch-1"}, response.DeletedIds)
}

// TestDeleteBatchRoutes checks project query forwarding and the empty archive response.
func TestDeleteBatchRoutes(t *testing.T) {
	t.Parallel()
	// Arrange both project scopes and an archive which has already been emptied.
	lifecycle := NewMockLifecycleUsecase(gomock.NewController(t))
	svc := New("local", "localhost", nil, nil, nil, nil, nil, lifecycle)
	lifecycle.EXPECT().DeleteProject(gomock.Any(), "demo", "all", false).Return([]string{"active", "archived"}, nil)
	lifecycle.EXPECT().DeleteProject(gomock.Any(), "demo", "archived", true).Return([]string{"archived"}, nil)
	lifecycle.EXPECT().EmptyArchive(gomock.Any()).Return(nil, nil)

	for _, tc := range []struct {
		path string
		ids  []string
	}{
		{path: "/api/v1/web/projects/demo", ids: []string{"active", "archived"}},
		{path: "/api/v1/web/projects/demo?scope=archived&stop_active=true", ids: []string{"archived"}},
		{path: "/api/v1/web/archive", ids: []string{}},
	} {
		// Act through the generated DELETE routes.
		req := httptest.NewRequestWithContext(t.Context(), http.MethodDelete, tc.path, nil)
		result := httptest.NewRecorder()
		svc.ServeHTTP(result, req)

		// Assert the committed IDs, including an explicit empty array for a successful no-op.
		require.Equal(t, http.StatusOK, result.Code)
		var response webapi.WebTaskDeleteResult
		require.NoError(t, json.Unmarshal(result.Body.Bytes(), &response))
		require.Equal(t, tc.ids, response.DeletedIds)
	}
}

// TestDeleteTaskActiveConflict exposes live counts instead of silently stopping work.
func TestDeleteTaskActiveConflict(t *testing.T) {
	t.Parallel()
	// Arrange a task that became active before the unconfirmed request.
	lifecycle := NewMockLifecycleUsecase(gomock.NewController(t))
	svc := New("local", "localhost", nil, nil, nil, nil, nil, lifecycle)
	lifecycle.EXPECT().DeleteTask(gomock.Any(), "orch-1", false).Return(nil, ActiveWorkConflictError{
		RunningChats:           0,
		ActiveSubagents:        2,
		ExternalActiveSessions: 1,
	})

	// Act without stop confirmation.
	req := httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/api/v1/web/tasks/orch-1", nil)
	result := httptest.NewRecorder()
	svc.ServeHTTP(result, req)

	// Assert a structured conflict reports live work for the confirmation dialog.
	require.Equal(t, http.StatusConflict, result.Code)
	var conflict webapi.WebActiveWorkConflict
	require.NoError(t, json.Unmarshal(result.Body.Bytes(), &conflict))
	require.Equal(t, 2, conflict.ActiveSubagents)
	require.Equal(t, 1, conflict.ExternalActiveSessions)
}

// TestArchiveTaskActiveConflict sends the current counts through the generated Web route.
func TestArchiveTaskActiveConflict(t *testing.T) {
	t.Parallel()
	// Arrange an idle-looking task that started work before the request arrived.
	lifecycle := NewMockLifecycleUsecase(gomock.NewController(t))
	svc := New("local", "localhost", nil, nil, nil, nil, nil, lifecycle)
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/api/v1/web/tasks/orch-1/archive",
		strings.NewReader("{}"),
	)
	req.Header.Set("Content-Type", "application/json")
	lifecycle.EXPECT().ArchiveTask(gomock.Any(), "orch-1", false).Return(nil, ActiveWorkConflictError{
		RunningChats:           1,
		ActiveSubagents:        2,
		ExternalActiveSessions: 1,
	})
	// Act
	result := httptest.NewRecorder()
	svc.ServeHTTP(result, req)
	// Assert
	require.Equal(t, http.StatusConflict, result.Code)
	var conflict webapi.WebActiveWorkConflict
	require.NoError(t, json.Unmarshal(result.Body.Bytes(), &conflict))
	require.Equal(t, 1, conflict.RunningChats)
	require.Equal(t, 2, conflict.ActiveSubagents)
	require.Equal(t, 1, conflict.ExternalActiveSessions)
}
