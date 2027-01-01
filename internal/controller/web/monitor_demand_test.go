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
