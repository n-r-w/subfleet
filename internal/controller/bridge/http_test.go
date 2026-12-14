//go:build !integration

package bridge

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
)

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
