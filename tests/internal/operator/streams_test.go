//go:build integration

package operator

import (
	"bufio"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestNextRejectsSplitFrame verifies that fields separated by a blank line cannot form an event.
func TestNextRejectsSplitFrame(t *testing.T) {
	t.Parallel()
	for _, input := range []string{"id: 7\n\ndata: {}\n\n", "data: {}\n\nid: 7\n\n"} {
		// Arrange a reader with one event field per frame.
		reader := stream{
			reader: bufio.NewReader(strings.NewReader(input)),
			body:   nil,
			cancel: nil,
		}

		// Act by attempting to read an event.
		frame, err := reader.next()

		// Assert the first incomplete frame fails before it can borrow a field from the next one.
		require.Error(t, err)
		require.Nil(t, frame)
	}
}

// TestNextSkipsCommentFrames verifies that comments do not count as events or change their data.
func TestNextSkipsCommentFrames(t *testing.T) {
	t.Parallel()
	// Arrange an empty frame and a comment-only frame before a complete event.
	const input = "\n: keepalive\n\nid: 7\ndata: {\"seq\":7}\n\n"
	reader := stream{
		reader: bufio.NewReader(strings.NewReader(input)),
		body:   nil,
		cancel: nil,
	}

	// Act by reading the first event.
	frame, err := reader.next()

	// Assert the event retains its own ID and numeric data.
	require.NoError(t, err)
	require.Equal(t, map[string]any{"id": "7", "data": map[string]any{"seq": float64(7)}}, frame)
}

// TestNextReadsNamedFrame verifies that Web SSE invalidations need no cursor.
func TestNextReadsNamedFrame(t *testing.T) {
	t.Parallel()
	// Arrange a cursor-free named frame after the connection comment.
	const input = ": connected\n\nevent: tasks_deleted\ndata: {\"task_ids\":[\"orch-1\"]}\n\n"
	reader := stream{
		reader: bufio.NewReader(strings.NewReader(input)),
		body:   nil,
		cancel: nil,
	}

	// Act by reading the first event.
	frame, err := reader.next()

	// Assert the event name and deleted IDs survive decoding without an id field.
	require.NoError(t, err)
	require.Equal(
		t,
		map[string]any{"event": "tasks_deleted", "data": map[string]any{"task_ids": []any{"orch-1"}}},
		frame,
	)
}
