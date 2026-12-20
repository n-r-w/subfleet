//go:build !integration

package execution

import (
	"strings"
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

// TestThinkingNormalization verifies streaming and snapshot thinking normalization across chunk boundaries.
func TestThinkingNormalization(t *testing.T) {
	t.Parallel()

	// Arrange chunks with leading/trailing blank lines, multi-chunk newline bursts, and preserved indentation.
	chunks := []string{
		"  \n\n\t",
		"First",
		" line ",
		"end   \r\n",
		"   \n",
		"\n\n",
		"  indented",
		"\nnext\n\n   ",
	}

	// Act by streaming chunks through thinkingStream and normalizing the joined text as a snapshot.
	var stream thinkingStream
	var streamed strings.Builder
	for _, chunk := range chunks {
		streamed.WriteString(stream.push(chunk))
	}
	snapshot := normalizeThinking(strings.Join(chunks, ""))

	// Assert both streaming and snapshot normalization yield identical clean output.
	want := "First line end\n\n  indented\nnext"
	require.Equal(t, want, streamed.String())
	require.Equal(t, want, snapshot)
	require.Empty(t, normalizeThinking("  \n\r\n\t  "))
}
