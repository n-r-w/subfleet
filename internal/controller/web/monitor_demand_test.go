//go:build !integration

package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestMonitorDemandLimits rejects malformed and excessive requests before resolving an unknown connection.
func TestMonitorDemandLimits(t *testing.T) {
	t.Parallel()
	const (
		prefix        = `{"connection_id":"unknown","revision":1,"visible":true,"interests":[`
		interest      = `{"key":"file","kind":"file","token":"private-token-not-for-output"}`
		mixedSelector = `{"key":"g","kind":"file","token":"private-token-not-for-output","task_id":"task"}`
		tail          = `]}`
	)
	for _, tc := range []struct {
		name   string
		body   string
		status int
	}{
		{
			name:   "body size",
			body:   prefix + strings.Repeat(" ", maxMonitorBody) + tail,
			status: http.StatusRequestEntityTooLarge,
		},
		{
			name: "interest limit", body: prefix + strings.Repeat(interest+",", maxMonitorInterests) + interest + tail,
			status: http.StatusRequestEntityTooLarge,
		},
		{
			name: "inventory",
			body: prefix +
				`{"key":"a","kind":"worktrees","task_id":"t"}` + tail,
			status: http.StatusNotFound,
		},
		{
			name: "inventory selector",
			body: prefix +
				`{"key":"a","kind":"worktrees","project_key":"p","worktree_id":"id"}` + tail,
			status: http.StatusBadRequest,
		},
		{
			name: "path checkout",
			body: prefix +
				`{"key":"a","kind":"checkout","project_key":"p","worktree_path":"/tmp/w"}` + tail,
			status: http.StatusNotFound,
		},
		{
			name: "checkout scope",
			body: prefix +
				`{"key":"a","kind":"checkout","task_id":"t","scope":"project"}` + tail,
			status: http.StatusBadRequest,
		},
		{
			name: "session listing",
			body: prefix +
				`{"key":"a","kind":"listing","task_id":"t","session_id":"s","scope":"project"}` + tail,
			status: http.StatusNotFound,
		},
		{
			name: "path search",
			body: prefix +
				`{"key":"a","kind":"search","task_id":"t","scope":"project","worktree_path":"/tmp/w"}` + tail,
			status: http.StatusNotFound,
		},
		{
			name: "host selector",
			body: prefix +
				`{"key":"a","kind":"file","scope":"host","path":"/f","task_id":"t","worktree_path":"/w"}` + tail,
			status: http.StatusBadRequest,
		},
		{
			name: "grant selector",
			body: prefix +
				`{"key":"a","kind":"file","token":"t","worktree_path":"/w"}` + tail,
			status: http.StatusBadRequest,
		},
		{
			name: "blank path",
			body: prefix +
				`{"key":"a","kind":"git","task_id":"t","worktree_path":""}` + tail,
			status: http.StatusBadRequest,
		},
		{
			name: "relative path",
			body: prefix +
				`{"key":"a","kind":"git","task_id":"t","worktree_path":"w"}` + tail,
			status: http.StatusBadRequest,
		},
		{
			name: "blank session",
			body: prefix +
				`{"key":"a","kind":"git","task_id":"t","session_id":" "}` + tail,
			status: http.StatusBadRequest,
		},
		{
			name: "mixed task",
			body: prefix +
				`{"key":"a","kind":"git","task_id":"t","session_id":"s","worktree_path":"/w"}` + tail,
			status: http.StatusBadRequest,
		},
		{
			name: "mixed row",
			body: prefix +
				`{"key":"a","kind":"row","project_key":"p","worktree_id":"id","worktree_path":"/w"}` + tail,
			status: http.StatusBadRequest,
		},
		{
			name: "blank tree",
			body: prefix +
				`{"key":"a","kind":"row","project_key":"p","worktree_id":""}` + tail,
			status: http.StatusBadRequest,
		},
		{
			name: "path row",
			body: prefix +
				`{"key":"a","kind":"row","project_key":"p","worktree_path":"/w"}` + tail,
			status: http.StatusNotFound,
		},
		{name: "duplicate", body: prefix + interest + "," + interest + tail, status: http.StatusBadRequest},
		{name: "trailing value", body: prefix + tail + "null", status: http.StatusBadRequest},
		{
			name: "invalid union", body: prefix + mixedSelector + tail,
			status: http.StatusBadRequest,
		},
		{name: "unknown connection", body: prefix + interest + tail, status: http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange the HTTP boundary without a registered monitoring connection.
			svc := New(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			req := httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPut,
				"/api/v1/web/monitor/demand",
				strings.NewReader(tc.body),
			)
			req.ContentLength = -1
			req.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()

			// Act through the generated router with no advertised body length.
			svc.ServeHTTP(response, req)

			// Assert the limit or shape takes precedence and grant data is not echoed.
			require.Equal(t, tc.status, response.Code)
			require.NotContains(t, response.Body.String(), "private-token-not-for-output")
		})
	}
}
