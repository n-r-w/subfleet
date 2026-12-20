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
