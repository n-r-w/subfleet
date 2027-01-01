//go:build !integration

package liveworkspace

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
)

// TestHiddenDemandGrace covers idempotency, hidden replacement, release, and new hidden connections.
func TestHiddenDemandGrace(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a mock watcher which registers a single admitted directory.
		ctrl := gomock.NewController(t)
		watcher, browser := NewMockNativeWatcher(ctrl), NewMockBrowserOwnerResolver(ctrl)
		signals := make(chan WatchSignal)
		watcher.EXPECT().Signals().Return(signals).AnyTimes()
		watcher.EXPECT().Close().Return(nil)
		interest := web.MonitorInterest{
			WorktreePath: "",
			Key:          "listing",
			Kind:         web.MonitorListing,
			TaskID:       "task",
			Scope:        web.MonitorScopeProject,
			ProjectKey:   "",
			WorktreeID:   "",
			SessionID:    "",
			Path:         "",
			Token:        "",
		}
		browser.EXPECT().ResolveBrowserWatch(gomock.Any(), interest).Return(WatchBinding{
			InventoryRole: WatchInventoryNone,
			Path:          "/workspace",
			Mode:          WatchModeNarrowDir,
			SkipDir:       nil,
			Hint:          nil,
			Expires:       mo.None[time.Time](),
			GrantOwner:    mo.None[GrantOwner](),
		}, nil)
		applied, released := make(chan WatchTarget, 1), make(chan string, 1)
		watcher.EXPECT().Apply(gomock.Any()).DoAndReturn(func(target WatchTarget) error {
			applied <- target
			return nil
		})
		watcher.EXPECT().Release(gomock.Any()).Do(func(id string) { released <- id })
		s := New(watcher, WallClock(), browser, nil, nil, nil, nil, nil, nil, nil)
		t.Cleanup(func() { require.NoError(t, s.Close()) })
		ctx := t.Context()
		f, err := s.OpenFeed(ctx)
		require.NoError(t, err)
		defer f.Close()
		ready, ok := f.TryNext()
		require.True(t, ok)
		require.Equal(t, web.StreamEventMonitorReady, ready.Kind)
		demand := web.MonitorDemand{
			ConnectionID: ready.Monitor.OrEmpty().ConnectionID,
			Revision:     1,
			Visible:      true,
			Interests:    []web.MonitorInterest{interest},
		}

		// Act by accepting and repeating visible demand, then try changing the same revision.
		require.NoError(t, s.ReplaceMonitorDemand(ctx, demand))
		target := <-applied
		require.NoError(t, s.ReplaceMonitorDemand(ctx, demand))
		demand.Visible = false
		require.ErrorIs(t, s.ReplaceMonitorDemand(ctx, demand), web.ErrMonitorRevisionConflict)
		demand.Revision++
		require.NoError(t, s.ReplaceMonitorDemand(ctx, demand))

		// Assert hidden replacement cannot restart the grace period.
		time.Sleep(59 * time.Second)
		demand.Revision++
		require.NoError(t, s.ReplaceMonitorDemand(ctx, demand))
		synctest.Wait()
		require.Empty(t, released)
		time.Sleep(time.Second)
		synctest.Wait()
		require.Equal(t, target.ID, <-released)

		// Act on a newly connected hidden page, which must not acquire fresh coverage.
		other, err := s.OpenFeed(ctx)
		require.NoError(t, err)
		defer other.Close()
		opening, ok := other.TryNext()
		require.True(t, ok)
		demand.ConnectionID = opening.Monitor.OrEmpty().ConnectionID
		demand.Revision = 1
		require.NoError(t, s.ReplaceMonitorDemand(ctx, demand))
		synctest.Wait()
		require.Empty(t, applied)
	})
}

// TestHiddenCheckoutRemoval delivers keyed grant invalidation after its native watch is released.
func TestHiddenCheckoutRemoval(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a linked token with a native watch and cache-only metadata available after grace.
		ctrl := gomock.NewController(t)
		watcher, grants, removals := NewMockNativeWatcher(
			ctrl,
		), NewMockFileGrantResolver(
			ctrl,
		), NewMockRemovalSource(
			ctrl,
		)
		watcher.EXPECT().Signals().Return(make(chan WatchSignal)).AnyTimes()
		watcher.EXPECT().Apply(gomock.Any()).Return(nil)
		watcher.EXPECT().Release(gomock.Any())
		watcher.EXPECT().Close().Return(nil)
		removals.EXPECT().RemovalWake().Return(nil)
		owner := mo.Some(GrantOwner{
			ProjectKey: "project",
			WorktreeID: "checkout",
		})
		deadline := time.Now().Add(time.Hour)
		grants.EXPECT().ResolveGrantWatch(gomock.Any(), "grant").Return(WatchBinding{
			InventoryRole: WatchInventoryNone,
			Path:          "/workspace/file",
			Mode:          WatchModeNarrowFile,
			SkipDir:       nil,
			Hint:          nil,
			Expires:       mo.Some(deadline),
			GrantOwner:    owner,
		}, nil)
		grants.EXPECT().LookupGrantLease("grant").Return(GrantLease{
			Expires: deadline,
			Owner:   owner,
		}, true)
		svc := New(watcher, WallClock(), nil, grants, nil, nil, nil, nil, removals, nil)
		t.Cleanup(func() { require.NoError(t, svc.Close()) })
		feed, err := svc.OpenFeed(t.Context())
		require.NoError(t, err)
		ready, ok := feed.TryNext()
		require.True(t, ok)
		demand := web.MonitorDemand{
			ConnectionID: ready.Monitor.OrEmpty().ConnectionID,
			Revision:     1,
			Visible:      true,
			Interests: []web.MonitorInterest{{
				WorktreePath: "",
				Key:          "file", Kind: web.MonitorFile, ProjectKey: "", WorktreeID: "", TaskID: "", SessionID: "",
				Scope: "", Path: "", Token: "grant",
			}},
		}
		require.NoError(t, svc.ReplaceMonitorDemand(t.Context(), demand))
		synctest.Wait()

		// Act by waiting out hidden grace, then delivering a committed checkout removal.
		demand.Visible, demand.Revision = false, 2
		require.NoError(t, svc.ReplaceMonitorDemand(t.Context(), demand))
		time.Sleep(hiddenGrace)
		synctest.Wait()
		removals.EXPECT().TakeRemovals().Return([]web.MonitorRemoved{{
			Kind: web.MonitorRemovedCheckout, ProjectKey: "project", WorktreeID: "checkout", TaskID: "", SessionID: "",
		}}, false)
		svc.acceptRemovals()

		// Assert the keyed invalidation remains deliverable independently of checkout removal notification.
		removed, ok := feed.TryNext()
		require.True(t, ok)
		require.Equal(t, web.StreamEventMonitorRemoved, removed.Kind)
		invalid, ok := feed.TryNext()
		require.True(t, ok)
		require.Equal(t, web.StreamEventMonitorUpdate, invalid.Kind)
		items := invalid.Monitor.OrEmpty().Items
		require.Len(t, items, 1)
		require.Equal(t, "file", items[0].Key)
		require.Equal(t, "grant_invalid", items[0].Reason)
	})
}

// TestCloseJoinsGrantExpiryCheck ensures shutdown waits for grant resolution even after cancellation.
func TestCloseJoinsGrantExpiryCheck(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a grant whose expiration triggers a blocking resolver read.
		ctrl := gomock.NewController(t)
		watcher, grants := NewMockNativeWatcher(ctrl), NewMockFileGrantResolver(ctrl)
		watcher.EXPECT().Signals().Return(make(chan WatchSignal)).AnyTimes()
		watcher.EXPECT().Apply(gomock.Any()).Return(nil)
		watcher.EXPECT().Release(gomock.Any())
		watcher.EXPECT().Close().Return(nil)
		grants.EXPECT().ResolveGrantWatch(gomock.Any(), "grant").Return(WatchBinding{
			InventoryRole: WatchInventoryNone,
			Path:          "/workspace/file",
			Mode:          WatchModeNarrowFile,
			SkipDir:       nil,
			Hint:          nil,
			Expires:       mo.Some(time.Now().Add(time.Second)),
			GrantOwner:    mo.None[GrantOwner](),
		}, nil)
		inExpiry, allowReturn := make(chan struct{}), make(chan struct{})
		release := sync.OnceFunc(func() { close(allowReturn) })
		defer release()
		grants.EXPECT().ResolveGrantWatch(gomock.Any(), "grant").DoAndReturn(func(ctx context.Context, _ string) (
			WatchBinding, error,
		) {
			close(inExpiry)
			<-allowReturn
			return WatchBinding{}, ctx.Err()
		})
		svc := New(watcher, WallClock(), nil, grants, nil, nil, nil, nil, nil, nil)
		f, err := svc.OpenFeed(t.Context())
		require.NoError(t, err)
		ready, ok := f.TryNext()
		require.True(t, ok)
		require.NoError(t, svc.ReplaceMonitorDemand(t.Context(), web.MonitorDemand{
			ConnectionID: ready.Monitor.OrEmpty().ConnectionID,
			Revision:     1,
			Visible:      true,
			Interests: []web.MonitorInterest{{
				WorktreePath: "",
				Key:          "file", Kind: web.MonitorFile, ProjectKey: "", WorktreeID: "", TaskID: "", SessionID: "",
				Scope: "", Path: "", Token: "grant",
			}},
		}))

		// Act by shutting down while the expired grant is still resolving.
		<-inExpiry
		closed := make(chan error, 1)
		go func() { closed <- svc.Close() }()
		synctest.Wait()

		// Assert shutdown does not allow downstream storage to close while resolution is in flight.
		require.Empty(t, closed)
		release()
		require.NoError(t, <-closed)
	})
}
