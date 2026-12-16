//go:build !integration

package loopbackhttp

import (
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestParseEndpoint verifies valid loopback origins are accepted and non-loopback or non-origin URLs are rejected.
func TestParseEndpoint(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		raw   string
		valid bool
	}{
		{name: "ipv4_http_origin", raw: "http://127.0.0.1:7337", valid: true},
		{name: "ipv4_http_root_slash", raw: "http://127.0.0.1:7337/", valid: true},
		{name: "ipv4_https_origin", raw: "https://127.0.0.1:7337", valid: true},
		{name: "localhost_mixed_case", raw: "http://LocalHost:7337", valid: true},
		{name: "ipv6_loopback", raw: "http://[::1]:7337", valid: true},
		{name: "empty", raw: "", valid: false},
		{name: "whitespace_only", raw: "   \t\n ", valid: false},
		{name: "non_http_scheme", raw: "ws://127.0.0.1:7337", valid: false},
		{name: "non_loopback_host", raw: "http://example.com:7337", valid: false},
		{name: "non_loopback_ip", raw: "http://192.168.1.10:7337", valid: false},
		{name: "userinfo", raw: "http://user:pass@127.0.0.1:7337", valid: false},
		{name: "fragment", raw: "http://127.0.0.1:7337#frag", valid: false},
		{name: "non_root_path", raw: "http://127.0.0.1:7337/other", valid: false},
		{name: "raw_path_encoded_slash", raw: "http://127.0.0.1:7337/%2f", valid: false},
		{name: "query", raw: "http://127.0.0.1:7337?agent=worker", valid: false},
		{name: "bare_question_mark", raw: "http://127.0.0.1:7337?", valid: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange input URL from test case and act by parsing it.
			target, err := ParseEndpoint(tc.raw)

			// Assert acceptance or rejection.
			if !tc.valid {
				require.Error(t, err)
				require.Nil(t, target)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, target)
			require.Equal(t, tc.raw, target.String())
		})
	}
}

// TestParseEndpointPreservesParseCause verifies malformed URLs keep the underlying *url.Error cause.
func TestParseEndpointPreservesParseCause(t *testing.T) {
	t.Parallel()

	// Arrange a malformed URL with an invalid escape sequence.
	const raw = "http://127.0.0.1/bad%2"

	// Act by parsing the malformed endpoint.
	target, err := ParseEndpoint(raw)

	// Assert the wrapped *url.Error cause survives.
	require.Error(t, err)
	require.Nil(t, target)
	var urlErr *url.Error
	require.ErrorAs(t, err, &urlErr)
	require.Equal(t, raw, urlErr.URL)
}

// TestNewClientConfiguresDirectNoRedirectTransport verifies proxy-free, redirect-rejecting, and timeout settings.
func TestNewClientConfiguresDirectNoRedirectTransport(t *testing.T) {
	t.Parallel()

	t.Run("zero_options_default_all_timeouts_to_zero", func(t *testing.T) {
		t.Parallel()

		// Arrange zero ClientOptions and act by constructing the client.
		client := NewClient(ClientOptions{})

		// Assert proxy is disabled, redirects are rejected, and all timeouts default to zero.
		require.NotNil(t, client)
		require.Zero(t, client.Timeout)
		require.Nil(t, client.Jar)
		require.NotNil(t, client.CheckRedirect)
		require.ErrorIs(t, client.CheckRedirect(&http.Request{}, nil), http.ErrUseLastResponse)

		transport, ok := client.Transport.(*http.Transport)
		require.True(t, ok)
		require.NotSame(t, http.DefaultTransport, transport)
		require.Nil(t, transport.Proxy)
		require.Zero(t, transport.ResponseHeaderTimeout)
		require.Zero(t, transport.IdleConnTimeout)
	})

	t.Run("explicit_timeouts_are_applied", func(t *testing.T) {
		t.Parallel()

		// Arrange explicit timeout options and act by constructing the client.
		opts := ClientOptions{
			Timeout:               15 * time.Second,
			ResponseHeaderTimeout: 3 * time.Second,
			IdleConnTimeout:       5 * time.Second,
		}
		client := NewClient(opts)

		// Assert client and transport receive the configured timeouts.
		require.Equal(t, opts.Timeout, client.Timeout)
		transport, ok := client.Transport.(*http.Transport)
		require.True(t, ok)
		require.Equal(t, opts.ResponseHeaderTimeout, transport.ResponseHeaderTimeout)
		require.Equal(t, opts.IdleConnTimeout, transport.IdleConnTimeout)
	})
}
