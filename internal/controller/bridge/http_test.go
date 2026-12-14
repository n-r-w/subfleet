//go:build !integration

package bridge

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestParseEndpoint checks that the bridge accepts only daemon base URLs and supplies the MCP route.
func TestParseEndpoint(t *testing.T) {
	t.Parallel()

	// Arrange loopback URLs that differ only after the origin.
	const origin = "http://127.0.0.1:7337"
	for _, tc := range []struct {
		name, suffix string
		valid        bool
	}{
		{"origin", "", true},
		{"slash", "/", true},
		{"path", "/other", false},
		{"query", "?agent=worker", false},
		{"bare question mark", "?", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Act before any request can reach the daemon.
			target, err := parseEndpoint(origin + tc.suffix)

			// Assert local rejection or the exact upstream URL.
			if !tc.valid {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, origin+"/mcp", target.String())
		})
	}
}

// TestEndpointParseCause checks that the original URL parser error remains available to the operator.
func TestEndpointParseCause(t *testing.T) {
	t.Parallel()
	// Arrange a malformed URL with token-shaped text.
	const endpoint = "http://127.0.0.1/sfo_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa%2"
	// Act while constructing the HTTP target.
	_, err := parseEndpoint(endpoint)
	// Assert the original URL and parser cause survive.
	var original *url.Error
	require.ErrorAs(t, err, &original)
	require.Equal(t, endpoint, original.URL)
	require.ErrorContains(t, err, original.Error())
}
