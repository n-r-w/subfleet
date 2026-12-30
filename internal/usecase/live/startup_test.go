//go:build !integration

package live

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
)

// TestStartupStatusInvalidation verifies epoch-scoped startup status reads and deduplicated wakeups.
func TestStartupStatusInvalidation(t *testing.T) {
	t.Parallel()

	// Arrange a task and subscriptions before publishing startup status.
	svc := New()
	const owner = "chat"
	const retrying = "Retrying startup (2/4 in 2s) · model catalog unavailable: TLS handshake timeout"
	wake := svc.SubscribeChanges()
	history, release := svc.SubscribeHistory(owner)
	t.Cleanup(release)

	// Act by publishing startup status for epoch 2.
	svc.PublishStartupStatus(owner, 2, retrying)

	// Assert one invalidation and strict epoch scoping.
	require.Equal(t, mo.Some(retrying), svc.StartupStatus(owner, 2))
	require.True(t, svc.StartupStatus(owner, 1).IsNone())
	requireClosed(t, wake)
	requireClosed(t, history)

	// Act with identical status, a stale epoch write, and a stale epoch clear.
	wake = svc.SubscribeChanges()
	svc.PublishStartupStatus(owner, 2, retrying)
	svc.PublishStartupStatus(owner, 1, "stale")
	svc.ClearStartupStatus(owner, 1)

	// Assert none of those trigger an invalidation or overwrite epoch 2.
	requireOpen(t, wake)
	require.Equal(t, mo.Some(retrying), svc.StartupStatus(owner, 2))

	// Act by publishing a blank status on the matching epoch.
	svc.PublishStartupStatus(owner, 2, "   ")

	// Assert blank status clears the snapshot and wakes subscribers.
	require.True(t, svc.StartupStatus(owner, 2).IsNone())
	requireClosed(t, wake)

	// Act by publishing again and clearing explicitly.
	wake = svc.SubscribeChanges()
	svc.PublishStartupStatus(owner, 2, retrying)
	requireClosed(t, wake)
	wake = svc.SubscribeChanges()
	svc.ClearStartupStatus(owner, 2)

	// Assert the status is removed and subscribers wake.
	require.True(t, svc.StartupStatus(owner, 2).IsNone())
	requireClosed(t, wake)
}
