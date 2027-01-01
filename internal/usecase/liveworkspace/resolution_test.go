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
	"github.com/n-r-w/subfleet/internal/domain/review"
)

// TestResolutionRetries authorizes again after an absent checkout and a failed metadata reload.
func TestResolutionRetries(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange recoverable failures at initial owner resolution and then at metadata refresh.
		ctrl := gomock.NewController(t)
		watcher, rows, git := NewMockNativeWatcher(
			ctrl,
		), NewMockCheckoutRowResolver(
			ctrl,
		), NewMockGitMetadataResolver(
			ctrl,
		)
		targets, signals := make(chan WatchTarget, 3), make(chan WatchSignal)
		watcher.EXPECT().Signals().Return(signals).AnyTimes()
		watcher.EXPECT().Apply(gomock.Any()).DoAndReturn(func(target WatchTarget) error {
			targets <- target
			return nil
		}).Times(2)
		watcher.EXPECT().Release(gomock.Any()).Times(2)
		watcher.EXPECT().Close().Return(nil)
		selector := rowInterest()
		gomock.InOrder(
			rows.EXPECT().ResolveCheckoutWatch(gomock.Any(), selector).Return("", fs.ErrNotExist),
			rows.EXPECT().ResolveCheckoutWatch(gomock.Any(), selector).Return("/checkout", nil).Times(3),
		)
		binding := WatchBinding{
			InventoryRole: WatchInventoryNone,
			Path:          "/checkout",
			Mode:          WatchModeRecursive,
			SkipDir:       nil,
			Hint:          func(string) BindingHint { return RecheckHint },
			Expires:       mo.None[time.Time](),
			GrantOwner:    mo.None[GrantOwner](),
		}
		gomock.InOrder(
			git.EXPECT().ResolveGitWatch(gomock.Any(), "/checkout").Return([]WatchBinding{binding}, nil),
			git.EXPECT().ResolveGitWatch(gomock.Any(), "/checkout").Return(nil, fs.ErrNotExist),
			git.EXPECT().ResolveGitWatch(gomock.Any(), "/checkout").Return([]WatchBinding{binding}, nil),
		)
		s := New(watcher, WallClock(), nil, nil, nil, rows, git, nil, nil, nil)
		t.Cleanup(func() { require.NoError(t, s.Close()) })
		f, err := s.OpenFeed(t.Context())
		require.NoError(t, err)
		ready, ok := f.TryNext()
		require.True(t, ok)
		require.NoError(t, s.ReplaceMonitorDemand(t.Context(), web.MonitorDemand{
			ConnectionID: ready.Monitor.OrEmpty().ConnectionID,
			Revision:     1,
			Visible:      true,
			Interests:    []web.MonitorInterest{selector},
		}))

		// Act up to each retry boundary; assert no second PUT is needed for either recovery.
		synctest.Wait()
		time.Sleep(time.Second - time.Millisecond)
		require.Empty(t, targets)
		time.Sleep(time.Millisecond)
		synctest.Wait()
		require.Len(t, targets, 1, "missing initial checkout must be retried")
		first := <-targets
		signals <- WatchSignal{
			ID:         first.ID,
			Generation: first.Generation,
			Kind:       WatchReady,
			Paths:      nil,
			Unresolved: "",
			Err:        nil,
		}
		signals <- WatchSignal{
			ID:         first.ID,
			Generation: first.Generation,
			Kind:       WatchChanged,
			Paths:      []string{"/checkout/control"},
			Unresolved: "",
			Err:        nil,
		}
		time.Sleep(gitQuiet + time.Second - time.Millisecond)
		synctest.Wait()
		require.Empty(t, targets)
		time.Sleep(time.Millisecond)
		synctest.Wait()
		require.Len(t, targets, 1, "failed metadata refresh must be retried")
	})
}

// TestNotRepositoryDoesNotRetry treats non-Git directories as terminal instead of looping retries.
func TestNotRepositoryDoesNotRetry(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a task review interest whose working directory is not a Git repository.
		ctrl := gomock.NewController(t)
		watcher, reviews := NewMockNativeWatcher(ctrl), NewMockReviewOwnerResolver(ctrl)
		signals := make(chan WatchSignal)
		watcher.EXPECT().Signals().Return(signals).AnyTimes()
		watcher.EXPECT().Close().Return(nil)
		selector := web.MonitorInterest{
			WorktreePath: "/linked",
			Key:          "task-git",
			Kind:         web.MonitorGit,
			ProjectKey:   "",
			WorktreeID:   "",
			TaskID:       "task-1",
			SessionID:    "",
			Scope:        "",
			Path:         "",
			Token:        "",
		}
		reviews.EXPECT().ResolveReviewWatch(gomock.Any(), ReviewOwner{
			WorktreePath: mo.Some("/linked"),
			TaskID:       selector.TaskID,
			SessionID:    mo.None[string](),
			ProjectKey:   mo.None[string](),
			WorktreeID:   mo.None[string](),
		}).Return("", review.ErrNotRepository).Times(1)
		s := New(watcher, WallClock(), nil, nil, reviews, nil, nil, nil, nil, nil)
		t.Cleanup(func() { require.NoError(t, s.Close()) })
		f, err := s.OpenFeed(t.Context())
		require.NoError(t, err)
		ready, ok := f.TryNext()
		require.True(t, ok)

		// Act by registering the interest and advancing well past several retry intervals.
		require.NoError(t, s.ReplaceMonitorDemand(t.Context(), web.MonitorDemand{
			ConnectionID: ready.Monitor.OrEmpty().ConnectionID,
			Revision:     1,
			Visible:      true,
			Interests:    []web.MonitorInterest{selector},
		}))
		synctest.Wait()
		first, ok := f.TryNext()
		require.True(t, ok)
		require.Equal(t, web.MonitorUnavailable, first.Monitor.OrEmpty().Items[0].State)
		time.Sleep(2 * time.Minute)
		synctest.Wait()

		// Assert no retry timer fired and no further dirty update was emitted.
		_, extra := f.TryNext()
		require.False(t, extra)
	})
}

// TestGitResolutionSharesMetadata proves independently authorized scopes share the scheduler's physical slot.
func TestGitResolutionSharesMetadata(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange two owners resolving the same checkout while another Git read occupies the other slot.
		ctrl := gomock.NewController(t)
		watcher, rows, git := NewMockNativeWatcher(
			ctrl,
		), NewMockCheckoutRowResolver(
			ctrl,
		), NewMockGitMetadataResolver(
			ctrl,
		)
		watcher.EXPECT().Signals().Return(make(chan WatchSignal)).AnyTimes()
		watcher.EXPECT().Close().Return(nil)
		first, second := rowInterest(), rowInterest()
		second.ProjectKey = "another-project"
		rows.EXPECT().ResolveCheckoutWatch(gomock.Any(), first).Return("/checkout", nil)
		rows.EXPECT().ResolveCheckoutWatch(gomock.Any(), second).Return("/checkout", nil)
		entered, release := make(chan struct{}, 2), make(chan struct{})
		git.EXPECT().ResolveGitWatch(gomock.Any(), "/checkout").DoAndReturn(func(ctx context.Context, _ string) (
			[]WatchBinding, error,
		) {
			entered <- struct{}{}
			select {
			case <-release:
				return nil, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}).MinTimes(1).MaxTimes(2)
		s := New(watcher, WallClock(), nil, nil, nil, rows, git, nil, nil, nil)
		t.Cleanup(func() { require.NoError(t, s.Close()) })
		busy, unblock, finished := make(chan struct{}), make(chan struct{}), make(chan error, 1)
		go func() {
			_, err := s.scheduler.run(t.Context(), gitJobKey{
				root:       "/peer",
				projection: "status",
			},
				func(ctx context.Context) (any, error) {
					close(busy)
					select {
					case <-unblock:
						return "peer", nil
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				})
			finished <- err
		}()
		<-busy
		// Act by resolving both owners while the peer checkout occupies the second slot.
		results := make(chan error, 2)
		for _, v := range []web.MonitorInterest{first, second} {
			go func() { _, err := s.resolve(t.Context(), v); results <- err }()
		}
		synctest.Wait()

		// Assert only the first metadata read starts while both slots are occupied.
		require.Len(t, entered, 1)

		// Act by releasing the peer slot and letting both owners finish.
		close(unblock)
		require.NoError(t, <-finished)
		synctest.Wait()
		close(release)

		// Assert both resolutions share the same metadata read.
		require.NoError(t, <-results)
		require.NoError(t, <-results)
		require.Len(t, entered, 1)
	})
}

// rowInterest selects the registered checkout used by the resolution scenarios.
func rowInterest() web.MonitorInterest {
	return web.MonitorInterest{
		WorktreePath: "",
		Key:          "row",
		Kind:         web.MonitorRow,
		TaskID:       "",
		ProjectKey:   "project",
		WorktreeID:   "checkout",
		SessionID:    "",
		Scope:        "",
		Path:         "",
		Token:        "",
	}
}
