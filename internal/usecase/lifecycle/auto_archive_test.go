//go:build !integration

package lifecycle

import (
	"context"
	"errors"
	"math"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
)

// testMemberNode constructs a branch node for auto-archive lifecycle tests.
func testMemberNode(id string) branch.Node {
	gen := branch.Generation{
		ID:      id,
		Epoch:   0,
		Attempt: 0,
		Action:  "",
	}
	return branch.Node{
		Generation: gen,
		Name:       "",
		Parent:     "",
		Owner:      "",
		Local:      "",
		Active:     false,
		Preparing:  false,
	}
}

// startAutoArchive runs the auto-archive loop in a cancellable goroutine and joins it on cleanup.
func startAutoArchive(t *testing.T, svc *Service) (context.CancelFunc, <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		svc.RunAutoArchive(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return cancel, done
}

// TestAutoArchiveCutoffMS checks disabled thresholds, positive cutoffs, and int64 overflow/underflow guards.
func TestAutoArchiveCutoffMS(t *testing.T) {
	t.Parallel()
	// Arrange a fixed timestamp and boundary threshold values.
	now := time.Date(2026, time.January, 15, 12, 0, 0, 0, time.UTC)

	// Act and Assert disabled, normal, and underflow cutoffs behave safely.
	cutoff, ok := autoArchiveCutoffMS(now, 0)
	require.False(t, ok)
	require.Zero(t, cutoff)

	cutoff, ok = autoArchiveCutoffMS(now, -5)
	require.False(t, ok)
	require.Zero(t, cutoff)

	cutoff, ok = autoArchiveCutoffMS(now, 30)
	require.True(t, ok)
	require.Equal(t, now.Add(-30*24*time.Hour).UnixMilli(), cutoff)

	if int64(math.MaxInt) > math.MaxInt64/millisPerDay {
		cutoff, ok = autoArchiveCutoffMS(now, math.MaxInt)
		require.False(t, ok)
		require.Zero(t, cutoff)
	}

	nearMin := time.UnixMilli(math.MinInt64 + millisPerDay - 1)
	cutoff, ok = autoArchiveCutoffMS(nearMin, 1)
	require.False(t, ok)
	require.Zero(t, cutoff)
}

// TestAutoArchiveStartupAndHourlyCadence verifies one initial sweep after startup configuration and hourly recurrence.
func TestAutoArchiveStartupAndHourlyCadence(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a 30-day threshold published before RunAutoArchive starts.
		ctrl := gomock.NewController(t)
		store := NewMockStore(ctrl)
		svc := New(store, NewMockExecution(ctrl), NewMockLive(ctrl), nil, nil, nil, nil)
		svc.ApplyAutoArchiveConfig(30)

		startCutoff := time.Now().Add(-30 * 24 * time.Hour).UnixMilli()
		hourlyCutoff := time.Now().Add(time.Hour).Add(-30 * 24 * time.Hour).UnixMilli()
		gomock.InOrder(
			store.EXPECT().InactiveRootIDs(gomock.Any(), startCutoff).Return(nil, nil),
			store.EXPECT().InactiveRootIDs(gomock.Any(), hourlyCutoff).Return(nil, nil),
		)

		// Act by launching the worker, letting the startup scan settle, then advancing one hour.
		cancel, done := startAutoArchive(t, svc)
		synctest.Wait()
		time.Sleep(time.Hour)
		synctest.Wait()

		// Assert cancellation exits the loop cleanly without extra scans.
		cancel()
		<-done
	})
}

// TestAutoArchiveDisabledAndLiveReload verifies zero disables sweeps and live config reload toggles cadence cleanly.
func TestAutoArchiveDisabledAndLiveReload(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange background auto-archiving starting disabled (0 days).
		ctrl := gomock.NewController(t)
		store := NewMockStore(ctrl)
		svc := New(store, NewMockExecution(ctrl), NewMockLive(ctrl), nil, nil, nil, nil)

		// Act by starting while disabled and advancing two hours.
		cancel, done := startAutoArchive(t, svc)
		synctest.Wait()
		time.Sleep(2 * time.Hour)
		synctest.Wait()

		// Arrange a live reload enabling a 7-day threshold.
		reloadCutoff := time.Now().Add(-7 * 24 * time.Hour).UnixMilli()
		store.EXPECT().InactiveRootIDs(gomock.Any(), reloadCutoff).Return(nil, nil).Times(1)

		// Act by enabling via reload, repeating the unchanged threshold, then disabling again.
		svc.ApplyAutoArchiveConfig(7)
		synctest.Wait()
		svc.ApplyAutoArchiveConfig(7)
		synctest.Wait()
		svc.ApplyAutoArchiveConfig(0)
		synctest.Wait()

		// Assert no further sweeps run after disabling even across subsequent hours.
		time.Sleep(2 * time.Hour)
		synctest.Wait()
		cancel()
		<-done
	})
}

// TestAutoArchiveReloadSupersedesInFlightSweep verifies relaxing the threshold stops admitting under the stale cutoff.
func TestAutoArchiveReloadSupersedesInFlightSweep(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a 7-day sweep paused while releasing candidate 1 so candidate 2 is never admitted after reload.
		ctrl := gomock.NewController(t)
		store := NewMockStore(ctrl)
		execution := NewMockExecution(ctrl)
		live := NewMockLive(ctrl)
		svc := New(store, execution, live, nil, nil, nil, nil)
		svc.ApplyAutoArchiveConfig(7)

		entered, release := make(chan struct{}), make(chan struct{})
		var releaseOnce sync.Once
		initialCutoff := time.Now().Add(-7 * 24 * time.Hour).UnixMilli()
		nextCutoff := time.Now().Add(-30 * 24 * time.Hour).UnixMilli()
		admitted1 := Admission{
			IDs:                 []string{"orch-1"},
			Members:             []branch.Node{testMemberNode("orch-1")},
			ProjectKey:          mo.None[string](),
			DeleteProjectRecord: false,
			Groups:              projectgroup.Filter{},
		}
		gomock.InOrder(
			store.EXPECT().InactiveRootIDs(gomock.Any(), initialCutoff).Return([]string{"orch-1", "orch-2"}, nil),
			store.EXPECT().
				AdmitAutoArchive(gomock.Any(), "orch-1", initialCutoff, gomock.Any()).
				Return(admitted1, true, nil),
			execution.EXPECT().ReleaseTasks(gomock.Any(), admitted1.Members).DoAndReturn(
				func(context.Context, []branch.Node) error {
					close(entered)
					<-release
					return nil
				},
			),
			store.EXPECT().FinalizeArchive(gomock.Any(), admitted1, gomock.Any()).Return([]string{"orch-1"}, nil),
			live.EXPECT().NotifyTasksChanged([]string{"orch-1"}),
			store.EXPECT().InactiveRootIDs(gomock.Any(), nextCutoff).Return(nil, nil),
		)

		// Act by starting, waiting until candidate 1 is releasing, then relaxing to 30 days.
		cancel, done := startAutoArchive(t, svc)
		t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
		<-entered
		svc.ApplyAutoArchiveConfig(30)
		releaseOnce.Do(func() { close(release) })
		synctest.Wait()

		// Assert candidate 1 committed, candidate 2 skipped the stale cutoff, and the 30-day sweep ran immediately.
		cancel()
		<-done
	})
}

// TestAutoArchivePartialFailureContinuesAndNotifiesCommitted verifies one failure does not block other roots.
func TestAutoArchivePartialFailureContinuesAndNotifiesCommitted(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange three candidates: release failure, skipped active root, and clean archival.
		ctrl := gomock.NewController(t)
		store := NewMockStore(ctrl)
		execution := NewMockExecution(ctrl)
		live := NewMockLive(ctrl)
		svc := New(store, execution, live, nil, nil, nil, nil)
		svc.ApplyAutoArchiveConfig(30)

		cutoff := time.Now().Add(-30 * 24 * time.Hour).UnixMilli()
		admittedBad := Admission{
			IDs:                 []string{"orch-bad"},
			Members:             []branch.Node{testMemberNode("orch-bad")},
			ProjectKey:          mo.None[string](),
			DeleteProjectRecord: false,
			Groups:              projectgroup.Filter{},
		}
		admittedOK := Admission{
			IDs:                 []string{"orch-ok"},
			Members:             nil,
			ProjectKey:          mo.None[string](),
			DeleteProjectRecord: false,
			Groups:              projectgroup.Filter{},
		}
		gomock.InOrder(
			store.EXPECT().
				InactiveRootIDs(gomock.Any(), cutoff).
				Return([]string{"orch-bad", "orch-skip", "orch-ok"}, nil),
			store.EXPECT().
				AdmitAutoArchive(gomock.Any(), "orch-bad", cutoff, gomock.Any()).
				Return(admittedBad, true, nil),
			execution.EXPECT().ReleaseTasks(gomock.Any(), admittedBad.Members).Return(errors.New("close failed")),
			store.EXPECT().Abort(gomock.Any(), admittedBad).Return(nil),
			store.EXPECT().
				AdmitAutoArchive(gomock.Any(), "orch-skip", cutoff, gomock.Any()).
				Return(Admission{}, false, nil),
			store.EXPECT().
				AdmitAutoArchive(gomock.Any(), "orch-ok", cutoff, gomock.Any()).
				Return(admittedOK, true, nil),
			execution.EXPECT().ReleaseTasks(gomock.Any(), admittedOK.Members).Return(nil),
			store.EXPECT().FinalizeArchive(gomock.Any(), admittedOK, gomock.Any()).Return([]string{"orch-ok"}, nil),
			live.EXPECT().NotifyTasksChanged([]string{"orch-ok"}),
		)

		// Act by running the startup sweep.
		cancel, done := startAutoArchive(t, svc)
		synctest.Wait()

		// Assert the healthy candidate committed and notified despite the earlier release error.
		cancel()
		<-done
	})
}

// TestAutoArchiveShutdownDrainsInFlightCandidate verifies cancellation drains an admitted root without admitting more.
func TestAutoArchiveShutdownDrainsInFlightCandidate(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a running loop paused inside ReleaseTasks for candidate 1 while candidate 2 waits.
		ctrl := gomock.NewController(t)
		store := NewMockStore(ctrl)
		execution := NewMockExecution(ctrl)
		live := NewMockLive(ctrl)
		svc := New(store, execution, live, nil, nil, nil, nil)
		svc.ApplyAutoArchiveConfig(30)

		entered, release := make(chan struct{}), make(chan struct{})
		var releaseOnce sync.Once
		cutoff := time.Now().Add(-30 * 24 * time.Hour).UnixMilli()
		admitted1 := Admission{
			IDs:                 []string{"orch-1"},
			Members:             []branch.Node{testMemberNode("orch-1")},
			ProjectKey:          mo.None[string](),
			DeleteProjectRecord: false,
			Groups:              projectgroup.Filter{},
		}
		gomock.InOrder(
			store.EXPECT().InactiveRootIDs(gomock.Any(), cutoff).Return([]string{"orch-1", "orch-2"}, nil),
			store.EXPECT().AdmitAutoArchive(gomock.Any(), "orch-1", cutoff, gomock.Any()).Return(admitted1, true, nil),
			execution.EXPECT().ReleaseTasks(gomock.Any(), admitted1.Members).DoAndReturn(
				func(context.Context, []branch.Node) error {
					close(entered)
					<-release
					return nil
				},
			),
			store.EXPECT().FinalizeArchive(gomock.Any(), admitted1, gomock.Any()).Return([]string{"orch-1"}, nil),
			live.EXPECT().NotifyTasksChanged([]string{"orch-1"}),
		)

		// Act by canceling the worker context while candidate 1 is draining.
		cancel, done := startAutoArchive(t, svc)
		t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
		<-entered
		cancel()
		synctest.Wait()

		// Assert the loop blocks until the admitted candidate drains, then exits without admitting orch-2.
		select {
		case <-done:
			t.Fatal("RunAutoArchive returned before admitted candidate finished")
		default:
		}
		releaseOnce.Do(func() { close(release) })
		<-done
	})
}
