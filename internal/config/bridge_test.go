//go:build !integration

package config

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
)

// TestBridgeSessionID checks that an explicit invalid ID never selects external access.
func TestBridgeSessionID(t *testing.T) {
	// Arrange values which are not positive, decimal global session IDs.
	const key = "SUBFLEET_SESSION_ID"
	for _, value := range []string{
		"", " ", "sf-1 ", " sf-1", "sf-", "sf-0", "sf-01", "sf-+1", "1", "sf-9223372036854775808",
	} {
		t.Setenv(key, value)
		// Act and assert: reject rather than normalize or drop the value.
		_, err := BridgeSessionID()
		require.Error(t, err, value)
	}
	// Act with a valid ID and contradictory hints.
	t.Setenv(key, "sf-12")
	t.Setenv("SUBFLEET_CALLER", "orchestrator")
	t.Setenv("SUBFLEET_DEPTH", "0")
	id, err := BridgeSessionID()
	// Assert the ID is unchanged.
	require.NoError(t, err)
	require.Equal(t, mo.Some("sf-12"), id)
}
