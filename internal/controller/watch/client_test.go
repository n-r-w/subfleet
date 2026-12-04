//go:build !integration

package watch

import (
	"bufio"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestReadEventFrames skips SSE heartbeats and reads records beyond Scanner's default token limit.
func TestReadEventFrames(t *testing.T) {
	t.Parallel()
	// Arrange a heartbeat, a complete event with a long payload, and a partial trailing frame.
	text := strings.Repeat("α", 40_000)
	stream := bufio.NewReader(strings.NewReader(": keepalive\r\n\r\nid: 19\r\n" +
		`data: {"seq":19,"kind":"output","payload":{"kind":"text","text":"` + text + `"}}` + "\r\n\r\n" +
		"data: {\"seq\":20}\n"))

	// Act by reading the first complete frame from the stream.
	event, err := readEvent(stream)
	// Assert that the heartbeat was skipped and the record's sequence and text survived framing.
	require.NoError(t, err)
	require.EqualValues(t, 19, event.Seq)
	require.Contains(t, string(event.Payload), text)

	// Act by reading after the source disconnected in the middle of the next frame.
	_, err = readEvent(stream)
	// Assert that an incomplete frame differs from clean EOF and is not published.
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
}
