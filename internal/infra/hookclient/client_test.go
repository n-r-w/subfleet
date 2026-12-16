//go:build !integration

package hookclient

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/usecase/clienthook"
)

// TestClientRejectsMalformedAndNonLoopbackEndpoints verifies lazy setup error reporting for invalid daemon URLs.
func TestClientRejectsMalformedAndNonLoopbackEndpoints(t *testing.T) {
	t.Parallel()

	// Arrange malformed and non-loopback endpoint URLs.
	invalidEndpoints := []string{
		"",
		"://bad-url",
		"http://example.com:7337",
		"http://127.0.0.1:7337/unexpected-path",
	}

	// Act & Assert each invalid client returns an error on SessionStart and Restore without panicking.
	for _, endpoint := range invalidEndpoints {
		c := New(endpoint, 0)
		_, startErr := c.SessionStart(t.Context(), clienthook.SessionStartRequest{})
		require.Error(t, startErr)

		_, restoreErr := c.Restore(t.Context(), clienthook.RestoreRequest{})
		require.Error(t, restoreErr)
	}

	// Assert nil receiver returns an error cleanly.
	var nilClient *Client
	_, err := nilClient.SessionStart(t.Context(), clienthook.SessionStartRequest{})
	require.Error(t, err)
	_, err = nilClient.Restore(t.Context(), clienthook.RestoreRequest{})
	require.Error(t, err)
}
