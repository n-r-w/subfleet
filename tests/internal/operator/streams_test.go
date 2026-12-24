//go:build integration

package operator

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestNextRejectsSplitFrame verifies that fields separated by a blank line cannot form an event.
func TestNextRejectsSplitFrame(t *testing.T) {
	t.Parallel()
	for _, input := range []string{"id: 7\n\ndata: {}\n\n", "data: {}\n\nid: 7\n\n"} {
		// Arrange a reader with one event field per frame.
		reader := stream{
			reader: bufio.NewReader(strings.NewReader(input)),
			body:   nil,
			cancel: nil,
		}

		// Act by attempting to read an event.
		frame, err := reader.next()

		// Assert the first incomplete frame fails before it can borrow a field from the next one.
		require.Error(t, err)
		require.Nil(t, frame)
	}
}

// TestNextSkipsCommentFrames verifies that comments do not count as events or change their data.
func TestNextSkipsCommentFrames(t *testing.T) {
	t.Parallel()
	// Arrange an empty frame and a comment-only frame before a complete event.
	const input = "\n: keepalive\n\nid: 7\ndata: {\"seq\":7}\n\n"
	reader := stream{
		reader: bufio.NewReader(strings.NewReader(input)),
		body:   nil,
		cancel: nil,
	}

	// Act by reading the first event.
	frame, err := reader.next()

	// Assert the event retains its own ID and numeric data.
	require.NoError(t, err)
	require.Equal(t, map[string]any{"id": "7", "data": map[string]any{"seq": float64(7)}}, frame)
}

// TestNextReadsNamedFrame verifies that Web SSE invalidations need no cursor.
func TestNextReadsNamedFrame(t *testing.T) {
	t.Parallel()
	// Arrange a cursor-free named frame after the connection comment.
	const input = ": connected\n\nevent: tasks_deleted\ndata: {\"task_ids\":[\"orch-1\"]}\n\n"
	reader := stream{
		reader: bufio.NewReader(strings.NewReader(input)),
		body:   nil,
		cancel: nil,
	}

	// Act by reading the first event.
	frame, err := reader.next()

	// Assert the event name and deleted IDs survive decoding without an id field.
	require.NoError(t, err)
	require.Equal(
		t,
		map[string]any{"event": "tasks_deleted", "data": map[string]any{"task_ids": []any{"orch-1"}}},
		frame,
	)
}

// TestStreamsSurvivesOpenTimeoutAndBoundsStalledRead checks SSE stream lifetime vs per-read timeouts.
func TestStreamsSurvivesOpenTimeoutAndBoundsStalledRead(t *testing.T) {
	t.Parallel()

	// Arrange an SSE server that flushes headers immediately and emits one event only when released.
	const (
		streamName   = "live"
		streamPath   = "/stream"
		eventHeader  = "Content-Type"
		eventStream  = "text/event-stream"
		openTimeout  = 40 * time.Millisecond
		waitPastOpen = 90 * time.Millisecond
		readTimeout  = 40 * time.Millisecond
		framePayload = "id: 1\ndata: {\"ok\":true}\n\n"
	)
	emit := make(chan struct{})
	stopServer := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(eventHeader, eventStream)
		w.WriteHeader(http.StatusOK)
		rc := http.NewResponseController(w)
		_ = rc.Flush()
		select {
		case <-emit:
			_, _ = fmt.Fprint(w, framePayload)
			_ = rc.Flush()
		case <-r.Context().Done():
			return
		case <-stopServer:
			return
		}
		select {
		case <-r.Context().Done():
		case <-stopServer:
		}
	}))
	t.Cleanup(func() {
		close(stopServer)
		srv.Close()
	})
	streams := NewStreams()
	t.Cleanup(func() { require.NoError(t, streams.Close()) })

	// Act by opening the stream, waiting longer than openTimeout, reading one event, and then waiting on a silent stream.
	_, err := streams.openWithTimeout(t.Context(), srv.URL, OpenRequest{
		Name: streamName,
		Request: Request{
			Method:     http.MethodGet,
			Path:       streamPath,
			Task:       "",
			Part:       "",
			Item:       "",
			Project:    "",
			Worktree:   "",
			Token:      "",
			RawQuery:   "",
			Query:      nil,
			Host:       "",
			Headers:    nil,
			Images:     nil,
			ImageWidth: 0,
			Body:       nil,
		},
	}, openTimeout)
	require.NoError(t, err)
	timer := time.NewTimer(waitPastOpen)
	defer timer.Stop()
	<-timer.C
	close(emit)
	got, err := streams.readWithTimeout(t.Context(), StreamRead{
		Name:            streamName,
		Count:           1,
		Event:           "",
		Match:           nil,
		AllowEOF:        false,
		AllowTruncation: false,
	}, time.Second)

	// Assert the stream survived beyond openTimeout and delivered the late event cleanly.
	require.NoError(t, err)
	require.Equal(t, map[string]any{
		"frames": []any{map[string]any{"id": "1", "data": map[string]any{"ok": true}}},
	}, got)

	// Act by issuing a read on the now-silent stream with a short per-read timeout.
	_, err = streams.readWithTimeout(t.Context(), StreamRead{
		Name:            streamName,
		Count:           1,
		Event:           "",
		Match:           nil,
		AllowEOF:        false,
		AllowTruncation: false,
	}, readTimeout)

	// Assert the stalled read fails with a deadline error instead of blocking indefinitely.
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

// TestStreamsOpenTimesOutHungHandshake verifies that Open still bounds a server that never sends SSE headers.
func TestStreamsOpenTimesOutHungHandshake(t *testing.T) {
	t.Parallel()

	// Arrange an HTTP server that blocks before writing response headers.
	const (
		streamName  = "hung"
		streamPath  = "/stream"
		openTimeout = 40 * time.Millisecond
	)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	t.Cleanup(func() {
		close(release)
		srv.Close()
	})
	streams := NewStreams()
	t.Cleanup(func() { require.NoError(t, streams.Close()) })

	// Act by attempting to open the hung stream with a short handshake timeout.
	_, err := streams.openWithTimeout(t.Context(), srv.URL, OpenRequest{
		Name: streamName,
		Request: Request{
			Method:     http.MethodGet,
			Path:       streamPath,
			Task:       "",
			Part:       "",
			Item:       "",
			Project:    "",
			Worktree:   "",
			Token:      "",
			RawQuery:   "",
			Query:      nil,
			Host:       "",
			Headers:    nil,
			Images:     nil,
			ImageWidth: 0,
			Body:       nil,
		},
	}, openTimeout)

	// Assert the handshake fails with context.DeadlineExceeded.
	require.ErrorIs(t, err, context.DeadlineExceeded)
}
