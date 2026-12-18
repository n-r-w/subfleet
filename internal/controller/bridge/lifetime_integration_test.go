//go:build integration

package bridge_test

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/samber/mo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// deadlineTestBudget lets real HTTP control deadlines expire before the host failure deadline.
	deadlineTestBudget = 500 * time.Millisecond

	// deadlineTestHostTimeout bounds a fixture failure independently of the bridge.
	deadlineTestHostTimeout = 3 * time.Second

	// lifetimeInitialize negotiates the fixture session.
	lifetimeInitialize = `{"jsonrpc":"2.0","id":"setup","method":"initialize"}`

	// lifetimeResult identifies the fixture's negotiated protocol.
	lifetimeResult = `{"jsonrpc":"2.0","id":"setup","result":{"protocolVersion":"2025-06-18"}}`

	// lifetimeInitialized acknowledges that the fixture session is ready for its event stream.
	lifetimeInitialized = `{"jsonrpc":"2.0","method":"notifications/initialized"}`

	// firstWait represents the first post-initialization observation.
	firstWait = `{"jsonrpc":"2.0","id":"wait-1","method":"tools/call","params":{"name":"subagent_wait"}}`

	// firstProgress is emitted on GET only if that stream is attached when wait arrives.
	firstProgress = `{"jsonrpc":"2.0","method":"notifications/progress","params":{"progress":1,"progressToken":"first"}}`

	// heldString and heldNumber are simultaneous calls of different ID types.
	heldString = `{"jsonrpc":"2.0","id":` + heldStringID + `,"method":"tools/call","params":{"name":"subagent_wait"}}`
	heldNumber = `{"jsonrpc":"2.0","id":` + heldNumberID + `,"method":"tools/call","params":{"name":"subagent_wait"}}`

	// heldStringID and heldNumberID are the exact JSON tokens expected on cancellation.
	heldStringID = `"held"`
	heldNumberID = `9007199254740993`
)

// TestDisconnectCancelsOutstandingCalls checks exact-ID cancellation before DELETE even when one notification fails.
func TestDisconnectCancelsOutstandingCalls(t *testing.T) {
	t.Parallel()

	// Arrange admitted calls that stay pending until their POST contexts close.
	admitted := make(chan struct{}, 2)
	cancels := make(chan string, 2)
	answerCancels := make(chan struct{})
	hungCancelClosed := make(chan struct{})
	deleted := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, []string{"Bearer subfleet-bridge"}, r.Header.Values("Authorization"))
		assert.Equal(t, []string{"sf-77"}, r.Header.Values("X-Subfleet-Session-Id"))
		switch r.Method {
		case http.MethodGet:
			w.WriteHeader(http.StatusMethodNotAllowed)
		case http.MethodDelete:
			assertSessionHeaders(t, r)
			deleted <- struct{}{}
			w.WriteHeader(http.StatusNoContent)
		case http.MethodPost:
			req := readLifetimeRequest(t, w, r)
			if req == nil || answerLifetimeSetup(t, w, r, req) {
				return
			}
			if req.Method == "tools/call" && (req.ID.Raw() == "held" || req.ID.Raw() == int64(9007199254740993)) {
				assert.JSONEq(t, `{"name":"subagent_wait"}`, string(req.Params))
				admitted <- struct{}{}
				<-r.Context().Done()
			} else {
				id, ok := readCancelID(t, req)
				if !ok {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				cancels <- id
				select {
				case <-answerCancels:
					if id == heldStringID {
						http.Error(w, "fixture refused notification", http.StatusServiceUnavailable)
						return
					}
					<-r.Context().Done()
					close(hungCancelClosed)
				case <-r.Context().Done():
				}
			}
		}
	}))
	t.Cleanup(server.Close)
	h := startBridgeWithBudget(t, Options{
		Endpoint:       server.URL,
		SessionID:      mo.Some("sf-77"),
		ManagedProof:   mo.None[string](),
		ManagedByHooks: false,
	},
		deadlineTestBudget, deadlineTestHostTimeout)
	initializeLifetimePeer(t, h)
	// Act by sending both calls and waiting for their admission.
	h.send(t, heldString)
	h.send(t, heldNumber)
	observe(t, h.ctx, admitted)
	observe(t, h.ctx, admitted)

	// Act by closing stdin without sending any cancellation, then withholding both notification replies.
	require.NoError(t, h.input.Close())
	var ids []string
	for range 2 {
		select {
		case id := <-cancels:
			ids = append(ids, id)
		case <-deleted:
			t.Fatal("DELETE arrived before both abandoned calls were canceled")
		case <-h.ctx.Done():
			t.Fatal("the two cancellation POSTs did not proceed together")
		}
	}
	// Assert that both cancellations reach HTTP concurrently and keep the original string and precise integer IDs.
	require.ElementsMatch(t, []string{heldStringID, heldNumberID}, ids)
	// Act by letting one cancellation fail with 503 while the other withholds its headers.
	close(answerCancels)
	// Assert that the hung cancellation is abandoned by the shared deadline.
	observe(t, h.ctx, hungCancelClosed)
	// Assert that a separate DELETE attempt still reaches the daemon and the bridge exits normally.
	observe(t, h.ctx, deleted)
	require.NoError(t, bridgeResult(t, h))
}

// TestFirstWaitAfterGETAdmission checks that the first wait cannot reach the daemon before GET has headers.
func TestFirstWaitAfterGETAdmission(t *testing.T) {
	t.Parallel()

	// Arrange a GET that withholds headers and a wait whose first progress can go only to an attached stream.
	getArrived := make(chan struct{})
	attach := make(chan struct{})
	attached := make(chan struct{})
	earlyWait := make(chan struct{})
	progress := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			assertSessionHeaders(t, r)
			close(getArrived)
			select {
			case <-attach:
			case <-r.Context().Done():
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			close(attached)
			_ = http.NewResponseController(w).Flush()
			select {
			case <-progress:
				_, _ = fmt.Fprintf(w, "data: %s\n\n", firstProgress)
				_ = http.NewResponseController(w).Flush()
			case <-r.Context().Done():
			}
		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case http.MethodPost:
			req := readLifetimeRequest(t, w, r)
			if req == nil || answerLifetimeSetup(t, w, r, req) {
				return
			}
			if req.Method != "tools/call" || req.ID.Raw() != "wait-1" {
				t.Errorf("unexpected POST method %q with ID %v", req.Method, req.ID.Raw())
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			assert.JSONEq(t, `{"name":"subagent_wait"}`, string(req.Params))
			select {
			case <-attached:
				close(progress)
			default:
				close(earlyWait)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":"wait-1","result":{}}`)
		}
	}))
	t.Cleanup(server.Close)
	h := startBridge(t, Options{
		Endpoint:       server.URL,
		SessionID:      mo.None[string](),
		ManagedProof:   mo.None[string](),
		ManagedByHooks: false,
	})
	initializeLifetimePeer(t, h)
	observe(t, h.ctx, getArrived)

	// Act by sending the first wait while the fixture withholds GET headers.
	h.send(t, firstWait)
	// Assert that no POST arrives during the controlled non-admission interval.
	held, release := context.WithTimeout(h.ctx, 250*time.Millisecond)
	defer release()
	select {
	case <-earlyWait:
		t.Fatal("first wait reached the daemon before the standalone GET attached")
	case <-held.Done():
		require.ErrorIs(t, held.Err(), context.DeadlineExceeded)
	}

	// Act by flushing only the GET headers; the stream sends no event until wait arrives.
	close(attach)
	// Assert that the first progress and the original JSON reply both arrive (in either order).
	progressFrame, replyFrame := h.read(t), h.read(t)
	if _, ok := progressFrame.(*jsonrpc.Response); ok {
		progressFrame, replyFrame = replyFrame, progressFrame
	}
	notification, ok := progressFrame.(*jsonrpc.Request)
	require.True(t, ok)
	require.False(t, notification.IsCall())
	require.Equal(t, "notifications/progress", notification.Method)
	require.JSONEq(t, `{"progress":1,"progressToken":"first"}`, string(notification.Params))
	reply, ok := replyFrame.(*jsonrpc.Response)
	require.True(t, ok)
	require.Equal(t, "wait-1", reply.ID.Raw())
	require.NoError(t, reply.Error)
	require.JSONEq(t, `{}`, string(reply.Result))
	require.NoError(t, h.input.Close())
	require.NoError(t, bridgeResult(t, h))
}

// TestGETHeaderTimeout checks that hung response headers fail the first call without timing out an admitted stream.
//
//nolint:paralleltest // Observe the bridge's process-wide diagnostic sink.
func TestGETHeaderTimeout(t *testing.T) {
	diagnostics := captureDiagnostics(t)

	// Arrange one admitted stream and another GET that never sends headers.
	const liveSession = "sf-2"
	liveReady := make(chan struct{})
	liveEmit := make(chan struct{})
	started := make(chan struct{})
	closed := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			if r.Header.Get("X-Subfleet-Session-Id") == liveSession {
				w.Header().Set("Content-Type", "text/event-stream")
				_ = http.NewResponseController(w).Flush()
				close(liveReady)
				select {
				case <-liveEmit:
					_, _ = fmt.Fprintf(w, "data: %s\n\n", firstProgress)
				case <-r.Context().Done():
				}
				return
			}
			close(started)
			<-r.Context().Done()
			close(closed)
		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case http.MethodPost:
			if req := readLifetimeRequest(t, w, r); req != nil && !answerLifetimeSetup(t, w, r, req) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":"wait-1","result":{"forwarded":true}}`)
			}
		}
	}))
	t.Cleanup(server.Close)
	live := startBridgeWithBudget(t, Options{
		Endpoint:       server.URL,
		SessionID:      mo.Some(liveSession),
		ManagedProof:   mo.None[string](),
		ManagedByHooks: false,
	},
		deadlineTestBudget, deadlineTestHostTimeout)
	initializeLifetimePeer(t, live)
	observe(t, live.ctx, liveReady)
	h := startBridgeWithBudget(t, Options{
		Endpoint:       server.URL,
		SessionID:      mo.None[string](),
		ManagedProof:   mo.None[string](),
		ManagedByHooks: false,
	},
		deadlineTestBudget, deadlineTestHostTimeout)
	initializeLifetimePeer(t, h)
	observe(t, h.ctx, started)

	// Act by submitting the first wait while the second GET has no headers.
	h.send(t, firstWait)
	// Assert that the wait receives its own transport error and the hung GET is canceled.
	assertRPCFailure(t, h, diagnostics, "wait-1", context.DeadlineExceeded.Error())
	observe(t, h.ctx, closed)

	// Act by sending progress on the older stream after the second stream's setup deadline expires.
	close(liveEmit)
	// Assert that the admitted stream remains readable beyond one establishment budget.
	require.JSONEq(t, firstProgress, live.receive(t))
	require.NoError(t, h.input.Close())
	require.NoError(t, live.input.Close())
	require.NoError(t, bridgeResult(t, h))
	require.NoError(t, bridgeResult(t, live))
}

// TestGETAdmissionError checks that a successful HTTP status alone does not admit a non-SSE GET.
//
//nolint:paralleltest // Observe the bridge's process-wide diagnostic sink.
func TestGETAdmissionError(t *testing.T) {
	diagnostics := captureDiagnostics(t)

	// Arrange a fixture that replies to GET with the wrong media type.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, "not an event stream")
		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case http.MethodPost:
			if req := readLifetimeRequest(t, w, r); req != nil && !answerLifetimeSetup(t, w, r, req) {
				t.Error("ordinary POST reached the daemon after GET admission failed")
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
	initializeLifetimePeer(t, h)

	// Act by sending the first wait after the handshake.
	h.send(t, firstWait)
	// Assert the wait keeps its ID and the operator can diagnose the failed GET.
	assertRPCFailure(t, h, diagnostics, "wait-1", `MCP GET returned unsupported content type "text/plain"`)
	require.NoError(t, h.input.Close())
	require.NoError(t, bridgeResult(t, h))
}

// readLifetimeRequest accepts a JSON-RPC request or notification from a lifetime fixture POST.
func readLifetimeRequest(t *testing.T, w http.ResponseWriter, r *http.Request) *jsonrpc.Request {
	t.Helper()
	req, ok := readFixturePOST(t, r).(*jsonrpc.Request)
	if !ok {
		t.Error("expected a JSON-RPC request or notification")
		w.WriteHeader(http.StatusBadRequest)
		return nil
	}
	return req
}

// answerLifetimeSetup supplies the same MCP session negotiation to the lifetime tests.
func answerLifetimeSetup(t *testing.T, w http.ResponseWriter, r *http.Request, req *jsonrpc.Request) bool {
	t.Helper()
	if req.Method == "initialize" && req.ID.Raw() == "setup" {
		assert.Empty(t, req.Params)
		w.Header().Set("Mcp-Session-Id", "fixture-session")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, lifetimeResult)
		return true
	}
	assertSessionHeaders(t, r)
	if req.Method == "notifications/initialized" && !req.IsCall() {
		assert.Empty(t, req.Params)
		w.WriteHeader(http.StatusAccepted)
		return true
	}
	return false
}

// initializeLifetimePeer runs the fixture handshake without waiting for any stream event.
func initializeLifetimePeer(t *testing.T, h bridgePeer) {
	t.Helper()
	h.send(t, lifetimeInitialize)
	require.JSONEq(t, lifetimeResult, h.receive(t))
	h.send(t, lifetimeInitialized)
}

// readCancelID extracts the cancellation's raw JSON ID for comparison with the fixture tokens.
func readCancelID(t *testing.T, req *jsonrpc.Request) (string, bool) {
	t.Helper()
	if req.IsCall() || req.Method != cancelMethod {
		t.Errorf("expected an MCP cancellation notification, got method %q with ID %v", req.Method, req.ID.Raw())
		return "", false
	}
	var params struct {
		RequestID jsontext.Value `json:"requestId"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		t.Error(err)
		return "", false
	}
	kind := params.RequestID.Kind()
	if kind != jsontext.KindString && kind != jsontext.KindNumber {
		t.Errorf("invalid cancellation ID %q", params.RequestID)
		return "", false
	}
	return string(params.RequestID), true
}
