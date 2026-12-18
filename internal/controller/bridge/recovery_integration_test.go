//go:build integration

package bridge_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/samber/mo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestUnknownSessionReinitializesAndPreservesStream checks full upstream session recovery after a restart.
func TestUnknownSessionReinitializesAndPreservesStream(t *testing.T) {
	t.Parallel()

	// Arrange a fixture that invalidates the first session, emits progress on the replacement GET, and tracks DELETE.
	const (
		initParams  = `{"protocolVersion":"2025-11-25","clientInfo":{"name":"host","version":"1.0"}}`
		initFrame   = `{"jsonrpc":"2.0","id":"init-1","method":"initialize","params":` + initParams + `}`
		initialized = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
		waitFrame   = `{"jsonrpc":"2.0","id":"call-1","method":"tools/call","params":{"name":"subagent_wait"}}`
		cancelFrame = `{"jsonrpc":"2.0","method":"notifications/cancelled",` + //nolint:misspell // MCP defines this spelling.
			`"params":{"requestId":"call-1","reason":"done"}}`
		progressFrame = `{"jsonrpc":"2.0","method":"notifications/progress","params":{"progress":1,"progressToken":"tok-1"}}`
	)
	var mu sync.Mutex
	activeSession := ""
	initCount := 0
	initializedCount := 0
	waitAttempts := 0
	emitProgress := make(chan struct{}, 1)
	firstStreamReady := make(chan struct{})
	firstStreamRelease := make(chan struct{})
	secondStreamReady := make(chan struct{})
	canceled := make(chan struct{})
	deletedSessions := make(chan string, 2)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Empty(t, r.URL.RawQuery)
		assert.Equal(t, []string{"Bearer subfleet-bridge"}, r.Header.Values("Authorization"))
		assert.Equal(t, []string{"sf-77"}, r.Header.Values("X-Subfleet-Session-Id"))
		assert.Empty(t, r.Header.Get("X-Subfleet-Caller"))
		assert.Empty(t, r.Header.Get("X-Subfleet-Depth"))
		switch r.Method {
		case http.MethodGet:
			sessionID := r.Header.Get("Mcp-Session-Id")
			mu.Lock()
			current := activeSession
			mu.Unlock()
			if sessionID != current {
				http.Error(w, "session not found", http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_ = http.NewResponseController(w).Flush()
			if sessionID == "session-1" {
				close(firstStreamReady)
				select {
				case <-firstStreamRelease:
				case <-r.Context().Done():
				}
				return
			}
			close(secondStreamReady)
			select {
			case <-emitProgress:
				_, _ = fmt.Fprintf(w, "data: %s\n\n", progressFrame)
				_ = http.NewResponseController(w).Flush()
				<-r.Context().Done()
			case <-r.Context().Done():
			}
		case http.MethodDelete:
			deletedSessions <- r.Header.Get("Mcp-Session-Id")
			w.WriteHeader(http.StatusNoContent)
		case http.MethodPost:
			req, ok := readFixturePOST(t, r).(*jsonrpc.Request)
			if !ok {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if req.Method == "initialize" {
				assert.Empty(t, r.Header.Get("Mcp-Session-Id"))
				assert.Empty(t, r.Header.Get("Mcp-Protocol-Version"))
				assert.JSONEq(t, initParams, string(req.Params))
				mu.Lock()
				initCount++
				id := fmt.Sprintf("session-%d", initCount)
				activeSession = id
				mu.Unlock()
				w.Header().Set("Mcp-Session-Id", id)
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprintf(
					w,
					`{"jsonrpc":"2.0","id":"init-1","result":{"protocolVersion":"2025-06-18"}}`,
				)
				return
			}
			sessionID := r.Header.Get("Mcp-Session-Id")
			mu.Lock()
			current := activeSession
			mu.Unlock()
			if sessionID != current {
				http.Error(w, "session not found", http.StatusNotFound)
				return
			}
			assert.Equal(t, "2025-06-18", r.Header.Get("Mcp-Protocol-Version"))
			switch req.Method {
			case "notifications/initialized":
				mu.Lock()
				initializedCount++
				mu.Unlock()
				w.WriteHeader(http.StatusAccepted)
			case "tools/call":
				mu.Lock()
				waitAttempts++
				mu.Unlock()
				assert.Equal(t, "session-2", sessionID)
				select {
				case emitProgress <- struct{}{}:
				case <-r.Context().Done():
				}
				select {
				case <-canceled:
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":"call-1","result":{"recovered":true}}`)
				case <-r.Context().Done():
				}
			case cancelMethod:
				assert.Equal(t, "session-2", sessionID)
				close(canceled)
				w.WriteHeader(http.StatusAccepted)
			default:
				w.WriteHeader(http.StatusBadRequest)
			}
		}
	}))
	t.Cleanup(server.Close)
	h := startBridge(t, Options{
		Endpoint:       server.URL,
		SessionID:      mo.Some("sf-77"),
		ManagedProof:   mo.None[string](),
		ManagedByHooks: false,
	})

	// Act by completing the initial handshake and waiting for the first GET stream.
	h.send(t, initFrame)
	require.JSONEq(t, `{"jsonrpc":"2.0","id":"init-1","result":{"protocolVersion":"2025-06-18"}}`, h.receive(t))
	h.send(t, initialized)
	observe(t, h.ctx, firstStreamReady)

	// Arrange a simulated daemon restart that drops session-1 and closes its GET stream.
	mu.Lock()
	activeSession = ""
	mu.Unlock()
	close(firstStreamRelease)

	// Act by sending a new call on the still-open stdio connection.
	h.send(t, waitFrame)
	observe(t, h.ctx, secondStreamReady)
	// Assert that progress arrives over the reestablished GET stream.
	require.JSONEq(t, progressFrame, h.receive(t))

	// Act by sending a cancellation notification for the recovered call.
	h.send(t, cancelFrame)
	// Assert that the recovered call returns its response correlated to the original ID.
	require.JSONEq(t, `{"jsonrpc":"2.0","id":"call-1","result":{"recovered":true}}`, h.receive(t))

	// Act by disconnecting the host and asserting DELETE targets the replacement session.
	require.NoError(t, h.input.Close())
	require.NoError(t, bridgeResult(t, h))
	select {
	case deleted := <-deletedSessions:
		require.Equal(t, "session-2", deleted)
	default:
		t.Fatal("expected DELETE for replacement session")
	}
	mu.Lock()
	assert.Equal(t, 2, initCount)
	assert.Equal(t, 2, initializedCount)
	assert.Equal(t, 1, waitAttempts)
	mu.Unlock()
}

// TestUnknownSessionCoordinatesConcurrentCalls verifies overlapping stale-session calls share one replacement session.
func TestUnknownSessionCoordinatesConcurrentCalls(t *testing.T) {
	t.Parallel()

	// Arrange a fixture that gates two stale-session 404 responses so both callers enter recovery together.
	var (
		mu            sync.Mutex
		activeSession string
		initCount     atomic.Int32
		staleHits     atomic.Int32
		bothSawStale  = make(chan struct{})
		releaseStale  = make(chan struct{})
		callAttempts  = map[any]int{}
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			w.WriteHeader(http.StatusMethodNotAllowed)
		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case http.MethodPost:
			req, ok := readFixturePOST(t, r).(*jsonrpc.Request)
			if !ok {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if req.Method == "initialize" {
				n := initCount.Add(1)
				id := fmt.Sprintf("session-%d", n)
				mu.Lock()
				activeSession = id
				mu.Unlock()
				w.Header().Set("Mcp-Session-Id", id)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18"}}`)
				return
			}
			sessionID := r.Header.Get("Mcp-Session-Id")
			mu.Lock()
			current := activeSession
			mu.Unlock()
			if sessionID != current {
				if staleHits.Add(1) == 2 {
					close(bothSawStale)
				}
				select {
				case <-releaseStale:
				case <-r.Context().Done():
				}
				http.Error(w, "session not found", http.StatusNotFound)
				return
			}
			if req.Method == "notifications/initialized" {
				w.WriteHeader(http.StatusAccepted)
				return
			}
			mu.Lock()
			callAttempts[req.ID.Raw()]++
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%q,"result":{"session":%q}}`, req.ID.Raw(), sessionID)
		}
	}))
	t.Cleanup(server.Close)
	h := startBridge(t, Options{
		Endpoint:       server.URL,
		SessionID:      mo.None[string](),
		ManagedProof:   mo.None[string](),
		ManagedByHooks: false,
	})

	// Act by completing the initial handshake and invalidating session-1.
	h.send(t, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}`)
	require.JSONEq(t, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18"}}`, h.receive(t))
	h.send(t, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	h.send(t, `{"jsonrpc":"2.0","id":"warmup","method":"ping"}`)
	require.JSONEq(t, `{"jsonrpc":"2.0","id":"warmup","result":{"session":"session-1"}}`, h.receive(t))

	mu.Lock()
	activeSession = ""
	mu.Unlock()

	// Act by issuing two concurrent calls against the invalidated session.
	h.send(t, `{"jsonrpc":"2.0","id":"first","method":"tools/call","params":{"name":"subagent_status"}}`)
	h.send(t, `{"jsonrpc":"2.0","id":"second","method":"tools/call","params":{"name":"init"}}`)
	observe(t, h.ctx, bothSawStale)
	close(releaseStale)

	// Assert that both calls receive their correlated replies over the single replacement session.
	replies := map[string]string{}
	for range 2 {
		msg := h.read(t)
		resp, ok := msg.(*jsonrpc.Response)
		require.True(t, ok)
		require.NoError(t, resp.Error)
		replies[fmt.Sprint(resp.ID.Raw())] = string(resp.Result)
	}
	require.JSONEq(t, `{"session":"session-2"}`, replies["first"])
	require.JSONEq(t, `{"session":"session-2"}`, replies["second"])
	require.Equal(t, int32(2), initCount.Load())
	mu.Lock()
	assert.Equal(t, 1, callAttempts["first"])
	assert.Equal(t, 1, callAttempts["second"])
	mu.Unlock()

	require.NoError(t, h.input.Close())
	require.NoError(t, bridgeResult(t, h))
}

// TestNonUnknownSessionErrorsDoNotReplay ensures generic 404s, 503s, and disconnects never trigger recovery or replay.
func TestNonUnknownSessionErrorsDoNotReplay(t *testing.T) {
	t.Parallel()

	// Arrange a fixture that returns non-unknown-session errors and counts every POST attempt per method.
	var (
		mu       sync.Mutex
		initCnt  int
		attempts = map[string]int{}
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			w.WriteHeader(http.StatusMethodNotAllowed)
		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case http.MethodPost:
			req, ok := readFixturePOST(t, r).(*jsonrpc.Request)
			if !ok {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if req.Method == "initialize" {
				mu.Lock()
				initCnt++
				mu.Unlock()
				w.Header().Set("Mcp-Session-Id", "session-1")
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18"}}`)
				return
			}
			if req.Method == "notifications/initialized" {
				w.WriteHeader(http.StatusAccepted)
				return
			}
			mu.Lock()
			attempts[req.Method]++
			mu.Unlock()
			switch req.Method {
			case "generic-404":
				http.NotFound(w, r)
			case "closing-404":
				http.Error(w, "session is closing", http.StatusNotFound)
			case "json-404":
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusNotFound)
				_, _ = io.WriteString(w, `{"error":"session not found"}`)
			case "shutting-down":
				http.Error(w, "daemon is shutting down", http.StatusServiceUnavailable)
			case "drop":
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Content-Length", "100")
				_, _ = io.WriteString(w, "{")
			default:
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

	// Act by completing the handshake and sending each non-recoverable failure case.
	h.send(t, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}`)
	require.JSONEq(t, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18"}}`, h.receive(t))
	h.send(t, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)

	for _, method := range []string{"generic-404", "closing-404", "json-404", "shutting-down", "drop"} {
		h.send(t, fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"method":%q}`, method, method))
		resp, ok := h.read(t).(*jsonrpc.Response)
		require.True(t, ok)
		require.Equal(t, method, resp.ID.Raw())
		require.Error(t, resp.Error)
	}

	// Assert that none of those failures triggered reinitialization or a replay.
	require.NoError(t, h.input.Close())
	require.NoError(t, bridgeResult(t, h))
	mu.Lock()
	assert.Equal(t, 1, initCnt)
	for _, method := range []string{"generic-404", "closing-404", "json-404", "shutting-down", "drop"} {
		assert.Equal(t, 1, attempts[method], "method %s must not be replayed", method)
	}
	mu.Unlock()
}

// TestUnknownSessionDuringAdmission recovers if the daemon restarts between initialize and notifications/initialized.
func TestUnknownSessionDuringAdmission(t *testing.T) {
	t.Parallel()

	// Arrange a fixture that invalidates session-1 before notifications/initialized arrives.
	var (
		mu            sync.Mutex
		activeSession string
		initCount     int
	)
	streamReady := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			sessionID := r.Header.Get("Mcp-Session-Id")
			mu.Lock()
			current := activeSession
			mu.Unlock()
			if sessionID != current {
				http.Error(w, "session not found", http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_ = http.NewResponseController(w).Flush()
			close(streamReady)
			<-r.Context().Done()
		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case http.MethodPost:
			req, ok := readFixturePOST(t, r).(*jsonrpc.Request)
			if !ok {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if req.Method == "initialize" {
				mu.Lock()
				initCount++
				id := fmt.Sprintf("session-%d", initCount)
				activeSession = id
				mu.Unlock()
				w.Header().Set("Mcp-Session-Id", id)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18"}}`)
				return
			}
			sessionID := r.Header.Get("Mcp-Session-Id")
			mu.Lock()
			current := activeSession
			mu.Unlock()
			if sessionID != current {
				http.Error(w, "session not found", http.StatusNotFound)
				return
			}
			if req.Method == "notifications/initialized" {
				w.WriteHeader(http.StatusAccepted)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":"after-admit","result":{"session":%q}}`, sessionID)
		}
	}))
	t.Cleanup(server.Close)
	h := startBridge(t, Options{
		Endpoint:       server.URL,
		SessionID:      mo.None[string](),
		ManagedProof:   mo.None[string](),
		ManagedByHooks: false,
	})

	// Act by initializing, invalidating session-1, and then sending notifications/initialized.
	h.send(t, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}`)
	require.JSONEq(t, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18"}}`, h.receive(t))

	mu.Lock()
	activeSession = ""
	mu.Unlock()

	h.send(t, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	observe(t, h.ctx, streamReady)

	// Assert that a subsequent call succeeds on session-2.
	h.send(t, `{"jsonrpc":"2.0","id":"after-admit","method":"ping"}`)
	require.JSONEq(t, `{"jsonrpc":"2.0","id":"after-admit","result":{"session":"session-2"}}`, h.receive(t))

	require.NoError(t, h.input.Close())
	require.NoError(t, bridgeResult(t, h))
}

// TestFailedRecoveryCleansUpAndAllowsLaterRecovery checks cleanup of a partially initialized replacement session.
func TestFailedRecoveryCleansUpAndAllowsLaterRecovery(t *testing.T) {
	t.Parallel()

	// Arrange a fixture where the first recovery fails at notifications/initialized and the second succeeds.
	var (
		mu             sync.Mutex
		activeSession  string
		initCount      int
		failNextAdmit  = false
		deletedSession = make(chan string, 4)
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			w.WriteHeader(http.StatusMethodNotAllowed)
		case http.MethodDelete:
			deletedSession <- r.Header.Get("Mcp-Session-Id")
			w.WriteHeader(http.StatusNoContent)
		case http.MethodPost:
			req, ok := readFixturePOST(t, r).(*jsonrpc.Request)
			if !ok {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if req.Method == "initialize" {
				mu.Lock()
				initCount++
				id := fmt.Sprintf("session-%d", initCount)
				activeSession = id
				mu.Unlock()
				w.Header().Set("Mcp-Session-Id", id)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18"}}`)
				return
			}
			sessionID := r.Header.Get("Mcp-Session-Id")
			mu.Lock()
			current := activeSession
			shouldFail := failNextAdmit
			mu.Unlock()
			if sessionID != current {
				http.Error(w, "session not found", http.StatusNotFound)
				return
			}
			if req.Method == "notifications/initialized" {
				if shouldFail {
					mu.Lock()
					failNextAdmit = false
					activeSession = ""
					mu.Unlock()
					http.Error(w, "daemon restarting", http.StatusServiceUnavailable)
					return
				}
				w.WriteHeader(http.StatusAccepted)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%q,"result":{"session":%q}}`, req.ID.Raw(), sessionID)
		}
	}))
	t.Cleanup(server.Close)
	h := startBridge(t, Options{
		Endpoint:       server.URL,
		SessionID:      mo.None[string](),
		ManagedProof:   mo.None[string](),
		ManagedByHooks: false,
	})

	// Act by completing the handshake, invalidating session-1, and making the first recovery fail at admission.
	h.send(t, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}`)
	require.JSONEq(t, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18"}}`, h.receive(t))
	h.send(t, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	h.send(t, `{"jsonrpc":"2.0","id":"warmup","method":"ping"}`)
	require.JSONEq(t, `{"jsonrpc":"2.0","id":"warmup","result":{"session":"session-1"}}`, h.receive(t))

	mu.Lock()
	activeSession = ""
	failNextAdmit = true
	mu.Unlock()

	// Act by sending a call whose recovery attempt fails at notifications/initialized.
	h.send(t, `{"jsonrpc":"2.0","id":"fail-once","method":"ping"}`)
	failedResp, ok := h.read(t).(*jsonrpc.Response)
	require.True(t, ok)
	require.Equal(t, "fail-once", failedResp.ID.Raw())
	require.Error(t, failedResp.Error)
	// Assert that the partially initialized session-2 was deleted.
	select {
	case deleted := <-deletedSession:
		require.Equal(t, "session-2", deleted)
	case <-h.ctx.Done():
		t.Fatal(h.ctx.Err())
	}

	// Act by sending a later call once the daemon is healthy again.
	h.send(t, `{"jsonrpc":"2.0","id":"succeed-next","method":"ping"}`)
	// Assert that the bridge recovers to session-3 and succeeds.
	require.JSONEq(t, `{"jsonrpc":"2.0","id":"succeed-next","result":{"session":"session-3"}}`, h.receive(t))

	require.NoError(t, h.input.Close())
	require.NoError(t, bridgeResult(t, h))
}
