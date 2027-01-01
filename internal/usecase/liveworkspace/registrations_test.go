//go:build !integration

package liveworkspace

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// TestCoverageReconciliation verifies partial frontier retry, loss preservation, and coalescing after recovery.
func TestCoverageReconciliation(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a bounded mock watch scope and keep native delivery under the test clock.
		ctrl := gomock.NewController(t)
		watcher, browser := NewMockNativeWatcher(ctrl), NewMockBrowserOwnerResolver(ctrl)
		targets, signals := make(chan WatchTarget, 2), make(chan WatchSignal)
		watcher.EXPECT().Signals().Return(signals).AnyTimes()
		watcher.EXPECT().Apply(gomock.Any()).DoAndReturn(func(target WatchTarget) error {
			targets <- target
			return nil
		}).Times(4)
		watcher.EXPECT().Release(gomock.Any())
		watcher.EXPECT().Close().Return(nil)
		svc := New(watcher, WallClock(), browser, nil, nil, nil, nil, nil, nil, nil)
		t.Cleanup(func() { require.NoError(t, svc.Close()) })
		f, err := svc.OpenFeed(t.Context())
		require.NoError(t, err)
		ready, ok := f.TryNext()
		require.True(t, ok)
		interest := web.MonitorInterest{
			WorktreePath: "",
			Key:          "search",
			Kind:         web.MonitorSearch,
			TaskID:       "task",
			ProjectKey:   "",
			WorktreeID:   "",
			SessionID:    "",
			Scope:        "",
			Path:         "",
			Token:        "",
		}
		browser.EXPECT().ResolveBrowserWatch(gomock.Any(), interest).Return(WatchBinding{
			InventoryRole: WatchInventoryNone,
			Path:          "/workspace",
			Mode:          WatchModeRecursive,
			SkipDir:       nil,
			Hint:          nil,
			Expires:       mo.None[time.Time](),
			GrantOwner:    mo.None[GrantOwner](),
		}, nil)
		demand := web.MonitorDemand{
			ConnectionID: ready.Monitor.OrEmpty().ConnectionID,
			Revision:     1,
			Visible:      true,
			Interests:    []web.MonitorInterest{interest},
		}
		require.NoError(t, svc.ReplaceMonitorDemand(t.Context(), demand))
		target := <-targets
		failure := fs.ErrPermission
		hint := func(kind WatchSignalKind, generation uint64, paths []string, unresolved string, err error) {
			signals <- WatchSignal{
				ID:         target.ID,
				Generation: generation,
				Kind:       kind,
				Paths:      paths,
				Unresolved: unresolved,
				Err:        err,
			}
			synctest.Wait()
		}

		// Act on a failed child and assert retry retains the native generation at the one-second deadline.
		hint(WatchUnavailable, target.Generation, nil, filepath.Join(target.Path, "child"), failure)
		require.Equal(t, web.MonitorPartial, takeCoverageItem(t, f).State)
		time.Sleep(time.Second - time.Millisecond)
		require.Empty(t, targets)
		time.Sleep(time.Millisecond)
		retry := <-targets
		require.Equal(t, target, retry)

		// Act on loss immediately followed by recovery and assert both outcomes reach the same feed.
		hint(WatchLoss, target.Generation, nil, "", failure)
		hint(WatchReady, target.Generation, nil, "", nil)
		warning := takeCoverageItem(t, f)
		require.Equal(t, "watch_loss", warning.Reason)
		require.Equal(t, failure.Error(), warning.Message)
		resumed := takeCoverageItem(t, f)
		require.Equal(t, web.MonitorReady, resumed.State)
		require.True(t, resumed.Dirty)

		// Act on obsolete and then current hints; assert only the latter produce a trailing dirty update.
		hint(WatchChanged, target.Generation+1, []string{target.Path}, "", nil)
		time.Sleep(fileMaximum)
		_, ok = f.TryNext()
		require.False(t, ok)
		hint(WatchReady, target.Generation, nil, "", nil)
		hint(WatchChanged, target.Generation, []string{target.Path}, "", nil)
		_, ok = f.TryNext()
		require.False(t, ok, "healthy ready must not bypass batching")
		time.Sleep(fileQuiet / 2)
		hint(WatchChanged, target.Generation, []string{target.Path}, "", nil)
		time.Sleep(fileQuiet - time.Millisecond)
		synctest.Wait()
		_, ok = f.TryNext()
		require.False(t, ok)
		time.Sleep(time.Millisecond)
		synctest.Wait()
		require.True(t, takeCoverageItem(t, f).Dirty)

		// Act on a wrapped native error and assert no diagnostics expose the rejected path.
		cause := &fs.PathError{
			Op:   "lstat",
			Path: "/external/excludes/ignore",
			Err:  fs.ErrNotExist,
		}
		hint(WatchUnavailable, target.Generation, nil, "", fmt.Errorf("watch %s: %w", cause.Path, cause))
		item := takeCoverageItem(t, f)
		require.NotContains(t, item.Message, cause.Path)
		require.Contains(t, item.Message, fs.ErrNotExist.Error())

		// Act on both equal and newer visible demand; assert each wakes pending native retry immediately.
		require.NoError(t, svc.ReplaceMonitorDemand(t.Context(), demand))
		require.Equal(t, target, <-targets)
		hint(WatchUnavailable, target.Generation, nil, "", failure)
		demand.Revision++
		require.NoError(t, svc.ReplaceMonitorDemand(t.Context(), demand))
		require.Equal(t, target, <-targets)
	})
}

// takeCoverageItem reads one pending status after the test has synchronized watcher delivery.
func takeCoverageItem(t *testing.T, f webmonitor.MonitorFeed) web.MonitorItem {
	t.Helper()
	event, ok := f.TryNext()
	require.True(t, ok)
	require.Equal(t, web.StreamEventMonitorUpdate, event.Kind)
	return requireSingleItem(t, event.Monitor.OrEmpty().Items)
}

// requireSingleItem verifies the update remains scoped to the one demanded key.
func requireSingleItem(t *testing.T, items []web.MonitorItem) web.MonitorItem {
	t.Helper()
	require.Len(t, items, 1)
	require.Equal(t, "search", items[0].Key)
	return items[0]
}
