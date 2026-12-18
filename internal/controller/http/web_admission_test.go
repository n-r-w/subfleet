//go:build !integration

package http

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/config"
)

// TestIsLoopbackAuthority verifies IPv4, localhost, and bracketed IPv6 loopback authority parsing and port matching.
func TestIsLoopbackAuthority(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name      string
		authority string
		port      string
		want      bool
	}{
		{name: "ipv4 loopback matching port", authority: "127.0.0.1:7338", port: "7338", want: true},
		{name: "alternate ipv4 loopback matching port", authority: "127.0.0.2:7338", port: "7338", want: true},
		{name: "localhost matching port", authority: "localhost:7338", port: "7338", want: true},
		{name: "uppercase localhost matching port", authority: "LOCALHOST:7338", port: "7338", want: true},
		{name: "bracketed ipv6 loopback matching port", authority: "[::1]:7338", port: "7338", want: true},
		{name: "bracketed ipv6 loopback default port 80", authority: "[::1]", port: "80", want: true},
		{name: "bracketed ipv6 loopback implicit port mismatch", authority: "[::1]", port: "7338", want: false},
		{name: "ipv4 default port 80", authority: "127.0.0.1", port: "80", want: true},
		{name: "localhost default port 80", authority: "localhost", port: "80", want: true},
		{name: "ipv4 mapped ipv6 loopback", authority: "[::ffff:127.0.0.1]:7338", port: "7338", want: true},
		{name: "wrong ipv4 port", authority: "127.0.0.1:7337", port: "7338", want: false},
		{name: "wrong ipv6 port", authority: "[::1]:7337", port: "7338", want: false},
		{name: "unbracketed ipv6", authority: "::1", port: "80", want: false},
		{name: "bracketed ipv4 rejected", authority: "[127.0.0.1]:7338", port: "7338", want: false},
		{name: "bracketed localhost rejected", authority: "[localhost]:7338", port: "7338", want: false},
		{name: "ipv6 zone rejected", authority: "[::1%lo]:7338", port: "7338", want: false},
		{name: "lan ip rejected", authority: "192.168.1.42:7338", port: "7338", want: false},
		{name: "wildcard ipv4 rejected", authority: "0.0.0.0:7338", port: "7338", want: false},
		{name: "wildcard ipv6 rejected", authority: "[::]:7338", port: "7338", want: false},
		{name: "external hostname rejected", authority: "evil.example:7338", port: "7338", want: false},
		{name: "empty authority rejected", authority: "", port: "80", want: false},
		{name: "empty host rejected", authority: ":7338", port: "7338", want: false},
		{name: "empty port rejected", authority: "127.0.0.1:", port: "7338", want: false},
		{name: "extra colon rejected", authority: "localhost:7338:80", port: "7338", want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange and Act by evaluating the loopback authority matcher.
			got := isLoopbackAuthority(tc.authority, tc.port)

			// Assert the expected allow/deny decision.
			require.Equal(t, tc.want, got)
		})
	}
}

// TestPrimaryAdmission checks primary authority rules before Web fallback on the default port.
func TestPrimaryAdmission(t *testing.T) {
	t.Parallel()

	// Arrange a primary listener with a recognizable fallback.
	fallback := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	svc := New("80", "/mcp", http.NotFoundHandler(), nil, nil, nil, nil, fallback)
	for _, tc := range []struct {
		host, origin string
		want         int
	}{
		{"localhost", "http://127.0.0.1", http.StatusNoContent},
		{"[localhost]:80", "http://[127.0.0.1]:80", http.StatusNoContent},
		{"127.0.0.2", "http://localhost", http.StatusForbidden},
		{"localhost", "http://[::1]:80", http.StatusForbidden},
		{"localhost", "https://localhost", http.StatusForbidden},
	} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		req.Host = tc.host
		req.Header.Set("Origin", tc.origin)
		rec := httptest.NewRecorder()

		// Act through the primary controller, not the dedicated wrapper.
		svc.ServeHTTP(rec, req)

		// Assert only primary authorities reach the fallback.
		require.Equal(t, tc.want, rec.Code, "%s from %s", tc.host, tc.origin)
	}
}

// TestProtectWebHandlerLocalMode verifies dedicated local-mode Host and Origin enforcement.
func TestProtectWebHandlerLocalMode(t *testing.T) {
	t.Parallel()

	okHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	for _, tc := range []struct {
		name    string
		port    string
		host    string
		origins []string
		want    int
	}{
		{name: "ipv6 host without origin", port: "7338", host: "[::1]:7338", origins: nil, want: http.StatusOK},
		{
			name:    "ipv6 host with matching origin",
			port:    "7338",
			host:    "[::1]:7338",
			origins: []string{"http://[::1]:7338"},
			want:    http.StatusOK,
		},
		{
			name:    "ipv6 default port 80 with origin",
			port:    "80",
			host:    "[::1]",
			origins: []string{"http://[::1]"},
			want:    http.StatusOK,
		},
		{
			name:    "non-loopback host rejected",
			port:    "7338",
			host:    "evil.example:7338",
			origins: nil,
			want:    http.StatusForbidden,
		},
		{
			name:    "mismatched origin rejected",
			port:    "7338",
			host:    "[::1]:7338",
			origins: []string{"http://evil.example:7338"},
			want:    http.StatusForbidden,
		},
		{
			name:    "https origin rejected",
			port:    "7338",
			host:    "[::1]:7338",
			origins: []string{"https://[::1]:7338"},
			want:    http.StatusForbidden,
		},
		{
			name:    "multiple origins rejected",
			port:    "7338",
			host:    "[::1]:7338",
			origins: []string{"http://[::1]:7338", "http://[::1]:7338"},
			want:    http.StatusForbidden,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange a dedicated local web handler and synthetic HTTP request.
			handler := ProtectWebHandler(config.WebModeLocal, tc.port, okHandler)
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://127.0.0.1/", nil)
			req.Host = tc.host
			for _, origin := range tc.origins {
				req.Header.Add("Origin", origin)
			}
			rec := httptest.NewRecorder()

			// Act by serving the request through local-mode protection.
			handler.ServeHTTP(rec, req)

			// Assert the expected admission status code.
			require.Equal(t, tc.want, rec.Code)
		})
	}
}

// TestProtectWebHandlerLANMode verifies LAN mode allows LAN hosts and blocks cross-site browser POST requests.
func TestProtectWebHandlerLANMode(t *testing.T) {
	t.Parallel()

	okHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	handler := ProtectWebHandler(config.WebModeLAN, "7338", okHandler)

	for _, tc := range []struct {
		name         string
		method       string
		origin       string
		secFetchSite string
		want         int
	}{
		{name: "get lan host", method: http.MethodGet, origin: "", secFetchSite: "", want: http.StatusOK},
		{name: "non-browser post", method: http.MethodPost, origin: "", secFetchSite: "", want: http.StatusOK},
		{
			name:         "same-origin plain http post",
			method:       http.MethodPost,
			origin:       "http://192.168.1.42:7338",
			secFetchSite: "",
			want:         http.StatusOK,
		},
		{
			name:         "cross-site sec-fetch-site post rejected",
			method:       http.MethodPost,
			origin:       "http://evil.example",
			secFetchSite: "cross-site",
			want:         http.StatusForbidden,
		},
		{
			name:         "mismatched plain http origin post rejected",
			method:       http.MethodPost,
			origin:       "http://evil.example",
			secFetchSite: "",
			want:         http.StatusForbidden,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange a LAN-addressed request with the scenario's browser headers.
			req := httptest.NewRequestWithContext(t.Context(), tc.method, "http://192.168.1.42:7338/api/v1/reload", nil)
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if tc.secFetchSite != "" {
				req.Header.Set("Sec-Fetch-Site", tc.secFetchSite)
			}
			rec := httptest.NewRecorder()

			// Act by dispatching through LAN CrossOriginProtection.
			handler.ServeHTTP(rec, req)

			// Assert the expected admission status code.
			require.Equal(t, tc.want, rec.Code)
		})
	}
}
