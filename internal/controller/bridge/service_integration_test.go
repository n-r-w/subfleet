//go:build integration

package bridge_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/samber/mo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/controller/bridge"
	"github.com/n-r-w/subfleet/internal/infra/mcpbridge"
	"github.com/n-r-w/subfleet/internal/infra/mcpwire"
	bridgeuc "github.com/n-r-w/subfleet/internal/usecase/bridge"
)

// TestForwarding interleaves a GET, a held SSE call, a JSON call and a cancellation on one connection.
func TestForwarding(t *testing.T) {
	t.Parallel()

	// Arrange a daemon fixture that deliberately negotiates a different version and holds one call.
	const (
		initialize  = `{"jsonrpc":"2.0","id":"handshake","method":"initialize","params":{"protocolVersion":"2025-11-25"}}`
		initialized = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
		getMessage  = `{"jsonrpc":"2.0","id":"server-id","method":"ping"}`
		getReply    = `{"jsonrpc":"2.0","id":"server-id","result":{}}`
		wait        = `{"jsonrpc":"2.0","id":"slow","method":"tools/call","params":{"name":"subagent_wait"}}`
		status      = `{"jsonrpc":"2.0","id":9007199254740993,"method":"tools/call","params":{"name":"subagent_status"}}`
		cancel      = `{"jsonrpc":"2.0","method":"notifications/cancelled",` + //nolint:misspell // MCP defines this spelling.
			`"params":{"requestId":"slow","reason":"no longer needed"}}`
		pending  = `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"subagent_wait"}}`
		progress = `{"jsonrpc":"2.0","method":"notifications/progress","params":{"progress":1,"progressToken":"slow"}}`
	)
	canceled := make(chan struct{})
	streamClosed := make(chan struct{})
	pendingStarted := make(chan struct{})
	pendingClosed := make(chan struct{})
	deleted := make(chan struct{}, 2)
	initializedSeen := make(chan struct{})
	getReplySeen := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/mcp", r.URL.Path)
		assert.Empty(t, r.URL.RawQuery)
		assert.Equal(t, []string{"Bearer subfleet-bridge"}, r.Header.Values("Authorization"))
		assert.Empty(t, r.Header.Values("X-Subfleet-Session-Id"))
		assert.Empty(t, r.Header.Get("X-Subfleet-Caller"))
		assert.Empty(t, r.Header.Get("X-Subfleet-Depth"))
		if r.Method == http.MethodPost {
			assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
			assert.Equal(t, "application/json, text/event-stream", r.Header.Get("Accept"))
			msg := readFixturePOST(t, r)
			req, isRequest := msg.(*jsonrpc.Request)
			if isRequest && req.Method == "initialize" && req.ID.Raw() == "handshake" {
				assert.JSONEq(t, `{"protocolVersion":"2025-11-25"}`, string(req.Params))
				assert.Empty(t, r.Header.Get("Mcp-Session-Id"))
				assert.Empty(t, r.Header.Get("Mcp-Protocol-Version"))
				w.Header().Set("Mcp-Session-Id", "fixture-session")
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				_, _ = io.WriteString(
					w,
					`{"jsonrpc":"2.0","id":"handshake","result":{"protocolVersion":"2025-06-18","capabilities":{"tools":{}}}}`,
				)
				return
			}
			assertSessionHeaders(t, r)
			if reply, ok := msg.(*jsonrpc.Response); ok {
				assert.Equal(t, "server-id", reply.ID.Raw())
				assert.NoError(t, reply.Error)
				assert.JSONEq(t, `{}`, string(reply.Result))
				close(getReplySeen)
				w.WriteHeader(http.StatusAccepted)
				return
			}
			if !isRequest {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			switch {
			case req.Method == "notifications/initialized" && !req.IsCall():
				assert.Empty(t, req.Params)
				close(initializedSeen)
				w.WriteHeader(http.StatusAccepted)
			case req.Method == "tools/call" && req.ID.Raw() == "slow":
				assert.JSONEq(t, `{"name":"subagent_wait"}`, string(req.Params))
				w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
				_, _ = fmt.Fprintf(
					w,
					": heartbeat\r\nid: 1\r\ndata:\r\n\r\nevent: ignored\ndata: not JSON\n\ndata: %s\n\n",
					progress,
				)
				_ = http.NewResponseController(w).Flush()
				select {
				case <-canceled:
					_, _ = io.WriteString(w, "event: message\r\n"+
						"data: {\"jsonrpc\":\"2.0\",\r\n"+
						`data: "id":"slow","error":{"code":-32800,"message":"canceled upstream","data":{"kept":true}}}`+
						"\r\n\r\n")
				case <-r.Context().Done():
				}
			case req.Method == "tools/call" && req.ID.Raw() == int64(9007199254740993):
				assert.JSONEq(t, `{"name":"subagent_status"}`, string(req.Params))
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":9007199254740993,"result":{"status":"busy"}}`)
			case req.Method == "tools/call" && req.ID.Raw() == int64(4):
				assert.JSONEq(t, `{"name":"subagent_wait"}`, string(req.Params))
				close(pendingStarted)
				<-r.Context().Done()
				close(pendingClosed)
			case req.Method == cancelMethod && !req.IsCall():
				id, ok := readCancelID(t, req)
				if !ok {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				switch id {
				case `"slow"`:
					assert.JSONEq(t, `{"requestId":"slow","reason":"no longer needed"}`, string(req.Params))
					close(canceled)
				case "4":
					assert.JSONEq(t, `{"requestId":4}`, string(req.Params))
				default:
					t.Errorf("unexpected cancellation ID %q", id)
				}
				w.WriteHeader(http.StatusAccepted)
			default:
				t.Errorf("unexpected POST method %q with ID %v", req.Method, req.ID.Raw())
				w.WriteHeader(http.StatusBadRequest)
			}
			return
		}
		assertSessionHeaders(t, r)
		switch r.Method {
		case http.MethodGet:
			// Assert that GET subscribes after the upstream session is initialized.
			select {
			case <-initializedSeen:
			default:
				t.Error("GET preceded notifications/initialized")
			}
			assert.Equal(t, "text/event-stream", r.Header.Get("Accept"))
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprintf(w, "data: %s\n\n", getMessage)
			_ = http.NewResponseController(w).Flush()
			<-r.Context().Done()
			close(streamClosed)
		case http.MethodDelete:
			deleted <- struct{}{}
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected HTTP method %s", r.Method)
		}
	}))
	t.Cleanup(server.Close)
	h := startBridge(t, Options{
		Endpoint:       server.URL,
		SessionID:      mo.None[string](),
		ManagedProof:   mo.None[string](),
		ManagedByHooks: false,
	})

	// Act by sending the initialize call with a string ID.
	h.send(t, initialize)
	// Assert that the initialize reply preserves the string ID and upstream negotiation.
	require.JSONEq(
		t,
		`{"jsonrpc":"2.0","id":"handshake","result":{"protocolVersion":"2025-06-18","capabilities":{"tools":{}}}}`,
		h.receive(t),
	)
	// Act by issuing the initialized notification.
	h.send(t, initialized)
	// Assert that the peer request arrives over the standalone GET without a fabricated reply to initialized.
	require.JSONEq(t, getMessage, h.receive(t))

	// Act by answering the server request on stdio.
	h.send(t, getReply)
	// Assert that the response is posted upstream on the negotiated session.
	observe(t, h.ctx, getReplySeen)

	// Act by posting a wait that produces progress but withholds its reply.
	h.send(t, wait)
	// Assert that the SSE parser forwards the progress and skips non-message records.
	require.JSONEq(t, progress, h.receive(t))

	// Act by querying status while the earlier wait remains outstanding.
	h.send(t, status)
	// Assert that the JSON reply arrives first and preserves an integer ID above 2^53 exactly.
	reply, ok := h.read(t).(*jsonrpc.Response)
	require.True(t, ok)
	require.Equal(t, int64(9007199254740993), reply.ID.Raw())
	require.JSONEq(t, `{"status":"busy"}`, string(reply.Result))

	// Act by canceling the already outstanding wait.
	h.send(t, cancel)
	// Assert that cancellation reaches the upstream while the request is held.
	observe(t, h.ctx, canceled)
	// Assert that the wait's JSON-RPC error and its data reach the right request ID.
	require.JSONEq(
		t,
		`{"jsonrpc":"2.0","id":"slow","error":{"code":-32800,"message":"canceled upstream","data":{"kept":true}}}`,
		h.receive(t),
	)

	// Act by closing stdin with another POST and the standalone GET still open.
	h.send(t, pending)
	observe(t, h.ctx, pendingStarted)
	require.NoError(t, h.input.Close())
	// Assert that shutdown cancels both HTTP requests and deletes the session once.
	observe(t, h.ctx, streamClosed)
	observe(t, h.ctx, pendingClosed)
	observe(t, h.ctx, deleted)
	require.NoError(t, bridgeResult(t, h))
	require.Empty(t, deleted)
}

// TestForwardingManagedByHooksHeader verifies that Options.ManagedByHooks controls the upstream header.
func TestForwardingManagedByHooksHeader(t *testing.T) {
	t.Parallel()

	const initialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`
	for _, tc := range []struct {
		name           string
		managedByHooks bool
		wantHeader     string
	}{
		{name: "enabled", managedByHooks: true, wantHeader: mcpwire.ManagedByHooksValue},
		{name: "disabled", managedByHooks: false, wantHeader: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange an upstream fixture that records the ManagedByHooksHeader on initialize.
			seenHeader := make(chan string, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method {
				case http.MethodPost:
					select {
					case seenHeader <- r.Header.Get(mcpwire.ManagedByHooksHeader):
					default:
					}
					w.Header().Set("Content-Type", "application/json")
					w.Header().Set("Mcp-Session-Id", "s-hooks")
					_, _ = io.WriteString(
						w,
						`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18","capabilities":{}}}`,
					)
				case http.MethodDelete:
					w.WriteHeader(http.StatusNoContent)
				default:
					w.WriteHeader(http.StatusNoContent)
				}
			}))
			t.Cleanup(server.Close)

			// Act: start the bridge and send initialize.
			h := startBridge(t, Options{
				Endpoint:       server.URL,
				SessionID:      mo.None[string](),
				ManagedProof:   mo.None[string](),
				ManagedByHooks: tc.managedByHooks,
			})
			h.send(t, initialize)
			_ = h.receive(t)

			// Assert upstream received the expected ManagedByHooksHeader value.
			require.Equal(t, tc.wantHeader, <-seenHeader)
			require.NoError(t, h.input.Close())
			require.NoError(t, bridgeResult(t, h))
		})
	}
}

// readFixturePOST decodes the JSON-RPC envelope received by a controlled HTTP fixture.
func readFixturePOST(t *testing.T, r *http.Request) jsonrpc.Message {
	t.Helper()
	data, err := io.ReadAll(r.Body)
	if err != nil {
		t.Errorf("read fixture POST: %v", err)
		return nil
	}
	msg, err := jsonrpc.DecodeMessage(data)
	if err != nil {
		t.Errorf("decode fixture POST: %v", err)
		return nil
	}
	return msg
}

// assertSessionHeaders checks the same negotiated state for each later HTTP method.
func assertSessionHeaders(t *testing.T, r *http.Request) {
	t.Helper()
	assert.Equal(t, "fixture-session", r.Header.Get("Mcp-Session-Id"))
	assert.Equal(t, "2025-06-18", r.Header.Get("Mcp-Protocol-Version"))
}

// bridgePeer is a raw stdio host using the SDK's newline-delimited connection.
type bridgePeer struct {
	ctx   context.Context
	input *io.PipeWriter
	conn  mcp.Connection
	done  <-chan error
}

// Options aliases the upstream client options for bridge integration fixtures.
type Options = mcpbridge.Options

// cancelMethod is the MCP protocol notification method for abandoned RPCs.
const cancelMethod = "notifications/cancelled" //nolint:misspell // MCP defines this spelling.

// startBridge connects a test-owned stdio host without filesystem or process dependencies.
func startBridge(t *testing.T, options Options) bridgePeer {
	t.Helper()
	return startBridgeWithBudget(t, options, 0, 20*time.Second)
}

// startBridgeWithBudget keeps the host failure deadline independent of the bridge control budget.
func startBridgeWithBudget(t *testing.T, options Options, budget, hostTimeout time.Duration) bridgePeer {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), hostTimeout)
	t.Cleanup(cancel)
	reader, input := io.Pipe()
	output, writer := io.Pipe()
	transport := &mcp.IOTransport{Reader: reader, Writer: writer, MaxLineLength: 0}
	host := &mcp.IOTransport{Reader: output, Writer: input, MaxLineLength: 0}
	conn, err := host.Connect(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	done := make(chan error, 1)
	svc := bridge.New(bridgeuc.New(mcpbridge.New(options), budget))
	go func() { done <- svc.Run(ctx, transport) }()
	return bridgePeer{
		ctx:   ctx,
		input: input,
		conn:  conn,
		done:  done,
	}
}

// send writes one JSON-RPC frame from the host.
func (h bridgePeer) send(t *testing.T, frame string) {
	t.Helper()
	msg, err := jsonrpc.DecodeMessage([]byte(frame))
	require.NoError(t, err)
	require.NoError(t, h.conn.Write(h.ctx, msg))
}

// read reads the next frame written by the bridge.
func (h bridgePeer) read(t *testing.T) jsonrpc.Message {
	t.Helper()
	msg, err := h.conn.Read(h.ctx)
	require.NoError(t, err)
	return msg
}

// receive encodes the next frame for comparison with the expected JSON.
func (h bridgePeer) receive(t *testing.T) string {
	t.Helper()
	data, err := jsonrpc.EncodeMessage(h.read(t))
	require.NoError(t, err)
	return string(data)
}

// observe waits for a fixture event rather than inferring it from a delay.
func observe(t *testing.T, ctx context.Context, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

// bridgeResult waits for all bridge-owned HTTP work to drain.
func bridgeResult(t *testing.T, h bridgePeer) error {
	t.Helper()
	select {
	case err := <-h.done:
		return err
	case <-h.ctx.Done():
		t.Fatal(h.ctx.Err())
		return h.ctx.Err()
	}
}
