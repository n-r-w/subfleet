//go:build !integration

package mcpbridge

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/samber/mo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	bridgeuc "github.com/n-r-w/subfleet/internal/usecase/bridge"
)

// TestParseEndpoint checks that the bridge accepts only daemon base URLs and supplies the MCP route.
func TestParseEndpoint(t *testing.T) {
	t.Parallel()

	// Arrange loopback URLs that differ only after the origin.
	const origin = "http://127.0.0.1:7337"
	for _, tc := range []struct {
		name, suffix string
		valid        bool
	}{
		{"origin", "", true},
		{"slash", "/", true},
		{"path", "/other", false},
		{"query", "?agent=worker", false},
		{"bare question mark", "?", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Act before any request can reach the daemon.
			target, err := parseEndpoint(origin + tc.suffix)

			// Assert local rejection or the exact upstream URL.
			if !tc.valid {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, origin+"/mcp", target.String())
		})
	}
}

// TestEndpointParseCause checks that the original URL parser error remains available to the operator.
func TestEndpointParseCause(t *testing.T) {
	t.Parallel()

	// Arrange a malformed URL with token-shaped text.
	const endpoint = "http://127.0.0.1/sfo_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa%2"

	// Act while constructing the HTTP target.
	_, err := parseEndpoint(endpoint)

	// Assert the original URL and parser cause survive.
	var original *url.Error
	require.ErrorAs(t, err, &original)
	require.Equal(t, endpoint, original.URL)
	require.ErrorContains(t, err, original.Error())
}

// TestCallIDRoundTrip verifies lossless conversion between CallID and jsonrpc.ID across wire types.
func TestCallIDRoundTrip(t *testing.T) {
	t.Parallel()

	// Arrange unset, string, small numeric, and >2^53 numeric JSON-RPC IDs.
	cases := []struct {
		name string
		id   bridgeuc.CallID
	}{
		{name: "unset", id: bridgeuc.CallID{}},
		{name: "string", id: bridgeuc.CallID{
			IsSet:    true,
			IsString: true,
			Str:      "1",
			Num:      0,
		}},
		{name: "numeric", id: bridgeuc.CallID{
			IsSet:    true,
			IsString: false,
			Str:      "",
			Num:      1,
		}},
		{name: "large int64", id: bridgeuc.CallID{
			IsSet:    true,
			IsString: false,
			Str:      "",
			Num:      9007199254740993,
		}},
		{name: "negative int64", id: bridgeuc.CallID{
			IsSet:    true,
			IsString: false,
			Str:      "",
			Num:      -42,
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Act by converting to SDK ID and back.
			wireID, err := toJSONRPCID(tc.id)
			require.NoError(t, err)
			got := fromJSONRPCID(wireID)

			// Assert exact round-trip equality and distinctness of string vs numeric keys.
			assert.Equal(t, tc.id, got)
		})
	}

	// Assert numeric 1 and string "1" are distinct comparable map keys.
	numID := bridgeuc.CallID{
		IsSet:    true,
		IsString: false,
		Str:      "",
		Num:      1,
	}
	strID := bridgeuc.CallID{
		IsSet:    true,
		IsString: true,
		Str:      "1",
		Num:      0,
	}
	assert.NotEqual(t, numID, strID)
}

// TestHTTPFailureUnknownSession checks strict HTTP 404 plain-text detection for ErrUnknownSession.
func TestHTTPFailureUnknownSession(t *testing.T) {
	t.Parallel()

	// Arrange HTTP error responses varying status, content type, and body text.
	cases := []struct {
		name        string
		status      int
		contentType string
		body        string
		wantUnknown bool
	}{
		{
			name:        "confirmed unknown session",
			status:      http.StatusNotFound,
			contentType: "text/plain; charset=utf-8",
			body:        "  session not found\n",
			wantUnknown: true,
		},
		{
			name:        "json 404 is not unknown session",
			status:      http.StatusNotFound,
			contentType: "application/json",
			body:        "session not found",
			wantUnknown: false,
		},
		{
			name:        "other 404 text is not unknown session",
			status:      http.StatusNotFound,
			contentType: "text/plain",
			body:        "route not found",
			wantUnknown: false,
		},
		{
			name:        "500 is not unknown session",
			status:      http.StatusInternalServerError,
			contentType: "text/plain",
			body:        "session not found",
			wantUnknown: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			resp := &http.Response{
				Status:           http.StatusText(tc.status),
				StatusCode:       tc.status,
				Proto:            "",
				ProtoMajor:       0,
				ProtoMinor:       0,
				Header:           http.Header{"Content-Type": []string{tc.contentType}},
				Body:             io.NopCloser(strings.NewReader(tc.body)),
				ContentLength:    0,
				TransferEncoding: nil,
				Close:            false,
				Uncompressed:     false,
				Trailer:          nil,
				Request:          nil,
				TLS:              nil,
			}

			// Act by translating the HTTP response into an error.
			err := httpFailure(http.MethodPost, resp)

			// Assert sentinel wrapping matches the strict unknown-session rule.
			require.Error(t, err)
			if tc.wantUnknown {
				require.ErrorIs(t, err, bridgeuc.ErrUnknownSession)
			} else {
				require.NotErrorIs(t, err, bridgeuc.ErrUnknownSession)
			}
		})
	}
}

// TestStreamMessages checks SSE event framing, skipping non-message events and decoding JSON-RPC frames.
func TestStreamMessages(t *testing.T) {
	t.Parallel()

	// Arrange an SSE stream with a comment/custom event, an empty event, and a valid message event.
	raw := strings.Join([]string{
		"event: ping",
		`data: {"ignored":true}`,
		"",
		"event: message",
		"",
		"event: message",
		`data: {"jsonrpc":"2.0","method":"notifications/progress","params":{"progress":1}}`,
		"",
		"",
	}, "\n")

	// Act by reading all decoded frames.
	var frames []jsonrpc.Message
	for msg, err := range streamMessages(strings.NewReader(raw)) {
		require.NoError(t, err)
		frames = append(frames, msg)
	}

	// Assert only the valid message event was emitted.
	require.Len(t, frames, 1)
	req, ok := frames[0].(*jsonrpc.Request)
	require.True(t, ok)
	assert.Equal(t, "notifications/progress", req.Method)
}

// TestNewConfiguresBoundedIdlePooling verifies bridge clients retire idle connections without bounding long RPCs.
func TestNewConfiguresBoundedIdlePooling(t *testing.T) {
	t.Parallel()

	// Arrange loopback bridge options for a local daemon endpoint.
	opts := Options{
		Endpoint:       "http://127.0.0.1:7337",
		SessionID:      mo.None[string](),
		ManagedProof:   mo.None[string](),
		ManagedByHooks: false,
	}

	// Act by constructing the MCP bridge upstream client.
	client := New(opts)

	// Assert long-lived RPCs stay unbounded while idle keep-alive pooling is finite.
	require.NoError(t, client.setupErr)
	require.Zero(t, client.client.Timeout)
	transport, ok := client.client.Transport.(*http.Transport)
	require.True(t, ok)
	require.Zero(t, transport.ResponseHeaderTimeout)
	require.Equal(t, 60*time.Second, transport.IdleConnTimeout)
}
