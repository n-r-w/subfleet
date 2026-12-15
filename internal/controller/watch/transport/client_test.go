//go:build !integration

package transport

import (
	"bufio"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
)

// TestReadEventFrames skips SSE heartbeats and reads records beyond Scanner's default token limit.
func TestReadEventFrames(t *testing.T) {
	t.Parallel()
	// Arrange a heartbeat, a complete event with a long payload, and a partial trailing frame.
	text := strings.Repeat("α", 40_000)
	stream := bufio.NewReader(strings.NewReader(": keepalive\r\n\r\nid: 19\r\n" +
		`data: {"seq":19,"kind":"output","payload":{"kind":"text","text":"` + text + `","is_error":false}}` + "\r\n\r\n" +
		"data: {\"seq\":20}\n"))

	// Act by reading the first complete frame from the stream.
	event, err := readEvent(stream)
	// Assert that the heartbeat was skipped and the record's sequence and text survived framing.
	require.NoError(t, err)
	require.EqualValues(t, 19, event.Seq)
	require.Equal(t, operator.Output, event.Kind)
	require.Equal(t, new(operator.Text), event.Payload.Kind)
	require.Equal(t, new(text), event.Payload.Text)
	require.Equal(t, new(false), event.Payload.IsError)
	require.Nil(t, event.Payload.Response)

	// Act by reading after the source disconnected in the middle of the next frame.
	_, err = readEvent(stream)
	// Assert that an incomplete frame differs from clean EOF and is not published.
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
}

// TestDenialAndDiagnosticText verifies HTTP rejection classification and URL error unwrapping.
func TestDenialAndDiagnosticText(t *testing.T) {
	t.Parallel()
	// Arrange forbidden, not-found, server error, and wrapped URL transport failures.
	forbidden := &RejectionError{
		Status: http.StatusForbidden,
		Detail: "denied",
	}
	notFound := &RejectionError{
		Status: http.StatusNotFound,
		Detail: "gone",
	}
	serverErr := &RejectionError{
		Status: http.StatusInternalServerError,
		Detail: "boom",
	}
	urlErr := &url.Error{
		Op:  "Get",
		URL: "http://127.0.0.1:7337/api/v1/sessions",
		Err: errors.New("connection refused"),
	}

	// Act and assert denial matches only 403 and 404 rejections.
	require.True(t, IsDenied(forbidden))
	require.True(t, IsDenied(notFound))
	require.False(t, IsDenied(serverErr))
	require.False(t, IsDenied(urlErr))

	// Act and assert DiagnosticText places the underlying cause ahead of the full URL error.
	diag := DiagnosticText(urlErr)
	require.True(t, strings.HasPrefix(diag, "connection refused · "))
	require.Contains(t, diag, "http://127.0.0.1:7337/api/v1/sessions")
	require.Equal(t, "HTTP 500: boom", DiagnosticText(serverErr))
}
