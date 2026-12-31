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
	fleetStart, outcomesStart := service.FleetCut(), service.OutcomesCut()
	require.NotEmpty(t, fleetStart.BootID)
	require.Equal(t, fleetStart.BootID, outcomesStart.BootID)
	require.NotEqual(t, fleetStart.BootID, New().FleetCut().BootID)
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
	registryCut := service.FleetCut()
	require.EqualValues(t, 2, registryCut.RegistryRev)
	require.Equal(t, fleetStart.FleetRev, registryCut.FleetRev)
	require.Equal(t, outcomesStart, service.OutcomesCut())

	// Act with a fleet-producing task commit.
	service.NotifyTasksChanged([]string{"task-1"})
	// Assert it wakes fleet subscribers without invalidating the workspace snapshot.
	requireClosed(t, fleet)
	require.Equal(t, registryCut.FleetRev+1, service.FleetCut().FleetRev)
	require.Equal(t, outcomesStart.OutcomesRev+1, service.OutcomesCut().OutcomesRev)
	rev, wake = service.WorkspaceState()
	require.Equal(t, secondRev, rev)
	require.Equal(t, secondWake, wake)
	requireOpen(t, wake)
}

// TestRegistryInvalidationKeepsScopedGitHintsSeparate verifies registry and checkout commits cannot mask each other.
func TestRegistryInvalidationKeepsScopedGitHintsSeparate(t *testing.T) {
	t.Parallel()
	// Arrange both kinds of workspace listeners on the same publisher.
	svc := New()
	_, registry := svc.RegistryState()
	_, legacy := svc.WorkspaceState()

	// Act by publishing writes to two checkouts, followed by a registry commit and another Git write.
	svc.NotifyGitChanged("/one")
	requireOpen(t, registry)
	requireClosed(t, legacy)
	svc.NotifyGitChanged("/two")
	svc.NotifyWorkspaceChanged()
	svc.NotifyGitChanged("/one")

	// Assert the registry revision remains visible and the Git batch coalesces independently.
	requireClosed(t, registry)
	requireClosed(t, svc.GitHintWake())
	rev, next := svc.RegistryState()
	require.EqualValues(t, 1, rev)
	requireOpen(t, next)
	roots, overflow := svc.TakeGitHints()
	require.False(t, overflow)
	require.ElementsMatch(t, []string{"/one", "/two"}, roots)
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

// TestQuotaInvalidation checks quota revision advancement and isolation from fleet and workspace signals.
func TestQuotaInvalidation(t *testing.T) {
	t.Parallel()
	// Arrange listeners for quota, fleet, workspace, and registry signals.
	service := New()
	rev, wake := service.QuotaState()
	fleet := service.SubscribeChanges()
	_, workspace := service.WorkspaceState()
	_, registry := service.RegistryState()
	require.Zero(t, rev)
	require.NotNil(t, wake)
	requireOpen(t, wake)

	// Act twice on the quota signal.
	service.NotifyQuotaChanged()
	firstRev, firstWake := service.QuotaState()
	service.NotifyQuotaChanged()
	secondRev, secondWake := service.QuotaState()

	// Assert each notification advances the quota revision and wakes only quota subscribers.
	require.EqualValues(t, 1, firstRev)
	require.EqualValues(t, 2, secondRev)
	requireClosed(t, wake)
	requireClosed(t, firstWake)
	requireOpen(t, secondWake)
	requireOpen(t, fleet)
	requireOpen(t, workspace)
	requireOpen(t, registry)

	// Act with unrelated workspace and task notifications.
	service.NotifyWorkspaceChanged()
	service.NotifyTasksChanged([]string{"task-1"})

	// Assert unrelated signals leave the quota revision and pending wake untouched.
	afterRev, afterWake := service.QuotaState()
	require.Equal(t, secondRev, afterRev)
	require.Equal(t, secondWake, afterWake)
	requireOpen(t, afterWake)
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
