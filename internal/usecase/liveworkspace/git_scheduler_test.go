//go:build !integration

package liveworkspace

import (
	"cmp"
	"context"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/controller/web"
)

// TestGitSchedulerSharing verifies two independent roots can proceed while equivalent projections share one read.
func TestGitSchedulerSharing(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange two checkout slots and explicit completion signals.
		s := newGitScheduler()
		ctx := t.Context()
		a, b := gitJobKey{
			root:       "a",
			projection: "changes",
		}, gitJobKey{
			root:       "b",
			projection: "changes",
		}
		aDiff := gitJobKey{
			root:       "a",
			projection: "diff",
		}
		c := gitJobKey{
			root:       "c",
			projection: "changes",
		}
		started := make(chan gitJobKey, 4)
		allowA, allowB := make(chan struct{}), make(chan struct{})
		read := func(key gitJobKey, allow <-chan struct{}) func(context.Context) (any, error) {
			return func(ctx context.Context) (any, error) {
				started <- key
				select {
				case <-allow:
					return key, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
		}
		results := make(chan any, 5)
		run := func(key gitJobKey, hold <-chan struct{}) {
			go func() {
				value, err := s.run(ctx, key, read(key, hold))
				if err != nil {
					results <- err
					return
				}
				results <- value
			}()
		}

		// Act by holding two checkout jobs while adding a duplicate and two distinct queued jobs.
		run(a, allowA)
		require.Equal(t, a, <-started)
		run(b, allowB)
		require.Equal(t, b, <-started)
		run(a, allowA)
		run(aDiff, allowA)
		run(c, allowB)
		synctest.Wait()
		// Assert no third job starts, and a completed independent root lets the next eligible root run.
		require.Empty(t, started)
		close(allowB)
		require.Equal(t, c, <-started)
		close(allowA)
		require.Equal(t, aDiff, <-started)
		var all []any
		for range 5 {
			all = append(all, <-results)
		}
		require.ElementsMatch(t, []any{a, a, aDiff, b, c}, all)
		s.close()
	})
}

// TestGitSchedulerDirtyRead keeps existing listeners and coalesces queued follow-up reads across dirty batches.
func TestGitSchedulerDirtyRead(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a read that stays active until the test releases it.
		s := newGitScheduler()
		defer s.close()
		key := gitJobKey{
			root:       "root",
			projection: "status",
		}
		started := make(chan struct{})
		release := make(chan struct{})
		results := make(chan any, 3)
		go func() {
			value, err := s.run(t.Context(), key, func(ctx context.Context) (any, error) {
				close(started)
				select {
				case <-release:
					return "first", nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			})
			results <- cmp.Or[any](err, value)
		}()
		<-started
		calls := make(chan struct{}, 2)
		follow := func(ctx context.Context) (any, error) {
			calls <- struct{}{}
			return "fresh", ctx.Err()
		}
		request := func() {
			go func() {
				value, err := s.run(t.Context(), key, follow)
				results <- cmp.Or[any](err, value)
			}()
		}

		// Act on two batches while the same-root read is still in flight.
		s.dirty(key.root)
		request()
		synctest.Wait()
		s.dirty(key.root)
		request()
		synctest.Wait()
		close(release)

		// Assert the original response succeeds and both later callers share one new read.
		require.ElementsMatch(t, []any{"first", "fresh", "fresh"}, []any{<-results, <-results, <-results})
		require.Len(t, calls, 1)
	})
}

// TestGitSchedulerDisconnect cancels retired work when the final HTTP listener disconnects.
func TestGitSchedulerDisconnect(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a read waiting on its own job context.
		s := newGitScheduler()
		defer s.close()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		started, ended := make(chan struct{}), make(chan struct{})
		key := gitJobKey{
			root:       "root",
			projection: "status",
		}
		go func() {
			_, _ = s.run(ctx, key, func(ctx context.Context) (any, error) {
				close(started)
				<-ctx.Done()
				close(ended)
				return nil, ctx.Err()
			})
		}()
		<-started

		// Act by dirtying the root, then disconnecting.
		s.dirty(key.root)
		synctest.Wait()
		// Assert dirtiness alone does not cancel the reader.
		select {
		case <-ended:
			t.Fatal("dirty batch canceled the reader")
		default:
		}
		cancel()
		<-ended
	})
}

// TestGitSchedulerOwnerRemoval cancels only the obsolete selector, even after its active read was detached.
func TestGitSchedulerOwnerRemoval(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a read on one linked checkout and a different selector using the same physical root.
		s := newGitScheduler()
		defer s.close()
		owner, peer := rowInterest(), rowInterest()
		peer.ProjectKey = "peer-project"
		started := make(chan struct{})
		removedErr, peerErr := make(chan error, 1), make(chan error, 1)
		go func() {
			_, err := s.runOwned(t.Context(), gitJobKey{
				root:       "root",
				projection: "removed",
			}, owner,
				func(ctx context.Context) (any, error) {
					close(started)
					<-ctx.Done()
					return nil, ctx.Err()
				})
			removedErr <- err
		}()
		<-started
		s.dirty("root")
		go func() {
			_, err := s.runOwned(t.Context(), gitJobKey{
				root:       "root",
				projection: "peer",
			}, peer,
				func(context.Context) (any, error) { return "peer", nil })
			peerErr <- err
		}()
		synctest.Wait()

		// Act on the committed owner removal; assert that only the obsolete request is canceled.
		s.cancelRemoved([]web.MonitorRemoved{{
			Kind: web.MonitorRemovedCheckout, ProjectKey: owner.ProjectKey, WorktreeID: owner.WorktreeID,
			TaskID: "", SessionID: "",
		}})
		require.ErrorIs(t, <-removedErr, context.Canceled)
		require.NoError(t, <-peerErr)
	})
}
