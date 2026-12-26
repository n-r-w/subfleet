//go:build !integration

package pi

import (
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestManagedWaitLimit reports the safe managed bridge ceiling.
func TestManagedWaitLimit(t *testing.T) {
	t.Parallel()
	// Arrange the production adapter.
	driver := New()

	// Act by querying the wait capability.
	prepared := executionuc.PreparedLaunch{}
	limit := driver.ManagedWaitLimit(prepared)
	automatic := driver.AutomaticManagedDelivery(prepared)

	// Assert the expected host policy.
	require.Equal(t, mo.Some(3540*time.Second), limit)
	require.True(t, automatic)
}
