//go:build integration

package bridge_test

import (
	"bytes"
	"encoding/json/v2"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/samber/mo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPostFailures checks request-scoped errors from HTTP status and disconnected responses.
//
//nolint:paralleltest // Observe the bridge's process-wide diagnostic sink.
func TestPostFailures(t *testing.T) {
	diagnostics := captureDiagnostics(t)

	// Arrange a fixture with SSE initialization, no GET stream, and multiple POST outcomes.
	const admission = "  original admission cause sfo_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const initFrame = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}`
	unsupportedGET := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			w.WriteHeader(http.StatusMethodNotAllowed)
			close(unsupportedGET)
		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case http.MethodPost:
			req, ok := readFixturePOST(t, r).(*jsonrpc.Request)
			if !ok {
				t.Error("expected a JSON-RPC request")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if req.Method == "initialize" && req.ID.Raw() == int64(1) {
				assert.JSONEq(t, `{"protocolVersion":"2025-11-25"}`, string(req.Params))
				w.Header().Set("Mcp-Session-Id", "fixture-session")
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(
					w,
					"data: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"protocolVersion\":\"2025-06-18\"}}\n\n",
				)
				return
			}
			assertSessionHeaders(t, r)
			switch req.Method {
			case "notifications/initialized", "unexpected-accepted":
				w.WriteHeader(http.StatusAccepted)
			case "rejected":
				http.Error(w, admission, http.StatusForbidden)
			case "prompts/get":
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":"preview","error":`+
					`{"code":-32602,"message":"invalid private-preview","data":{"detail":"internal"}}}`)
			case "truncated-json", "truncated-sse":
				media := "application/json"
				if req.Method == "truncated-sse" {
					media = "text/event-stream"
				}
				w.Header().Set("Content-Type", media)
				w.Header().Set("Content-Length", "1000")
				_, _ = io.WriteString(w, "\n")
			case "unexpected-media":
				w.Header().Set("Content-Type", "text/plain")
				_, _ = io.WriteString(w, "not an MCP response")
			case "mismatch":
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":"unrelated","result":{}}`)
			case "ping":
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":9,"result":{}}`)
			default:
				t.Errorf("unexpected POST method %q with ID %v", req.Method, req.ID.Raw())
				w.WriteHeader(http.StatusBadRequest)
			}
		}
	}))
	t.Cleanup(server.Close)
	h := startBridge(t, Options{
		Endpoint:       server.URL,
		SessionID:      mo.None[string](),
		ManagedProof:   mo.None[string](),
		ManagedByHooks: false,
	})

	// Act by completing the handshake over SSE.
	h.send(t, initFrame)
	// Assert that the negotiated protocol arrives in the initialize result.
	require.JSONEq(t, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18"}}`, h.receive(t))
	// Act by acknowledging the session and letting the fixture reject the optional GET.
	h.send(t, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	observe(t, h.ctx, unsupportedGET)
	for _, tc := range []struct{ method, cause string }{
		{method: "rejected", cause: "HTTP 403 Forbidden: " + admission + "\n"},
		{method: "truncated-json", cause: io.ErrUnexpectedEOF.Error()},
		{method: "truncated-sse", cause: io.ErrUnexpectedEOF.Error()},
		{method: "unexpected-accepted", cause: "HTTP 202 Accepted"},
		{method: "unexpected-media", cause: `unsupported content type "text/plain"`},
		{method: "mismatch", cause: "mismatched JSON-RPC response ID"},
	} {
		// Act by sending the call with a unique string ID and an opaque credential.
		h.send(
			t,
			`{"jsonrpc":"2.0","id":"`+tc.method+`","method":"`+tc.method+`",`+
				`"params":{"orchestrator_token":"never-in-transport-errors"}}`,
		)
		// Assert only the operator gets the cause; the host gets a correlated error without call arguments.
		assertRPCFailure(t, h, diagnostics, tc.method, tc.cause)
	}
	// Act on a protocol rejection before preview dispatch, where SDK errors can quote raw parameters.
	h.send(t, `{"jsonrpc":"2.0","id":"preview","method":"prompts/get","params":{"name":1}}`)
	// Assert its original code and correlation survive without raw error details.
	assertProtocolFailure(t, h, diagnostics, "preview", "private-preview", jsonrpc.CodeInvalidParams)
	// Act by sending another call on the same connection.
	h.send(t, `{"jsonrpc":"2.0","id":9,"method":"ping"}`)
	// Assert that the failed requests and optional GET rejection did not end the session.
	require.JSONEq(t, `{"jsonrpc":"2.0","id":9,"result":{}}`, h.receive(t))
	require.NoError(t, h.input.Close())
	require.NoError(t, bridgeResult(t, h))
}

// TestUnreachableListener checks the original dial cause without contacting a user daemon.
//
//nolint:paralleltest // Observe the bridge's process-wide diagnostic sink.
func TestUnreachableListener(t *testing.T) {
	diagnostics := captureDiagnostics(t)

	// Arrange a private ephemeral address with no listener remaining on it.
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	endpoint := "http://" + listener.Addr().String()
	require.NoError(t, listener.Close())
	h := startBridge(t, Options{
		Endpoint:       endpoint,
		SessionID:      mo.None[string](),
		ManagedProof:   mo.None[string](),
		ManagedByHooks: false,
	})

	// Act by sending initialize to the unavailable daemon.
	h.send(
		t,
		`{"jsonrpc":"2.0","id":"dial","method":"initialize","params":{"orchestrator_token":"never-in-transport-errors"}}`,
	)

	// Assert the operator retains the dial cause and the host gets the original ID.
	assertRPCFailure(t, h, diagnostics, "dial", syscall.ECONNREFUSED.Error())
	require.NoError(t, h.input.Close())
	require.NoError(t, bridgeResult(t, h))
}

// TestRetryInitialization checks that a failed handshake cannot leak its provisional HTTP session on retry.
//
//nolint:paralleltest // Observe the bridge's process-wide diagnostic sink.
func TestRetryInitialization(t *testing.T) {
	diagnostics := captureDiagnostics(t)

	// Arrange a fixture that creates a session on both attempts but omits the first negotiated version.
	const (
		first  = `{"jsonrpc":"2.0","id":"first","method":"initialize"}`
		second = `{"jsonrpc":"2.0","id":"second","method":"initialize"}`
		result = `{"jsonrpc":"2.0","id":"second","result":{"protocolVersion":"2025-11-25"}}`
	)
	deleted := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			deleted <- r.Header.Get("Mcp-Session-Id")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		req, ok := readFixturePOST(t, r).(*jsonrpc.Request)
		if !ok || req.Method != "initialize" {
			t.Errorf("expected an initialize call, got %v", req)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		assert.Empty(t, req.Params)
		w.Header().Set("Content-Type", "application/json")
		switch req.ID.Raw() {
		case "first":
			w.Header().Set("Mcp-Session-Id", "provisional")
			_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":"first","result":{}}`)
		case "second":
			w.Header().Set("Mcp-Session-Id", "second")
			_, _ = io.WriteString(w, result)
		default:
			t.Errorf("unexpected initialize ID %v", req.ID.Raw())
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(server.Close)
	h := startBridge(t, Options{
		Endpoint:       server.URL,
		SessionID:      mo.None[string](),
		ManagedProof:   mo.None[string](),
		ManagedByHooks: false,
	})

	// Act by attempting the handshake without a usable upstream version.
	h.send(t, first)
	// Assert that the first request gets its transport error instead of a successful handshake.
	assertRPCFailure(t, h, diagnostics, "first", "omitted the MCP protocol version")

	// Act by retrying initialization on the same connection.
	h.send(t, second)
	// Assert that the second request receives the negotiated version.
	require.JSONEq(t, result, h.receive(t))

	// Act by closing the input after the valid reply.
	require.NoError(t, h.input.Close())
	// Assert that the bridge exits normally after deleting both sessions in order.
	require.NoError(t, bridgeResult(t, h))
	require.Len(t, deleted, 2)
	require.Equal(t, "provisional", <-deleted)
	require.Equal(t, "second", <-deleted)
}

// TestDisconnectDuringInitialize checks that stdio EOF interrupts even a pending handshake.
func TestDisconnectDuringInitialize(t *testing.T) {
	t.Parallel()

	// Arrange a fixture that consumes initialize but keeps its response pending until cancellation.
	posted := make(chan struct{})
	closed := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(posted)
		<-r.Context().Done()
		close(closed)
	}))
	t.Cleanup(server.Close)
	h := startBridge(t, Options{
		Endpoint:       server.URL,
		SessionID:      mo.None[string](),
		ManagedProof:   mo.None[string](),
		ManagedByHooks: false,
	})

	// Act by closing the host input after the server receives initialize.
	h.send(t, `{"jsonrpc":"2.0","id":1,"method":"initialize"}`)
	observe(t, h.ctx, posted)
	require.NoError(t, h.input.Close())
	// Assert that the outstanding HTTP operation is canceled and the bridge drains without a session.
	observe(t, h.ctx, closed)
	require.NoError(t, bridgeResult(t, h))
}

// captureDiagnostics records the original causes sent to the bridge operator.
func captureDiagnostics(t *testing.T) *bytes.Buffer {
	t.Helper()
	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &output
}

// assertRPCFailure checks a transport failure with its own code and the caller's original ID.
func assertRPCFailure(t *testing.T, h bridgePeer, diagnostics *bytes.Buffer, id, cause string) {
	t.Helper()
	assertProtocolFailure(t, h, diagnostics, id, cause, -32000)
}

// assertProtocolFailure compares a public JSON-RPC reply with the same failure on the operator channel.
func assertProtocolFailure(t *testing.T, h bridgePeer, diagnostics *bytes.Buffer, id, cause string, code int64) {
	t.Helper()
	response, ok := h.read(t).(*jsonrpc.Response)
	require.True(t, ok)
	require.Equal(t, id, response.ID.Raw())
	require.Empty(t, response.Result)
	var rpc *jsonrpc.Error
	require.ErrorAs(t, response.Error, &rpc)
	require.Equal(t, code, rpc.Code)
	require.NotEmpty(t, rpc.Message)
	require.Empty(t, rpc.Data)
	require.NotContains(t, rpc.Message, strings.TrimSpace(cause))
	require.NotContains(t, rpc.Message, "sfo_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	require.NotContains(t, rpc.Message, "never-in-transport-errors")
	var entry struct {
		Error string `json:"error"`
	}
	lines := bytes.Split(bytes.TrimSpace(diagnostics.Bytes()), []byte("\n"))
	require.NoError(t, json.Unmarshal(lines[len(lines)-1], &entry))
	require.Contains(t, entry.Error, cause)
}
