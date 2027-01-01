//go:build !integration

package liveworkspace

import (
	"context"
	"io/fs"
	"testing"
	"testing/synctest"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// inventoryFixture drives native admission and observations through a monitor feed.
type inventoryFixture struct {
	svc     *Service
	feed    webmonitor.MonitorFeed
	demand  web.MonitorDemand
	signals chan WatchSignal
	targets chan WatchTarget
	git     *MockGitMetadataResolver
	owners  *MockReviewOwnerResolver
}

func inventorySetup(t *testing.T, kind web.MonitorInterestKind, fail bool) inventoryFixture {
	t.Helper()
	ctrl := gomock.NewController(t)
	watcher, owners, git := NewMockNativeWatcher(
		ctrl,
	), NewMockReviewOwnerResolver(
		ctrl,
	), NewMockGitMetadataResolver(
		ctrl,
	)
	signals, targets := make(chan WatchSignal), make(chan WatchTarget, 8)
	watcher.EXPECT().Signals().Return(signals).AnyTimes()
	watcher.EXPECT().Apply(gomock.Any()).DoAndReturn(func(v WatchTarget) error {
		targets <- v
		if fail {
			return fs.ErrPermission
		}
		return nil
	}).AnyTimes()
	watcher.EXPECT().Release(gomock.Any()).AnyTimes()
	watcher.EXPECT().Close().Return(nil)
	svc := New(watcher, WallClock(), nil, nil, owners, nil, git, nil, nil, nil)
	t.Cleanup(func() { require.NoError(t, svc.Close()) })
	f, err := svc.OpenFeed(t.Context())
	require.NoError(t, err)
	ready, ok := f.TryNext()
	require.True(t, ok)
	v := rowInterest()
	v.Kind, v.WorktreeID, v.Key = kind, "", "search"
	demand := web.MonitorDemand{
		ConnectionID: ready.Monitor.OrEmpty().ConnectionID,
		Revision:     1,
		Visible:      true,
		Interests:    []web.MonitorInterest{v},
	}
	return inventoryFixture{
		svc:     svc,
		feed:    f,
		demand:  demand,
		signals: signals,
		targets: targets,
		git:     git,
		owners:  owners,
	}
}

func inventoryBinding(path string, role WatchInventoryRole) WatchBinding {
	return WatchBinding{
		Path:          path,
		InventoryRole: role,
		Mode:          WatchModeNarrowDir,
		SkipDir:       nil,
		Hint:          func(string) BindingHint { return RecheckHint },
		Expires:       mo.None[time.Time](),
		GrantOwner:    mo.None[GrantOwner](),
	}
}

func inventoryStart(t *testing.T, f inventoryFixture) WatchTarget {
	t.Helper()
	require.NoError(t, f.svc.ReplaceMonitorDemand(t.Context(), f.demand))
	synctest.Wait()
	require.NotEmpty(t, f.targets)
	return <-f.targets
}

func inventorySignal(f inventoryFixture, v WatchTarget, k WatchSignalKind) {
	var err error
	if k == WatchUnavailable || k == WatchLoss {
		err = fs.ErrPermission
	}
	f.signals <- WatchSignal{
		ID:         v.ID,
		Generation: v.Generation,
		Kind:       k,
		Paths:      []string{v.Path},
		Err:        err,
		Unresolved: "",
	}
	synctest.Wait()
}

// TestInventoryTransitions covers first admission during arming, last removal and noisy parent writes.
func TestInventoryTransitions(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange parent and child probes as the inventory appears and disappears.
		f := inventorySetup(t, web.MonitorWorktrees, false)
		parent, child := inventoryBinding(
			"/common",
			WatchInventoryAbsentParent,
		), inventoryBinding(
			"/common/worktrees",
			WatchInventoryOptionalChild,
		)
		f.owners.EXPECT().ResolveWorktreeInventoryRoot(gomock.Any(), gomock.Any()).Return("/root", nil).AnyTimes()
		resolve := func(b WatchBinding) *gomock.Call {
			return f.git.EXPECT().ResolveWorktreeInventoryWatch(gomock.Any(), "/root").Return(b, nil)
		}
		gomock.InOrder(resolve(parent), resolve(child), resolve(parent).Times(4), resolve(child))
		// Act: first checkout appears before the parent is armed.
		first := inventoryStart(t, f)
		inventorySignal(f, first, WatchReady)
		// Assert the child replaces the parent and reaches ready state.
		require.Len(t, f.targets, 1)
		second := <-f.targets
		require.Equal(t, child.Path, second.Path)
		inventorySignal(f, second, WatchReady)
		require.Equal(t, web.MonitorReady, takeCoverageItem(t, f.feed).State)
		// Act: last checkout disappears.
		inventorySignal(f, second, WatchLoss)
		require.Len(t, f.targets, 1)
		third := <-f.targets
		inventorySignal(f, third, WatchReady)
		// Assert: no warning survives normal topology changes.
		item := takeCoverageItem(t, f.feed)
		require.Equal(t, web.MonitorReady, item.State)
		require.True(t, item.Dirty)
		inventorySignal(f, third, WatchChanged)
		time.Sleep(fileQuiet)
		synctest.Wait()
		_, ok := f.feed.TryNext()
		require.False(t, ok)
		// Act: reveal and confirm the parent again after a later repair.
		for _, visible := range []bool{false, true} {
			f.demand.Revision++
			f.demand.Visible = visible
			require.NoError(t, f.svc.ReplaceMonitorDemand(t.Context(), f.demand))
		}
		time.Sleep(fileQuiet)
		synctest.Wait()
		inventorySignal(f, third, WatchUnavailable)
		inventorySignal(f, third, WatchReady)
		// Assert the repaired child is watched again.
		require.Len(t, f.targets, 1)
		require.Equal(t, child.Path, (<-f.targets).Path)
	})
}

// TestInventoryFailure keeps genuine native failures on bounded retry rather than looping.
func TestInventoryFailure(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		kind web.MonitorInterestKind
		sync bool
	}{
		{"child", web.MonitorWorktrees, false},
		{"apply", web.MonitorWorktrees, true},
		{"checkout", web.MonitorCheckout, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				// Arrange a native inventory watch failure.
				f := inventorySetup(t, tc.kind, tc.sync)
				if tc.kind == web.MonitorWorktrees {
					attempts := 2
					if tc.sync {
						attempts++
					}
					f.owners.EXPECT().
						ResolveWorktreeInventoryRoot(gomock.Any(), gomock.Any()).
						Return("/root", nil).
						Times(attempts)
					f.git.EXPECT().
						ResolveWorktreeInventoryWatch(gomock.Any(), "/root").
						Return(inventoryBinding("/child", WatchInventoryOptionalChild), nil).
						Times(attempts)
				} else {
					f.owners.EXPECT().
						ResolveCheckoutIdentityDir(gomock.Any(), gomock.Any()).
						Return("/root", nil).
						Times(2)
					f.git.EXPECT().
						ResolveCheckoutIdentityWatch(gomock.Any(), "/root").
						Return([]WatchBinding{inventoryBinding("/root", WatchInventoryCheckoutDir)}, nil).
						Times(2)
				}
				// Act by attempting coverage.
				v := inventoryStart(t, f)
				if !tc.sync {
					inventorySignal(f, v, WatchUnavailable)
				}
				// Assert the failure is reported and retries back off.
				item := takeCoverageItem(t, f.feed)
				require.Equal(t, reasonCoverage, item.Reason)
				require.Contains(t, item.Message, fs.ErrPermission.Error())
				time.Sleep(time.Second - time.Millisecond)
				synctest.Wait()
				require.Empty(t, f.targets)
				time.Sleep(time.Millisecond)
				synctest.Wait()
				require.Len(t, f.targets, 1)
				require.Equal(t, v, <-f.targets)
				if tc.sync {
					require.Equal(t, reasonCoverage, takeCoverageItem(t, f.feed).Reason)
					time.Sleep(time.Second)
					synctest.Wait()
					require.Empty(t, f.targets, "second retry should back off")
				}
			})
		})
	}
}

// TestCheckoutIdentity distinguishes private HEAD repair from directory disappearance.
func TestCheckoutIdentity(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a private HEAD watch and a checkout directory watch.
		f := inventorySetup(t, web.MonitorCheckout, false)
		dir, head := inventoryBinding(
			"/root",
			WatchInventoryCheckoutDir,
		), inventoryBinding(
			"/private/HEAD",
			WatchInventoryNone,
		)
		head.Mode, head.Hint = WatchModeNarrowFile, nil
		gomock.InOrder(
			f.owners.EXPECT().ResolveCheckoutIdentityDir(gomock.Any(), gomock.Any()).Return(dir.Path, nil),
			f.owners.EXPECT().ResolveCheckoutIdentityDir(gomock.Any(), gomock.Any()).Return("", fs.ErrNotExist),
		)
		f.git.EXPECT().ResolveCheckoutIdentityWatch(gomock.Any(), dir.Path).Return([]WatchBinding{dir, head}, nil)
		root := inventoryStart(t, f)
		file := <-f.targets
		// Act by losing the watched paths.
		inventorySignal(f, root, WatchReady)
		inventorySignal(f, file, WatchReady)
		inventorySignal(f, file, WatchLoss)
		inventorySignal(f, file, WatchReady)
		inventorySignal(f, file, WatchChanged)
		time.Sleep(fileQuiet)
		synctest.Wait()
		// Assert HEAD repair and directory loss produce distinct coverage states.
		require.Equal(t, reasonLoss, takeCoverageItem(t, f.feed).Reason)
		item := takeCoverageItem(t, f.feed)
		require.Equal(t, web.MonitorReady, item.State)
		require.True(t, item.Dirty)
		inventorySignal(f, root, WatchLoss)
		item = takeCoverageItem(t, f.feed)
		require.Equal(t, reasonTarget, item.Reason)
		require.True(t, item.Dirty)
	})
}

// TestInventoryTrailingChange retains a hint arriving while confirmation is in flight.
func TestInventoryTrailingChange(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a pending inventory confirmation.
		f := inventorySetup(t, web.MonitorWorktrees, false)
		parent, child := inventoryBinding(
			"/common",
			WatchInventoryAbsentParent,
		), inventoryBinding(
			"/child",
			WatchInventoryOptionalChild,
		)
		resume := make(chan struct{})
		f.owners.EXPECT().ResolveWorktreeInventoryRoot(gomock.Any(), gomock.Any()).Return("/root", nil).AnyTimes()
		git := f.git.EXPECT()
		gomock.InOrder(
			git.ResolveWorktreeInventoryWatch(gomock.Any(), "/root").Return(parent, nil),
			git.ResolveWorktreeInventoryWatch(gomock.Any(), "/root").
				DoAndReturn(func(context.Context, string) (WatchBinding, error) { <-resume; return parent, nil }),
			git.ResolveWorktreeInventoryWatch(gomock.Any(), "/root").Return(child, nil),
		)
		// Act by signaling a change during confirmation.
		v := inventoryStart(t, f)
		inventorySignal(f, v, WatchReady)
		inventorySignal(f, v, WatchChanged)
		time.Sleep(fileQuiet)
		synctest.Wait()
		close(resume)
		synctest.Wait()
		time.Sleep(fileQuiet)
		synctest.Wait()
		// Assert the child watch is installed.
		require.Len(t, f.targets, 1)
		require.Equal(t, child.Path, (<-f.targets).Path)
	})
}

// TestInventoryLossDuringProbe rejects a child snapshot taken before its deletion.
func TestInventoryLossDuringProbe(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a child inventory probe in flight.
		f := inventorySetup(t, web.MonitorWorktrees, false)
		child := inventoryBinding("/common/worktrees", WatchInventoryOptionalChild)
		parent := inventoryBinding("/common", WatchInventoryAbsentParent)
		resume := make(chan struct{})
		f.owners.EXPECT().ResolveWorktreeInventoryRoot(gomock.Any(), gomock.Any()).Return("/root", nil).AnyTimes()
		git := f.git.EXPECT()
		gomock.InOrder(
			git.ResolveWorktreeInventoryWatch(gomock.Any(), "/root").Return(child, nil),
			git.ResolveWorktreeInventoryWatch(gomock.Any(), "/root").
				DoAndReturn(func(context.Context, string) (WatchBinding, error) { <-resume; return child, nil }),
			git.ResolveWorktreeInventoryWatch(gomock.Any(), "/root").Return(parent, nil),
		)
		v := inventoryStart(t, f)
		inventorySignal(f, v, WatchReady)
		require.Equal(t, web.MonitorReady, takeCoverageItem(t, f.feed).State)
		// Act by removing the child before confirmation.
		inventorySignal(f, v, WatchChanged)
		time.Sleep(fileQuiet)
		synctest.Wait()
		inventorySignal(f, v, WatchLoss)
		close(resume)
		synctest.Wait()
		// Assert the parent watch resumes without a warning.
		_, pending := f.feed.TryNext()
		require.False(t, pending, "a stale snapshot must not turn normal removal into a warning")
		time.Sleep(fileQuiet)
		synctest.Wait()
		require.Len(t, f.targets, 1)
		require.Equal(t, parent.Path, (<-f.targets).Path)
	})
}
