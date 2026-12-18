//go:build !integration

package mcp

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/mcpwire"
)

// TestRejectBridgeHeaders checks duplicates and empty values before the SDK can negotiate a session.
func TestRejectBridgeHeaders(t *testing.T) {
	t.Parallel()
	// Arrange managed headers with no unambiguous principal.
	for _, proofs := range [][]string{{""}, {"one", "two"}, {"managed"}} {
		for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
			req := httptest.NewRequestWithContext(t.Context(), method, mcpwire.Path, nil)
			req.Header.Set(mcpwire.AuthorizationHeader, mcpwire.BridgeMarker)
			req.Header["X-Subfleet-Managed-Proof"] = proofs
			if proofs[0] == "managed" {
				req.Header.Set(mcpwire.DelegatedSessionHeader, "sf-1")
			}
			w := httptest.NewRecorder()
			// Act and assert rejection before SDK or use case access.
			New(nil, "test").ServeHTTP(w, req)
			require.Equal(t, http.StatusBadRequest, w.Code)
		}
	}
	// Arrange invalid bridge headers for each supported HTTP method.
	const marker = "Bearer subfleet-bridge"
	for _, tc := range []struct {
		marker, session []string
		status          int
	}{
		{nil, nil, http.StatusForbidden},
		{[]string{"Bearer other"}, nil, http.StatusForbidden},
		{[]string{marker, marker}, nil, http.StatusForbidden},
		{[]string{marker}, []string{""}, http.StatusBadRequest},
		{[]string{marker}, []string{"sf-1", "sf-1"}, http.StatusBadRequest},
		{[]string{marker}, []string{"sf-1,sf-2"}, http.StatusBadRequest},
		{[]string{marker}, []string{"sf-0"}, http.StatusBadRequest},
	} {
		for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
			req := httptest.NewRequestWithContext(t.Context(), method, mcpwire.Path, nil)
			req.Header["Authorization"] = tc.marker
			req.Header["X-Subfleet-Session-Id"] = tc.session
			w := httptest.NewRecorder()
			// Act without a configured transport.
			new(Service).ServeHTTP(w, req)
			// Assert admission ends at the malformed request.
			require.Equal(t, tc.status, w.Code)
			require.Empty(t, w.Header().Get("Mcp-Session-Id"))
		}
	}
}
