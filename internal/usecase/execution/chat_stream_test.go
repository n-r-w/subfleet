//go:build !integration

package execution

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
)

// TestIndependentManagedFlush checks that an unrelated command can reach its pump during a blocked flush.
func TestIndependentManagedFlush(t *testing.T) {
	t.Parallel()
	// Arrange two installed generations and hold the first pump before its writer decision.
	s := New(nil, nil, nil, nil, nil, nil, nil)
	var first, second chatActor
	first.epoch, second.epoch = 1, 1
	first.barriers, second.barriers = make(chan (<-chan error)), make(chan (<-chan error))
	s.managed.handles = map[string]*chatActor{"first": &first, "second": &second}
	flush := func(owner string) <-chan error {
		result := make(chan error, 1)
		go func() {
			result <- s.FlushManagedOutput(t.Context(), delegation.ManagedBinding{
				Owner: owner,
				Epoch: 1,
			})
		}()
		return result
	}
	held := make(chan error)
	done := flush("first")
	first.barriers <- held
	defer close(held)

	// Act by requesting the second flush without releasing the first one.
	other := flush("second")
	ready := make(chan error)
	close(ready)
	select {
	case second.barriers <- ready:
	case <-time.After(time.Second):
		t.Fatal("second pump could not receive its command")
	}
	// Assert the second pump completes independently.
	require.NoError(t, <-other)
	require.Empty(t, done)
}
