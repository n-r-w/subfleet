//go:build !integration

package live

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestMemoryWake verifies both commit paths coalesce and deduplicate dirty conversations.
func TestMemoryWake(t *testing.T) {
	t.Parallel()
	// Arrange the indexer's single notification channel.
	svc := New()
	wake := svc.MemoryWake()

	// Act by committing twice for a managed chat and once for a delegated session.
	svc.ExecutionCommitted("orch-7")
	svc.CallCommitted("orch-7")
	svc.ExecutionCommitted("sf-8")

	// Assert one wake exposes exactly the pending IDs and draining clears them.
	require.Len(t, wake, 1)
	<-wake
	ids, overflow := svc.DrainDirtyMemory()
	require.ElementsMatch(t, []string{"orch-7", "sf-8"}, ids)
	require.False(t, overflow)
	ids, overflow = svc.DrainDirtyMemory()
	require.Empty(t, ids)
	require.False(t, overflow)

	// Act and assert that new work after draining wakes the same subscriber again.
	svc.CallCommitted("orch-7")
	require.Len(t, wake, 1)
	<-wake
	ids, overflow = svc.DrainDirtyMemory()
	require.Equal(t, []string{"orch-7"}, ids)
	require.False(t, overflow)
}

// TestMemoryWakeOverflow verifies bounded dirty tracking and recovery after a full scan request.
func TestMemoryWakeOverflow(t *testing.T) {
	t.Parallel()
	// Arrange a buffer with exactly the supported number of distinct IDs.
	svc := New()
	wake := svc.MemoryWake()
	const capacity = 4096
	for i := range capacity {
		svc.ExecutionCommitted(strconv.Itoa(i))
	}

	// Act by repeating an existing ID at the capacity boundary.
	svc.CallCommitted("0")
	// Assert duplicate IDs do not trigger overflow.
	require.Len(t, wake, 1)
	<-wake
	ids, overflow := svc.DrainDirtyMemory()
	require.Len(t, ids, capacity)
	require.False(t, overflow)

	// Act by adding new distinct IDs beyond the supported capacity.
	for i := range capacity + 2 {
		svc.ExecutionCommitted(strconv.Itoa(i))
	}
	// Assert the consumer receives a full-scan signal and bounded pending IDs.
	require.Len(t, wake, 1)
	<-wake
	ids, overflow = svc.DrainDirtyMemory()
	require.LessOrEqual(t, len(ids), capacity)
	require.True(t, overflow)

	// Act and assert that draining the overflow restores normal incremental tracking.
	svc.ExecutionCommitted("sf-1")
	require.Len(t, wake, 1)
	<-wake
	ids, overflow = svc.DrainDirtyMemory()
	require.Equal(t, []string{"sf-1"}, ids)
	require.False(t, overflow)
}
