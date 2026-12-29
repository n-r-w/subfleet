//go:build !integration

package liveworkspace

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"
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
