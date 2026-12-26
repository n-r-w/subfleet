//go:build !integration

package live

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestWorkspaceInvalidation checks revisions and both directions of isolation from fleet change signals.
func TestWorkspaceInvalidation(t *testing.T) {
	t.Parallel()
	// Arrange listeners for both change signals.
	service := New()
	rev, wake := service.WorkspaceState()
	fleet := service.SubscribeChanges()
	require.Zero(t, rev)
	require.NotNil(t, wake)

	// Act twice on the workspace signal.
	service.NotifyWorkspaceChanged()
	firstRev, firstWake := service.WorkspaceState()
	service.NotifyWorkspaceChanged()
	secondRev, secondWake := service.WorkspaceState()
	// Assert each notification advances the revision and wakes only workspace subscribers.
	require.EqualValues(t, 1, firstRev)
	require.EqualValues(t, 2, secondRev)
	requireClosed(t, wake)
	requireClosed(t, firstWake)
	requireOpen(t, secondWake)
	requireOpen(t, fleet)

	// Act with a fleet-producing task commit.
	service.NotifyTasksChanged([]string{"task-1"})
	// Assert it wakes fleet subscribers without invalidating the workspace snapshot.
	requireClosed(t, fleet)
	rev, wake = service.WorkspaceState()
	require.Equal(t, secondRev, rev)
	require.Equal(t, secondWake, wake)
	requireOpen(t, wake)
}

// TestWorkStageInvalidation wakes fleet watchers but not workspace or per-session history watchers.
func TestWorkStageInvalidation(t *testing.T) {
	t.Parallel()
	// Arrange subscribers to each observation channel.
	service := New()
	fleet := service.SubscribeChanges()
	_, workspace := service.WorkspaceState()
	history, release := service.SubscribeHistory("task")
	t.Cleanup(release)

	// Act on a committed work-stage write.
	service.NotifyWorkStagesChanged()

	// Assert only the pending fleet wake fires and its replacement remains open.
	requireClosed(t, fleet)
	requireOpen(t, service.SubscribeChanges())
	requireOpen(t, workspace)
	requireOpen(t, history)
}

// requireClosed checks for a broadcast without waiting on timers.
func requireClosed(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	default:
		t.Fatal("signal is still open")
	}
}

// requireOpen checks that a current notification channel has not been closed.
func requireOpen(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
		t.Fatal("signal was closed")
	default:
	}
}
