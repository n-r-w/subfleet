//go:build integration

package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	httpcontroller "github.com/n-r-w/subfleet/internal/controller/http"
	"github.com/n-r-w/subfleet/internal/domain/config"
)

// TestReloadReplySurvivesHTTPGrace verifies an actual admitted reload can reply after unrelated transport teardown.
func TestReloadReplySurvivesHTTPGrace(t *testing.T) {
	t.Parallel()
	// Arrange an HTTP listener with a held reload loader and a non-cooperating ordinary request.
	ctx, expire := context.WithTimeout(t.Context(), 30*time.Second)
	defer expire()
	path := filepath.Join(t.TempDir(), "subfleet.yaml")
	require.NoError(t, os.WriteFile(path, []byte("server: {port: 0, state_dir: state}\n"), 0o600))
	initial, err := LoadConfig(path)
	require.NoError(t, err)
	loading, ordinaryEntered := make(chan struct{}), make(chan struct{})
	reloadRelease, ordinaryRelease := make(chan struct{}), make(chan struct{})
	releaseReload := sync.OnceFunc(func() { close(reloadRelease) })
	releaseOrdinary := sync.OnceFunc(func() { close(ordinaryRelease) })
	stateSeed.Copy(t, initial.StateDir)
	daemon, err := New(ctx, initial, func() (config.Config, error) {
		close(loading)
		select {
		case <-reloadRelease:
			return LoadConfig(path)
		case <-ctx.Done():
			return config.Config{}, ctx.Err()
		}
	}, new(slog.LevelVar), "test")
	require.NoError(t, err)
	defer func() {
		require.NoError(t, daemon.memory.Close(context.WithoutCancel(ctx)))
		daemon.memoryHTTP.CloseIdleConnections()
		require.NoError(t, daemon.memoryDB.Close())
		require.NoError(t, daemon.db.Close())
	}()
	admission, closeAdmission := context.WithCancel(ctx)
	const ordinary = "/ordinary"
	runtime := newHTTPRuntime(admission, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == ordinary {
			close(ordinaryEntered)
			<-ordinaryRelease
			return
		}
		daemon.http.ServeHTTP(w, r)
	}), reloadReplyTimeout)
	served := make(chan error, 1)
	go func() { served <- runtime.server.Serve(daemon.listener) }()
	defer func() {
		closeAdmission()
		releaseOrdinary()
		releaseReload()
		require.NoError(t, runtime.server.Close())
		require.ErrorIs(t, <-served, http.ErrServerClosed)
		daemon.daemon.BeginShutdown()
		require.NoError(t, daemon.daemon.Close(context.WithoutCancel(ctx)))
	}()
	base := "http://" + daemon.Addr()
	client, err := operator.NewClientWithResponses(base)
	require.NoError(t, err)
	ordinaryDone := make(chan error, 1)
	go func() {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+ordinary, http.NoBody)
		if err != nil {
			ordinaryDone <- err
			return
		}
		reply, err := http.DefaultClient.Do(req)
		if reply != nil {
			err = errors.Join(err, reply.Body.Close())
		}
		ordinaryDone <- err
	}()
	type result struct {
		reply *operator.PostReloadResponse
		err   error
	}
	reloaded := make(chan result, 1)
	go func() {
		reply, err := client.PostReloadWithResponse(ctx)
		reloaded <- result{
			reply: reply,
			err:   err,
		}
	}()
	for _, entered := range []<-chan struct{}{ordinaryEntered, loading} {
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal("an HTTP request did not reach its admission point")
		}
	}

	// Act by waiting for forced ordinary teardown before allowing reload computation to finish.
	daemon.daemon.BeginShutdown()
	closeAdmission()
	drained := make(chan error, 1)
	go func() { drained <- runtime.shutdown(ctx, 25*time.Millisecond) }()
	select {
	case err := <-ordinaryDone:
		require.Error(t, err)
		require.NoError(t, ctx.Err(), "ordinary transport should close before the test deadline")
	case <-ctx.Done():
		t.Fatal("ordinary request was not disconnected after grace")
	}
	releaseReload()

	// Assert the reading reload client has its reply without letting the ordinary handler return first.
	select {
	case result := <-reloaded:
		require.NoError(t, result.err)
		require.Equal(t, http.StatusOK, result.reply.StatusCode())
		require.NotNil(t, result.reply.JSON200)
		require.True(t, bool(result.reply.JSON200.Applied))
	case <-ctx.Done():
		t.Fatal("admitted reload did not flush")
	}
	select {
	case err := <-drained:
		require.NoError(t, err)
	case <-ctx.Done():
		t.Fatal("HTTP teardown waited for the unrelated handler")
	}
}

// TestReloadReplyWriteIsBounded verifies a client that stops reading cannot pin the protected connection.
func TestReloadReplyWriteIsBounded(t *testing.T) {
	t.Parallel()
	// Arrange a TCP client with no reader and buffers too small to hold the response.
	ctx, expire := context.WithTimeout(t.Context(), 15*time.Second)
	defer expire()
	listener, err := listen(ctx, listenerNetwork, "127.0.0.1:0")
	require.NoError(t, err)
	const bufferSize = 4096
	const replySize = 1 << 20
	entered, write := make(chan error, 1), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(write) })
	body := strings.Repeat("x", replySize)
	runtime := newHTTPRuntime(ctx, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn := r.Context().Value(httpConnKey{}).(*net.TCPConn)
		entered <- conn.SetWriteBuffer(bufferSize)
		<-write
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(body))
	}), 50*time.Millisecond)
	served := make(chan error, 1)
	go func() { served <- runtime.server.Serve(listener) }()
	defer func() {
		unblock()
		require.NoError(t, runtime.server.Close())
		require.ErrorIs(t, <-served, http.ErrServerClosed)
	}()
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, listenerNetwork, listener.Addr().String())
	require.NoError(t, err)
	defer func() { require.NoError(t, conn.Close()) }()
	require.NoError(t, conn.(*net.TCPConn).SetReadBuffer(bufferSize))
	_, err = fmt.Fprintf(conn, "POST %s HTTP/1.1\r\nHost: %s\r\nContent-Length: 0\r\n\r\n",
		httpcontroller.ReloadPath, listener.Addr())
	require.NoError(t, err)
	select {
	case err := <-entered:
		require.NoError(t, err)
	case <-ctx.Done():
		t.Fatal("reload request did not reach the handler")
	}

	// Act by shutting down without reading any response from the client socket.
	drained := make(chan error, 1)
	go func() { drained <- runtime.shutdown(ctx, 10*time.Millisecond) }()
	unblock()

	// Assert HTTP teardown finishes without a client read or disconnect.
	select {
	case err := <-drained:
		require.NoError(t, err)
		require.NoError(t, ctx.Err())
	case <-ctx.Done():
		t.Fatal("reload reply outlived its write budget")
	}
}

// TestReloadReplyUnreadBodyIsBounded verifies a partially sent reload body cannot stall shutdown for ReadTimeout.
func TestReloadReplyUnreadBodyIsBounded(t *testing.T) {
	t.Parallel()
	// Arrange a reload handler that replies without reading an incomplete small request body.
	ctx, expire := context.WithTimeout(t.Context(), 15*time.Second)
	defer expire()
	listener, err := listen(ctx, listenerNetwork, "127.0.0.1:0")
	require.NoError(t, err)
	replied := make(chan struct{})
	runtime := newHTTPRuntime(ctx, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
		close(replied)
	}), 50*time.Millisecond)
	served := make(chan error, 1)
	go func() { served <- runtime.server.Serve(listener) }()
	defer func() {
		require.NoError(t, runtime.server.Close())
		require.ErrorIs(t, <-served, http.ErrServerClosed)
	}()
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, listenerNetwork, listener.Addr().String())
	require.NoError(t, err)
	defer func() { require.NoError(t, conn.Close()) }()
	_, err = fmt.Fprintf(conn, "POST %s HTTP/1.1\r\nHost: %s\r\nContent-Length: 2\r\n\r\n{",
		httpcontroller.ReloadPath, listener.Addr())
	require.NoError(t, err)
	select {
	case <-replied:
	case <-ctx.Done():
		t.Fatal("reload request did not reach the handler")
	}

	// Act by shutting down while the remaining declared request byte is never sent.
	drained := make(chan error, 1)
	go func() { drained <- runtime.shutdown(ctx, 10*time.Millisecond) }()

	// Assert HTTP teardown finishes within the reply timeout instead of waiting for ReadTimeout.
	select {
	case err := <-drained:
		require.NoError(t, err)
		require.NoError(t, ctx.Err())
	case <-ctx.Done():
		t.Fatal("reload shutdown waited beyond its reply budget on an unread body")
	}
}
