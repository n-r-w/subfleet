//go:build !integration

package web

import (
	"encoding/json/v2"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// TestWebProjectTerminalSelectors verifies blank selectors are rejected before reaching the use case.
func TestWebProjectTerminalSelectors(t *testing.T) {
	t.Parallel()
	// Arrange explicit blank worktree selectors on both endpoints.
	svc := New(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	blank := " "
	// Act on both project terminal endpoints.
	list, listErr := svc.ListWebProjectTerminals(t.Context(), webapi.ListWebProjectTerminalsRequestObject{
		ProjectKey: "project",
		Params: webapi.ListWebProjectTerminalsParams{
			WorktreePath: nil,
			WorktreeId:   &blank,
		},
	})
	created, createErr := svc.CreateWebProjectTerminal(t.Context(), webapi.CreateWebProjectTerminalRequestObject{
		ProjectKey: "project",
		Body: &webapi.CreateWebProjectTerminalJSONRequestBody{
			WorktreePath: nil,
			WorktreeId:   &blank,
			Rows:         nil,
			Cols:         nil,
		},
	})
	// Assert validation uses the typed bad-request responses.
	require.NoError(t, listErr)
	require.NoError(t, createErr)
	require.IsType(t, webapi.ListWebProjectTerminals400JSONResponse{}, list)
	require.IsType(t, webapi.CreateWebProjectTerminal400JSONResponse{}, created)
}

// TestWebTerminalREST verifies scoped list, create error mapping, and explicit close.
func TestWebTerminalREST(t *testing.T) {
	t.Parallel()
	// Arrange an unavailable worktree with retained terminal metadata.
	uc := NewMockTerminalUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, uc, nil, nil, nil, nil, nil, nil)
	target := ReviewTarget{
		WorktreePath: mo.None[string](),
		Kind:         TargetKindTask,
		TaskID:       "task",
		SessionID:    mo.Some("member"),
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
	}
	uc.EXPECT().ListTerminals(gomock.Any(), target).Return(TerminalList{
		CWD:         mo.Some("/removed"),
		Sessions:    []TerminalSession{},
		LaunchError: workspace.ErrMissingWorkingDirectory,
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

	// Arrange a protected checkout with an underlying path-policy diagnostic.
	cause := errors.New("checkout overlaps private data")
	uc.EXPECT().CreateTerminal(gomock.Any(), CreateTerminalRequest{
		Target: target,
		Size: TerminalSize{
			Cols: 99,
			Rows: 0,
		},
	}).Return(TerminalSession{}, errors.Join(workspace.ErrWorkingDirectoryProtected, cause))

	// Act by creating a terminal in the same scope.
	response = httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/web/tasks/task/terminals",
		strings.NewReader(`{"session_id":"member","cols":99}`))
	req.Header.Set(contentTypeHeader, jsonMedia)
	svc.ServeHTTP(response, req)

	// Assert the protected path preserves its public error category and complete diagnostic.
	require.Equal(t, http.StatusForbidden, response.Code)
	var detail webapi.WebTerminalError
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &detail))
	require.Equal(t, webapi.WebTerminalErrorCodeProtectedPath, detail.Code)
	require.Equal(t, "protected path\nprotected working directory\ncheckout overlaps private data", detail.Error)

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
	require.Equal(t, webapi.WebTerminalErrorCodeLaunchUnavailable, degraded.LaunchError.Code)
	require.Equal(t, "git rev-parse failed: broken gitdir", degraded.LaunchError.Error)
}

// TestWebTerminalHandshakeRejections verifies the pre-upgrade status and media type without attaching.
func TestWebTerminalHandshakeRejections(t *testing.T) {
	t.Parallel()
	const (
		endpoint  = "http://workbench.example:8080/api/v1/web/terminals/tab/ws"
		validKey  = "dGhlIHNhbXBsZSBub25jZQ=="
		plainText = "text/plain"
	)
	for _, tc := range []struct {
		name      string
		query     string
		key       string
		origin    string
		status    int
		mediaType string
	}{
		{
			name: "foreign origin", query: "?cols=120&rows=40", key: validKey,
			origin: "http://workbench.example:9090", status: http.StatusForbidden, mediaType: plainText,
		},
		{
			name: "bad key", query: "", key: "invalid", origin: "",
			status: http.StatusBadRequest, mediaType: plainText,
		},
		{
			name: "malformed query", query: "?cols=%ZZ", key: validKey, origin: "",
			status: http.StatusBadRequest, mediaType: jsonMedia,
		},
		{
			name: "not an upgrade", query: "", key: "", origin: "",
			status: http.StatusUpgradeRequired, mediaType: plainText,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a Web router with no permitted attachment calls.
			uc := NewMockTerminalUsecase(gomock.NewController(t))
			svc := New(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, uc, nil, nil, nil, nil, nil, nil)
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, endpoint+tc.query, nil)
			if tc.key != "" {
				req.Header.Set("Connection", "Upgrade")
				req.Header.Set("Upgrade", "websocket")
				req.Header.Set("Sec-WebSocket-Version", "13")
				req.Header.Set("Sec-WebSocket-Key", tc.key)
			}
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}

			// Act by dispatching the request without a live connection.
			response := httptest.NewRecorder()
			svc.ServeHTTP(response, req)

			// Assert the rejection matches the handshake contract.
			require.Equal(t, tc.status, response.Code)
			mediaType, _, err := mime.ParseMediaType(response.Header().Get(contentTypeHeader))
			require.NoError(t, err)
			require.Equal(t, tc.mediaType, mediaType)
			if mediaType == jsonMedia {
				var detail webapi.ErrorDetail
				require.NoError(t, json.Unmarshal(response.Body.Bytes(), &detail))
				require.NotEmpty(t, detail.Error)
			}
		})
	}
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
			failure: workspace.ErrNoWorkingDirectory,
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
			svc := New(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, uc, nil, nil, nil, nil, nil, nil)
			target := ReviewTarget{
				WorktreePath: mo.None[string](),
				Kind:         TargetKindTask,
				TaskID:       "task",
				SessionID:    mo.None[string](),
				ProjectKey:   "",
				WorktreeID:   mo.None[string](),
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
			diagnostic := tc.failure.Error()
			if tc.code == webapi.WebTerminalErrorCodeNoWorkingDirectory {
				diagnostic = "task has no registered working directory"
			}
			require.Equal(t, diagnostic, detail.Error)
		})
	}
}
