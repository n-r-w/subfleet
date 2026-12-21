//go:build !integration

package execution

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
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

// TestActorThinkingNormalization verifies that subagent output and batch commits normalize thinking text
// and drop whitespace-only thinking records while preserving observation cursors.
func TestActorThinkingNormalization(t *testing.T) {
	t.Parallel()

	// Arrange a running actor whose repository records all committed updates.
	a, repo, _ := newFaultActor(t, delegation.View{})
	a.view.Status = execution.Running
	var commits [][]TurnUpdate
	repo.EXPECT().
		CommitTurn(gomock.Any(), gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, first TurnUpdate, rest ...TurnUpdate) (int64, error) {
			batch := append([]TurnUpdate{first}, rest...)
			commits = append(commits, batch)
			return int64(len(commits)), nil
		}).
		AnyTimes()

	thinkingProgress := func(text string) execution.Progress {
		return execution.Progress{
			Kind:       execution.Thinking,
			Text:       text,
			Tool:       "",
			ToolServer: "",
			ToolOutput: "",
			ToolID:     "",
			Subject:    "",
			Args:       nil,
			Failed:     false,
		}
	}
	textProgress := func(text string) execution.Progress {
		return execution.Progress{
			Kind:       execution.Text,
			Text:       text,
			Tool:       "",
			ToolServer: "",
			ToolOutput: "",
			ToolID:     "",
			Subject:    "",
			Args:       nil,
			Failed:     false,
		}
	}

	// Act via recordOutput with padded thinking, whitespace-only thinking without cursor, and whitespace-only with cursor.
	require.NoError(
		t,
		a.recordOutput(t.Context(), NewOutputEvent(a.epoch, thinkingProgress("\n\nstep 1  \r\n\n\nstep 2\n\n"))),
	)
	require.NoError(t, a.recordOutput(t.Context(), NewOutputEvent(a.epoch, thinkingProgress("  \n\n\t "))))
	withCursor := NewOutputEvent(a.epoch, thinkingProgress("\n\n"))
	withCursor.DriverState = DriverState{
		Runtime:     mo.None[string](),
		Observation: "cursor-1",
	}
	require.NoError(t, a.recordOutput(t.Context(), withCursor))

	// Assert padded thinking is normalized, empty thinking is dropped, and cursor-bearing empty thinking checkpoints.
	require.Len(t, commits, 2)
	require.Len(t, commits[0], 1)
	require.Equal(t, execution.Output, commits[0][0].Event)
	require.Equal(t, "step 1\n\nstep 2", commits[0][0].Progress.Text)
	require.Len(t, commits[1], 1)
	require.Equal(t, execution.CheckpointSaved, commits[1][0].Event)
	require.Equal(t, "cursor-1", commits[1][0].DriverState.Observation)

	// Act via commitObservation with mixed progress and with an all-whitespace thinking batch.
	checkpoint := a.update(execution.CheckpointSaved)
	checkpoint.DriverState = DriverState{
		Runtime:     mo.None[string](),
		Observation: "cursor-2",
	}
	require.NoError(t, a.commitObservation(
		t.Context(),
		[]execution.Progress{thinkingProgress("\n\nplan\n\n"), thinkingProgress(" \n "), textProgress("answer\n\n")},
		checkpoint,
	))
	emptyBatchCheckpoint := a.update(execution.CheckpointSaved)
	emptyBatchCheckpoint.DriverState = DriverState{
		Runtime:     mo.None[string](),
		Observation: "cursor-3",
	}
	require.NoError(t, a.commitObservation(
		t.Context(),
		[]execution.Progress{thinkingProgress("\n\n")},
		emptyBatchCheckpoint,
	))

	// Assert batch commits normalize thinking, drop empty thinking, keep non-thinking text, and preserve cursors.
	require.Len(t, commits, 4)
	require.Len(t, commits[2], 2)
	require.Equal(t, execution.Thinking, commits[2][0].Progress.Kind)
	require.Equal(t, "plan", commits[2][0].Progress.Text)
	require.Equal(t, execution.Text, commits[2][1].Progress.Kind)
	require.Equal(t, "answer\n\n", commits[2][1].Progress.Text)
	require.Equal(t, "cursor-2", commits[2][1].DriverState.Observation)
	require.Len(t, commits[3], 1)
	require.Equal(t, execution.CheckpointSaved, commits[3][0].Event)
	require.Equal(t, "cursor-3", commits[3][0].DriverState.Observation)
}
