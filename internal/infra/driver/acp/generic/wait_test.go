//go:build !integration

package generic

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
)

// TestManagedWaitLimit checks that a generic profile imposes no host ceiling.
func TestManagedWaitLimit(t *testing.T) {
	t.Parallel()
	// Arrange the production adapter.
	registration := Registration()

	// Act by querying the wait capability.
	_, limited := registration.Profile.(acp.WaitLimitedProfile)

	// Assert the expected host policy.
	require.False(t, limited)
}
