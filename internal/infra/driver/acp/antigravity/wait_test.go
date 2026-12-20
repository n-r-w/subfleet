//go:build !integration

package antigravity

import (
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
)

// TestManagedWaitLimit checks that the managed profile reports its native deadline margin.
func TestManagedWaitLimit(t *testing.T) {
	t.Parallel()
	// Arrange the production adapter.
	registration := Registration("unused")

	// Act by querying the wait capability.
	limited, ok := registration.Profile.(acp.WaitLimitedProfile)

	// Assert the expected host policy.
	require.True(t, ok)
	require.Equal(t, mo.Some(150*time.Second), limited.ManagedWaitLimit())
}
