//go:build !integration

package codex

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
	driver := New("test")

	// Act by querying the wait capability.
	limit := driver.ManagedWaitLimit(executionuc.PreparedLaunch{})

	// Assert the expected host policy.
	require.Equal(t, mo.Some(3540*time.Second), limit)
}
