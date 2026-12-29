//go:build !integration

package fswatch

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/usecase/liveworkspace"
)

// TestInboxCoalescesAndRecovers verifies bounded admission, flag coalescing and independent loss delivery.
func TestInboxCoalescesAndRecovers(t *testing.T) {
	t.Parallel()
	// Arrange a sleeping owner with a queue filled to its distinct-path limit.
	wake := make(chan struct{}, 1)
	q := newInbox[int, uint32](wake)
	for path := range pathLimit {
		q.push(path, 1, nil)
	}

	// Act and assert: a duplicate merges flags without requiring admission or another wake slot.
	q.push(5, 2, nil)
	paths, err := q.take()
	require.NoError(t, err)
	require.Len(t, paths, pathLimit)
	require.Equal(t, uint32(3), paths[5])
	require.Len(t, wake, 1)

	// Act and assert: one more distinct path collapses the batch into a loss and a later batch still works.
	for path := range pathLimit + 1 {
		q.push(path, 1, nil)
	}
	paths, err = q.take()
	require.ErrorIs(t, err, errPressure)
	require.Empty(t, paths)
	q.push(1, 4, nil)
	paths, err = q.take()
	require.NoError(t, err)
	require.Equal(t, map[int]uint32{1: 4}, paths)
}

// TestDeliveryKeepsCoverageAndLoss checks that a blocked subscriber can recover before receiving changed hints.
func TestDeliveryKeepsCoverageAndLoss(t *testing.T) {
	t.Parallel()
	// Arrange an undelivered coverage result, loss and changed path.
	q := delivery{}
	target := liveworkspace.WatchTarget{
		ID:         "interest",
		Generation: 9,
		Mode:       liveworkspace.WatchModeRecursive,
		Path:       "/root",
		SkipDir:    nil,
	}
	q.put(liveworkspace.WatchSignal{
		ID:         target.ID,
		Generation: target.Generation,
		Kind:       liveworkspace.WatchUnavailable,
		Paths:      nil,
		Unresolved: target.Path,
		Err:        errCapacity,
	})
	q.put(liveworkspace.WatchSignal{
		ID:         target.ID,
		Generation: target.Generation,
		Kind:       liveworkspace.WatchLoss,
		Paths:      nil,
		Unresolved: "",
		Err:        errPressure,
	})
	require.True(t, q.add("/root/file"))

	// Act: registration recovers before the subscriber accepts the pending notifications.
	q.put(liveworkspace.WatchSignal{
		ID:         target.ID,
		Generation: target.Generation,
		Kind:       liveworkspace.WatchReady,
		Paths:      nil,
		Unresolved: "",
		Err:        nil,
	})

	// Assert loss survives, Ready supersedes the older outcome, and the changed path preserves its fence.
	signal, ok := q.next(target)
	require.True(t, ok)
	require.Equal(t, liveworkspace.WatchLoss, signal.Kind)
	require.ErrorIs(t, signal.Err, errPressure)
	q.sent(signal.Kind)
	signal, ok = q.next(target)
	require.True(t, ok)
	require.Equal(t, liveworkspace.WatchReady, signal.Kind)
	q.sent(signal.Kind)
	signal, ok = q.next(target)
	require.True(t, ok)
	require.Equal(t, liveworkspace.WatchChanged, signal.Kind)
	require.Equal(t, target.Generation, signal.Generation)
	require.Equal(t, []string{"/root/file"}, signal.Paths)
}
