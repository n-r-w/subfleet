//go:build integration

package framing_test

import (
	"bytes"
	"context"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/driver/acp/framing"
)

// TestWriteFrameBoundedByContext verifies pipe writes fail promptly with ErrWriteFrame when a peer stops reading.
func TestWriteFrameBoundedByContext(t *testing.T) {
	t.Parallel()

	// Arrange a real pipe and a frame too large to fit after the reader takes just one byte.
	r, w, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = r.Close()
		_ = w.Close()
	})
	bigPayload := map[string]string{"blob": strings.Repeat("x", 2<<20)}
	require.NoError(t, r.SetReadDeadline(time.Now().Add(15*time.Second)))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	written := make(chan error, 1)

	// Act after actual I/O, not while the frame might still be encoding.
	go func() { written <- framing.WriteNotification(ctx, w, framing.MethodSessionCancel, bigPayload) }()
	var prefix [1]byte
	_, err = r.Read(prefix[:])
	require.NoError(t, err)
	cancel()

	// Assert cancellation unblocks the transport write even though the reader stays open.
	select {
	case writeErr := <-written:
		require.ErrorIs(t, writeErr, framing.ErrWriteFrame)
		require.ErrorIs(t, writeErr, context.Canceled)
	case <-time.After(10 * time.Second):
		t.Fatal("pipe write did not return after cancellation")
	}
}

// TestWriteFrameWithLiveDeadline checks automatic expiry of a blocked transport write.
func TestWriteFrameWithLiveDeadline(t *testing.T) {
	t.Parallel()
	// Arrange a full pipe whose reader will stay open without draining.
	r, w, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = r.Close()
		_ = w.Close()
	})
	fillPipe(t, w)
	written := make(chan error, 1)

	// Act with a small frame and a fresh deadline, without explicitly canceling the write.
	go func() {
		ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
		defer cancel()
		written <- framing.WriteNotification(ctx, w, framing.MethodSessionCancel, nil)
	}()

	// Assert the transport deadline unblocks the write before the independent watchdog.
	select {
	case writeErr := <-written:
		require.ErrorIs(t, writeErr, framing.ErrWriteFrame)
		require.ErrorIs(t, writeErr, os.ErrDeadlineExceeded)
	case <-time.After(10 * time.Second):
		t.Fatal("pipe write did not return after its deadline")
	}
}

// fillPipe fills a pollable OS pipe to backpressure without waiting for a setup deadline.
func fillPipe(t *testing.T, w *os.File) {
	t.Helper()
	require.NoError(t, w.SetWriteDeadline(time.Time{}))
	raw, err := w.SyscallConn()
	require.NoError(t, err)
	var writeErr error
	require.NoError(t, raw.Write(func(fd uintptr) bool {
		var block [4096]byte
		chunk := block[:]
		for {
			_, writeErr = syscall.Write(int(fd), chunk)
			switch writeErr {
			case nil, syscall.EINTR:
				continue
			case syscall.EAGAIN:
				// A failed atomic block write can leave room for a smaller frame.
				if len(chunk) > 1 {
					chunk = chunk[:1]
					continue
				}
			}
			return true
		}
	}))
	require.ErrorIs(t, writeErr, syscall.EAGAIN)
}

// TestWriteFrameWithExpiredContext checks that pre-write expiry is not a transport failure.
func TestWriteFrameWithExpiredContext(t *testing.T) {
	t.Parallel()
	// Arrange an already expired request and a destination that would accept writes.
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	var dst bytes.Buffer

	// Act before any transport work can start.
	err := framing.WriteNotification(ctx, &dst, framing.MethodSessionCancel, nil)

	// Assert the context error is returned without writing or marking the transport lost.
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.NotErrorIs(t, err, framing.ErrWriteFrame)
	require.Zero(t, dst.Len())
}
