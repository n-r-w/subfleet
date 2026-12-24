package app

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
	"time"

	httpcontroller "github.com/n-r-w/subfleet/internal/controller/http"
)

// httpRuntime keeps reload replies on the HTTP listener while other transports drain.
type httpRuntime struct {
	// serving is closed once net/http owns the bound listener.
	serving chan struct{}
	// server is the underlying net/http server managed by this runtime.
	server *http.Server
	// mu guards conns and forced.
	mu sync.Mutex
	// conns tracks active connections; a non-nil channel marks an in-flight HTTP/1.x reload.
	conns map[net.Conn]chan struct{}
	// forced reports whether ordinary connections are being force-closed during shutdown.
	forced bool
}

// httpConnKey identifies the net/http connection behind one request.
type httpConnKey struct{}

// newHTTPRuntime applies the daemon's HTTP timeouts to its request handler.
func newHTTPRuntime(admission context.Context, handler http.Handler, replyTimeout time.Duration) *httpRuntime {
	h := &httpRuntime{
		server:  nil,
		serving: make(chan struct{}),
		mu:      sync.Mutex{},
		conns:   make(map[net.Conn]chan struct{}),
		forced:  false,
	}
	//nolint:exhaustruct_v5 // The remaining server settings use net/http defaults.
	h.server = &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost && r.URL.Path == httpcontroller.ReloadPath {
				conn, _ := r.Context().Value(httpConnKey{}).(net.Conn)
				if h.protectReload(conn) {
					w = reloadWriter{
						ResponseWriter: w,
						timeout:        replyTimeout,
					}
				}
			}
			handler.ServeHTTP(w, r)
		}),
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		IdleTimeout:       idleTimeout,
		BaseContext:       func(net.Listener) context.Context { close(h.serving); return admission },
		ConnContext: func(ctx context.Context, conn net.Conn) context.Context {
			return context.WithValue(ctx, httpConnKey{}, conn)
		},
		ConnState: h.trackConnection,
	}
	return h
}

// protectReload records a reload before it can enter the daemon's admission gate.
func (h *httpRuntime) protectReload(conn net.Conn) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, present := h.conns[conn]; h.forced || !present {
		return false
	}
	h.conns[conn] = make(chan struct{})
	return true
}

// trackConnection uses HTTP/1.x ConnState to release protection after server-side flush or connection teardown.
func (h *httpRuntime) trackConnection(conn net.Conn, state http.ConnState) {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch state {
	case http.StateNew:
		if h.forced {
			_ = conn.Close()
			return
		}
		h.conns[conn] = nil
	case http.StateIdle, http.StateClosed, http.StateHijacked:
		if done := h.conns[conn]; done != nil {
			close(done)
		}
		if state == http.StateIdle {
			h.conns[conn] = nil
		} else {
			delete(h.conns, conn)
		}
	case http.StateActive:
	}
}

// reloadWriter bounds socket writes when the generated response visitor starts writing its encoded reply.
type reloadWriter struct {
	http.ResponseWriter
	// timeout bounds the socket write deadline applied when headers are written.
	timeout time.Duration
}

var (
	_ http.ResponseWriter = reloadWriter{}
	_ io.Writer           = reloadWriter{}
)

// WriteHeader starts the socket write and unread-body drain deadlines once the reply begins.
func (w reloadWriter) WriteHeader(status int) {
	deadline := time.Now().Add(w.timeout)
	controller := http.NewResponseController(w.ResponseWriter)
	_ = controller.SetReadDeadline(deadline)
	_ = controller.SetWriteDeadline(deadline)
	w.ResponseWriter.WriteHeader(status)
}

// shutdown preserves protected HTTP/1.x connections through the reload reply's server-side write, not peer receipt.
func (h *httpRuntime) shutdown(ctx context.Context, grace time.Duration) error {
	drain, cancel := context.WithTimeout(context.WithoutCancel(ctx), grace)
	defer cancel()
	err := h.server.Shutdown(drain)
	if !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	pending, ordinaryErr := h.closeOrdinary()
	for _, done := range pending {
		<-done
	}
	return errors.Join(ordinaryErr, h.server.Close())
}

// closeOrdinary disconnects ordinary transports and returns the completion signals for protected connections.
func (h *httpRuntime) closeOrdinary() ([]<-chan struct{}, error) {
	h.mu.Lock()
	h.forced = true
	var pending []<-chan struct{}
	var ordinary []net.Conn
	for conn, done := range h.conns {
		if done == nil {
			ordinary = append(ordinary, conn)
		} else {
			pending = append(pending, done)
		}
	}
	h.mu.Unlock()
	var result error
	for _, conn := range ordinary {
		if err := conn.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			result = errors.Join(result, err)
		}
	}
	return pending, result
}
