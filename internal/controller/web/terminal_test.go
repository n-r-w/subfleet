//go:build !integration

package web

import (
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/api/operator/webapi"
)

// TestWebTerminalREST verifies scoped list, create error mapping, and explicit close.
func TestWebTerminalREST(t *testing.T) {
	t.Parallel()
	// Arrange an unavailable worktree with retained terminal metadata.
	uc := NewMockTerminalUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, uc)
	target := TerminalTarget{
		TaskID:    "task",
		SessionID: mo.Some("member"),
	}
	uc.EXPECT().ListTerminals(gomock.Any(), target).Return(TerminalList{
		CWD:         mo.Some("/removed"),
		Sessions:    []TerminalSession{},
		LaunchError: ErrBrowserMissingDirectory,
	}, nil)

	// Act by listing the selected scope.
	response := httptest.NewRecorder()
	svc.ServeHTTP(response, httptest.NewRequestWithContext(t.Context(), http.MethodGet,
		"/api/v1/web/tasks/task/terminals?session_id=member", nil))

	// Assert that launch unavailability is returned inside a successful list.
	require.Equal(t, http.StatusOK, response.Code)
	var list webapi.WebTerminalListResponse
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &list))
	require.NotNil(t, list.LaunchError)
	require.Equal(t, webapi.WebTerminalErrorCodeMissingDirectory, list.LaunchError.Code)
	require.Equal(t, "/removed", *list.Cwd)
	require.NotNil(t, list.Sessions)

	// Arrange and Act on the same scope with a create request.
	uc.EXPECT().CreateTerminal(gomock.Any(), CreateTerminalRequest{
		Target: target,
		Size: TerminalSize{
			Cols: 99,
			Rows: 0,
		},
	}).Return(TerminalSession{}, ErrBrowserProtectedPath)
	response = httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/web/tasks/task/terminals",
		strings.NewReader(`{"session_id":"member","cols":99}`))
	req.Header.Set(contentTypeHeader, jsonMedia)
	svc.ServeHTTP(response, req)

	// Assert the protected path preserves its public error category.
	require.Equal(t, http.StatusForbidden, response.Code)
	var detail webapi.WebTerminalError
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &detail))
	require.Equal(t, webapi.WebTerminalErrorCodeProtectedPath, detail.Code)

	// Arrange and Act by closing a retained tab by ID.
	uc.EXPECT().CloseTerminal(gomock.Any(), "tab").Return(nil)
	response = httptest.NewRecorder()
	svc.ServeHTTP(
		response,
		httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/api/v1/web/terminals/tab", nil),
	)

	// Assert close succeeds without a working-directory lookup.
	require.Equal(t, http.StatusNoContent, response.Code)

	// Arrange a resolved scope with a retained tab and an unclassified checkout verification failure.
	uc.EXPECT().ListTerminals(gomock.Any(), target).Return(TerminalList{
		CWD: mo.Some("/broken-git"),
		Sessions: []TerminalSession{{
			ID:        "term-retained",
			TaskID:    "task",
			CWD:       "/broken-git",
			Title:     "zsh",
			Shell:     "/bin/zsh",
			Status:    TerminalRunning,
			ExitCode:  mo.None[int](),
			CreatedAt: time.Unix(1700000000, 0).UTC(),
		}},
		LaunchError: errors.New("git rev-parse failed: broken gitdir"),
	}, nil)

	// Act by listing the scope while live verification fails with an unclassified error.
	response = httptest.NewRecorder()
	svc.ServeHTTP(response, httptest.NewRequestWithContext(t.Context(), http.MethodGet,
		"/api/v1/web/tasks/task/terminals?session_id=member", nil))

	// Assert the existing tab stays discoverable with the original diagnostic in launch_error.
	require.Equal(t, http.StatusOK, response.Code)
	var degraded webapi.WebTerminalListResponse
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &degraded))
	require.NotNil(t, degraded.Cwd)
	require.Equal(t, "/broken-git", *degraded.Cwd)
	require.Len(t, degraded.Sessions, 1)
	require.Equal(t, "term-retained", degraded.Sessions[0].Id)
	require.NotNil(t, degraded.LaunchError)
	require.Equal(t, webapi.WebTerminalErrorCodeMissingDirectory, degraded.LaunchError.Code)
	require.Contains(t, degraded.LaunchError.Error, "broken gitdir")
}

// TestWebTerminalOriginRejectsBeforeAttach verifies the upgrade rejects a foreign authority.
func TestWebTerminalOriginRejectsBeforeAttach(t *testing.T) {
	t.Parallel()
	// Arrange a valid upgrade with a nonmatching Origin and no allowed attach calls.
	uc := NewMockTerminalUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, uc)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet,
		"http://workbench.example:8080/api/v1/web/terminals/tab/ws?cols=120&rows=40", nil)
	req.Header.Set("Origin", "http://workbench.example:9090")
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Sec-WebSocket-Version", "13")
	req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")

	// Act without a live connection: same-authority rejection precedes hijacking.
	response := httptest.NewRecorder()
	svc.ServeHTTP(response, req)

	// Assert the WebSocket boundary rejects the request before touching the terminal.
	require.Equal(t, http.StatusForbidden, response.Code)
}

// TestWebTerminalFailures verifies typed REST failures preserve the operation's status and code.
func TestWebTerminalFailures(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		method  string
		path    string
		failure error
		status  int
		code    webapi.WebTerminalErrorCode
	}{
		{
			name:    "unknown task",
			method:  http.MethodGet,
			path:    "/api/v1/web/tasks/task/terminals",
			failure: ErrUnknownTask,
			status:  http.StatusNotFound,
			code:    webapi.WebTerminalErrorCodeUnknownTask,
		},
		{
			name:    "unknown member",
			method:  http.MethodGet,
			path:    "/api/v1/web/tasks/task/terminals",
			failure: ErrUnknownSession,
			status:  http.StatusNotFound,
			code:    webapi.WebTerminalErrorCodeUnknownSession,
		},
		{
			name:    "missing directory record",
			method:  http.MethodPost,
			path:    "/api/v1/web/tasks/task/terminals",
			failure: ErrBrowserNoWorkingDirectory,
			status:  http.StatusUnprocessableEntity,
			code:    webapi.WebTerminalErrorCodeNoWorkingDirectory,
		},
		{
			name:    "invalid create",
			method:  http.MethodPost,
			path:    "/api/v1/web/tasks/task/terminals",
			failure: ErrTerminalInvalidInput,
			status:  http.StatusUnprocessableEntity,
			code:    webapi.WebTerminalErrorCodeInvalidInput,
		},
		{
			name:    "scope cap",
			method:  http.MethodPost,
			path:    "/api/v1/web/tasks/task/terminals",
			failure: ErrTerminalLimit,
			status:  http.StatusConflict,
			code:    webapi.WebTerminalErrorCodeLimitReached,
		},
		{
			name:    "unknown terminal",
			method:  http.MethodDelete,
			path:    "/api/v1/web/terminals/tab",
			failure: ErrUnknownTerminal,
			status:  http.StatusNotFound,
			code:    webapi.WebTerminalErrorCodeUnknownTerminal,
		},
		{
			name:    "unexpected close error",
			method:  http.MethodDelete,
			path:    "/api/v1/web/terminals/tab",
			failure: io.ErrUnexpectedEOF,
			status:  http.StatusInternalServerError,
			code:    "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange the use case's failure and its matching public request.
			uc := NewMockTerminalUsecase(gomock.NewController(t))
			svc := New(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, uc)
			target := TerminalTarget{
				TaskID:    "task",
				SessionID: mo.None[string](),
			}
			switch tc.method {
			case http.MethodGet:
				uc.EXPECT().ListTerminals(gomock.Any(), target).Return(TerminalList{}, tc.failure)
			case http.MethodPost:
				uc.EXPECT().CreateTerminal(gomock.Any(), CreateTerminalRequest{
					Target: target,
					Size:   TerminalSize{},
				}).
					Return(TerminalSession{}, tc.failure)
			case http.MethodDelete:
				uc.EXPECT().CloseTerminal(gomock.Any(), "tab").Return(tc.failure)
			}
			req := httptest.NewRequestWithContext(t.Context(), tc.method, tc.path, strings.NewReader("{}"))
			req.Header.Set(contentTypeHeader, jsonMedia)
			response := httptest.NewRecorder()

			// Act by dispatching the request through the registered HTTP handler.
			svc.ServeHTTP(response, req)

			// Assert status, machine-readable category when defined, and original diagnostic.
			require.Equal(t, tc.status, response.Code)
			var detail webapi.WebTerminalError
			require.NoError(t, json.Unmarshal(response.Body.Bytes(), &detail))
			require.Equal(t, tc.code, detail.Code)
			require.Equal(t, tc.failure.Error(), detail.Error)
		})
	}
}
