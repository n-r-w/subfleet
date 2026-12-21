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

	"github.com/n-r-w/subfleet/internal/domain/execution"
	watchuc "github.com/n-r-w/subfleet/internal/usecase/watch"
)

// TestReadEventFrames skips SSE heartbeats and reads records beyond Scanner's default token limit.
func TestReadEventFrames(t *testing.T) {
	t.Parallel()
	// Arrange a heartbeat, a complete event with a long payload, and a partial trailing frame.
	text := strings.Repeat("α", 40_000)
	stream := bufio.NewReader(strings.NewReader(": keepalive\r\n\r\nid: 19\r\n" +
		`data: {"seq":19,"kind":"output","payload":{"kind":"tool_result","text":"` + text + `",` +
		`"tool_server":"foreign","tool_output":"payload\n  ","is_error":false}}` + "\r\n\r\n" +
		"data: {\"seq\":20}\n"))

	// Act by reading the first complete frame from the stream.
	event, err := readEvent(stream)
	// Assert that the heartbeat was skipped and the record's sequence and text survived framing.
	require.NoError(t, err)
	require.EqualValues(t, 19, event.Seq)
	require.Equal(t, execution.Output, event.Kind)
	require.Equal(t, mo.Some(execution.ToolResult), event.Facts.OutputKind)
	require.Equal(t, mo.Some("foreign"), event.Facts.ToolServer)
	require.Equal(t, mo.Some("payload\n  "), event.Facts.ToolOutput)
	require.Equal(t, mo.Some(text), event.Facts.Text)
	require.Equal(t, mo.Some(false), event.Facts.Failed)
	require.True(t, event.Facts.Response.IsNone())

	// Act by reading after the source disconnected in the middle of the next frame.
	_, err = readEvent(stream)
	// Assert that an incomplete frame differs from clean EOF and is not published.
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
}

// TestDenialAndDiagnosticText verifies HTTP rejection classification and URL error wrapping.
func TestDenialAndDiagnosticText(t *testing.T) {
	t.Parallel()
	// Arrange forbidden, not-found, server error, and wrapped URL transport failures.
	urlErr := &url.Error{
		Op:  "Get",
		URL: "http://127.0.0.1:7337/api/v1/sessions",
		Err: errors.New("connection refused"),
	}

	// Act by decoding JSON, raw text and empty rejection bodies.
	forbidden := readRejection(http.StatusForbidden, jsonMedia, []byte(`{"error":"denied"}`))
	notFound := readRejection(http.StatusNotFound, "text/plain", []byte(" gone\n"))
	serverErr := readRejection(http.StatusInternalServerError, jsonMedia, []byte(`{"error":"boom"}`))

	// Assert only scope denials are marked, without changing diagnostic text.
	require.ErrorIs(t, forbidden, watchuc.ErrScopeDenied)
	require.EqualError(t, forbidden, "HTTP 403: denied")
	require.ErrorIs(t, notFound, watchuc.ErrScopeDenied)
	require.EqualError(t, notFound, "HTTP 404: gone")
	require.NotErrorIs(t, serverErr, watchuc.ErrScopeDenied)
	require.EqualError(t, readRejection(http.StatusForbidden, jsonMedia, nil), "HTTP 403: Forbidden")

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
