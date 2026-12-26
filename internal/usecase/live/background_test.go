//go:build !integration

package live

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
)

// TestBackgroundProgressInvalidation verifies scoped snapshots and deduplicated wakeups.
func TestBackgroundProgressInvalidation(t *testing.T) {
	t.Parallel()
	// Arrange a task and subscriptions before its first snapshot.
	svc := New()
	const owner = "chat"
	wake := svc.SubscribeChanges()
	history, release := svc.SubscribeHistory(owner)
	t.Cleanup(release)
	working := chat.BackgroundProgress{}

	// Act by publishing an authoritative zero snapshot.
	svc.PublishBackgroundProgress(owner, 2, 1, working)
	// Assert one invalidation and no cross-epoch or cross-attempt read.
	require.Equal(t, mo.Some(working), svc.BackgroundProgress(owner, 2, 1))
	require.True(t, svc.BackgroundProgress(owner, 1, 1).IsNone())
	require.True(t, svc.BackgroundProgress(owner, 2, 2).IsNone())
	requireClosed(t, wake)
	requireClosed(t, history)

	// Act with identical progress and a stale generation's clear.
	wake = svc.SubscribeChanges()
	svc.PublishBackgroundProgress(owner, 2, 1, working)
	svc.ClearBackgroundProgress(owner, 1)
	// Assert neither triggers an invalidation or removes the live state.
	requireOpen(t, wake)
	requireOpen(t, history)
	require.Equal(t, mo.Some(working), svc.BackgroundProgress(owner, 2, 1))

	// Act by clearing the matching scope.
	svc.ClearBackgroundProgress(owner, 2)
	// Assert the snapshot is gone and readers receive another invalidation.
	require.True(t, svc.BackgroundProgress(owner, 2, 1).IsNone())
	requireClosed(t, wake)
}
