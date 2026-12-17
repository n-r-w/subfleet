//go:build !integration

package http

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	state "github.com/n-r-w/subfleet/internal/domain/session"
)

// TestServeHTTPPreservesHistoryPathValue verifies loopback routing keeps PathValue("id") intact for history routes.
func TestServeHTTPPreservesHistoryPathValue(t *testing.T) {
	t.Parallel()

	// Arrange an HTTP controller with a mocked history stream expecting session ID "sf-42".
	ctrl := gomock.NewController(t)
	inspection := NewMockOperatorUsecase(ctrl)
	stream := NewMockHistoryStream(ctrl)
	stream.EXPECT().Next(gomock.Any()).Return(state.HistoryEvent{}, io.EOF).AnyTimes()
	stream.EXPECT().Close().Times(1)

	var gotReq HistoryRequest
	inspection.EXPECT().
		OpenHistory(gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, req HistoryRequest) (HistoryStream, error) {
			gotReq = req
			return stream, nil
		})

	webCalled := false
	web := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		webCalled = true
		w.WriteHeader(http.StatusTeapot)
	})
	svc := New("7337", "/mcp", http.NotFoundHandler(), nil, inspection, nil, nil, web)
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodGet,
		"http://127.0.0.1:7337/api/v1/sessions/sf-42/events",
		nil,
	)
	rec := httptest.NewRecorder()

	// Act by serving the legacy Operator history request.
	svc.ServeHTTP(rec, req)

	// Assert the history handler received PathValue("id") without invoking the web handler.
	require.False(t, webCalled)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "sf-42", gotReq.ID)
	require.Equal(t, mo.None[string](), gotReq.Selection.Initiator)
}

// TestServeHTTPPreservesLegacyMethodNotAllowed verifies legacy routes keep 405 Method Not Allowed and Allow headers.
func TestServeHTTPPreservesLegacyMethodNotAllowed(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name      string
		method    string
		path      string
		wantAllow string
	}{
		{
			name:      "get hook session start",
			method:    http.MethodGet,
			path:      "/api/v1/hooks/session-start",
			wantAllow: http.MethodPost,
		},
		{
			name:      "get hook restore",
			method:    http.MethodGet,
			path:      "/api/v1/hooks/restore",
			wantAllow: http.MethodPost,
		},
		{
			name:      "get reload",
			method:    http.MethodGet,
			path:      "/api/v1/reload",
			wantAllow: http.MethodPost,
		},
		{
			name:      "post agents",
			method:    http.MethodPost,
			path:      "/api/v1/agents",
			wantAllow: "GET, HEAD",
		},
		{
			name:      "post history",
			method:    http.MethodPost,
			path:      "/api/v1/sessions/sf-1/events",
			wantAllow: "GET, HEAD",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange an HTTP controller with a sentinel web fallback handler.
			webCalled := false
			web := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				webCalled = true
				w.WriteHeader(http.StatusTeapot)
			})
			svc := New("7337", "/mcp", http.NotFoundHandler(), nil, nil, nil, nil, web)
			req := httptest.NewRequestWithContext(
				t.Context(),
				tc.method,
				"http://127.0.0.1:7337"+tc.path,
				nil,
			)
			rec := httptest.NewRecorder()

			// Act by sending a mismatched HTTP method to a legacy route.
			svc.ServeHTTP(rec, req)

			// Assert 405 and Allow are produced by the legacy mux without delegating to web.
			require.False(t, webCalled)
			require.Equal(t, http.StatusMethodNotAllowed, rec.Code)
			require.Equal(t, tc.wantAllow, rec.Header().Get("Allow"))
		})
	}
}

// TestServeHTTPDelegatesNonLegacyRoutesToWeb verifies all methods on non-legacy paths delegate to the web handler.
func TestServeHTTPDelegatesNonLegacyRoutesToWeb(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		method string
		path   string
		status int
		allow  string
	}{
		{name: "get root", method: http.MethodGet, path: "/", status: http.StatusOK, allow: ""},
		{name: "get favicon", method: http.MethodGet, path: "/favicon.ico", status: http.StatusOK, allow: ""},
		{name: "get projects spa", method: http.MethodGet, path: "/projects", status: http.StatusOK, allow: ""},
		{name: "get unknown spa", method: http.MethodGet, path: "/unknown-spa-route", status: http.StatusOK, allow: ""},
		{name: "get web api projects", method: http.MethodGet, path: "/api/v1/projects", status: http.StatusOK, allow: ""},
		{
			name:   "post web api projects",
			method: http.MethodPost,
			path:   "/api/v1/projects",
			status: http.StatusMethodNotAllowed,
			allow:  "GET, HEAD",
		},
		{
			name:   "delete web api session",
			method: http.MethodDelete,
			path:   "/api/v1/sessions/sf-1",
			status: http.StatusMethodNotAllowed,
			allow:  "GET, HEAD",
		},
		{
			name:   "post root",
			method: http.MethodPost,
			path:   "/",
			status: http.StatusMethodNotAllowed,
			allow:  "GET, HEAD",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange an HTTP controller whose web handler records the delegated method and path.
			var gotMethod, gotPath string
			web := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotMethod = r.Method
				gotPath = r.URL.Path
				if tc.allow != "" {
					w.Header().Set("Allow", tc.allow)
				}
				w.WriteHeader(tc.status)
			})
			svc := New("7337", "/mcp", http.NotFoundHandler(), nil, nil, nil, nil, web)
			req := httptest.NewRequestWithContext(
				t.Context(),
				tc.method,
				"http://127.0.0.1:7337"+tc.path,
				nil,
			)
			rec := httptest.NewRecorder()

			// Act by serving a non-legacy request through the loopback controller.
			svc.ServeHTTP(rec, req)

			// Assert the request reached the web handler unchanged with its exact status and headers.
			require.Equal(t, tc.method, gotMethod)
			require.Equal(t, tc.path, gotPath)
			require.Equal(t, tc.status, rec.Code)
			require.Equal(t, tc.allow, rec.Header().Get("Allow"))
		})
	}
}

// TestServeHTTPDefaultsNilWebHandlerToNotFound verifies a nil web handler safely serves 404 on non-legacy routes.
func TestServeHTTPDefaultsNilWebHandlerToNotFound(t *testing.T) {
	t.Parallel()

	// Arrange an HTTP controller constructed with a nil web handler.
	svc := New("7337", "/mcp", http.NotFoundHandler(), nil, nil, nil, nil, nil)

	for _, path := range []string{"/", "/api/v1/projects"} {
		// Act by requesting a non-legacy route.
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://127.0.0.1:7337"+path, nil)
		rec := httptest.NewRecorder()
		svc.ServeHTTP(rec, req)

		// Assert the default fallback responds with 404 Not Found.
		require.Equal(t, http.StatusNotFound, rec.Code)
	}
}
