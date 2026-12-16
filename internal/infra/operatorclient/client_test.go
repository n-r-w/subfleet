//go:build !integration

package operatorclient

import (
	"bufio"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	watchuc "github.com/n-r-w/subfleet/internal/usecase/watch"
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
	require.Equal(t, watchuc.EventOutput, event.Kind)
	require.Equal(t, mo.Some(watchuc.OutputText), event.Payload.Kind)
	require.Equal(t, mo.Some(text), event.Payload.Text)
	require.Equal(t, mo.Some(false), event.Payload.IsError)
	require.True(t, event.Payload.Response.IsNone())

	// Act by reading after the source disconnected in the middle of the next frame.
	_, err = readEvent(stream)
	// Assert that an incomplete frame differs from clean EOF and is not published.
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
}

// TestDenialAndDiagnosticText verifies HTTP rejection classification and URL error wrapping.
func TestDenialAndDiagnosticText(t *testing.T) {
	t.Parallel()
	// Arrange forbidden, not-found, server error, and wrapped URL transport failures.
	forbidden := &watchuc.RejectionError{
		Status: http.StatusForbidden,
		Detail: "denied",
	}
	notFound := &watchuc.RejectionError{
		Status: http.StatusNotFound,
		Detail: "gone",
	}
	serverErr := &watchuc.RejectionError{
		Status: http.StatusInternalServerError,
		Detail: "boom",
	}
	urlErr := &url.Error{
		Op:  "Get",
		URL: "http://127.0.0.1:7337/api/v1/sessions",
		Err: errors.New("connection refused"),
	}

	// Act and assert RejectionError exposes status, detail, and formatted diagnostic text.
	require.Equal(t, http.StatusForbidden, forbidden.Status)
	require.Equal(t, "denied", forbidden.Detail)
	require.Equal(t, "HTTP 403: denied", forbidden.Error())
	require.Equal(t, http.StatusNotFound, notFound.Status)
	require.Equal(t, "gone", notFound.Detail)
	require.Equal(t, "HTTP 404: gone", notFound.Error())
	require.Equal(t, http.StatusInternalServerError, serverErr.Status)
	require.Equal(t, "boom", serverErr.Detail)

	// Act and assert wrapTransportError places the underlying cause ahead of the full URL error while preserving unwrap.
	wrapped := wrapTransportError(urlErr)
	require.True(t, strings.HasPrefix(wrapped.Error(), "connection refused · "))
	require.Contains(t, wrapped.Error(), "http://127.0.0.1:7337/api/v1/sessions")
	gotURL, ok := errors.AsType[*url.Error](wrapped)
	require.True(t, ok)
	require.Same(t, urlErr, gotURL)
	require.Equal(t, "HTTP 500: boom", wrapTransportError(serverErr).Error())
}

// TestOpenerRejectsNonLoopbackEndpoint verifies watch refuses non-loopback Operator URLs.
func TestOpenerRejectsNonLoopbackEndpoint(t *testing.T) {
	t.Parallel()
	// Arrange an opener targeting a non-loopback host.
	opener := NewOpener("http://example.com:7337", "")

	// Act by opening a scoped client.
	client, err := opener.Open("/project", mo.None[string]())

	// Assert opening fails without returning a client.
	require.Error(t, err)
	require.Nil(t, client)
}
