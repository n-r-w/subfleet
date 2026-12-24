//go:build !integration

package app

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestNewHTTPRuntimeTimeouts verifies daemon HTTP server header, body, and idle keep-alive bounds.
func TestNewHTTPRuntimeTimeouts(t *testing.T) {
	t.Parallel()

	// Arrange Go's default client idle pool bound for comparison.
	defaultClientIdle := http.DefaultTransport.(*http.Transport).IdleConnTimeout

	// Act by constructing the daemon HTTP runtime with a stub handler.
	runtime := newHTTPRuntime(t.Context(), http.NotFoundHandler(), reloadReplyTimeout)

	// Assert explicit header, body, and idle timeouts keep keep-alive open past standard client pools.
	require.Equal(t, 10*time.Second, runtime.server.ReadHeaderTimeout)
	require.Equal(t, 60*time.Second, runtime.server.ReadTimeout)
	require.Equal(t, 120*time.Second, runtime.server.IdleTimeout)
	require.Greater(t, runtime.server.IdleTimeout, defaultClientIdle)
	require.GreaterOrEqual(t, runtime.server.ReadTimeout, runtime.server.ReadHeaderTimeout)
}
