//go:build integration

package runtime

import (
	"bufio"
	"context"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet-go/internal/app"
)

// TestDiscoveryShutdown checks that daemon shutdown stops an active discovery probe and drains the call.
func TestDiscoveryShutdown(t *testing.T) {
	t.Parallel()

	// Arrange a real probe whose child reports start and blocks on a test-owned FIFO.
	dir := t.TempDir()
	signalPath := filepath.Join(dir, "started")
	blockPath := filepath.Join(dir, "blocked")
	require.NoError(t, syscall.Mkfifo(signalPath, 0o600))
	require.NoError(t, syscall.Mkfifo(blockPath, 0o600))
	signal, err := os.OpenFile(signalPath, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	require.NoError(t, err)
	t.Cleanup(func() { _ = signal.Close() })
	keepOpen, err := os.OpenFile(signalPath, os.O_WRONLY|syscall.O_NONBLOCK, 0)
	require.NoError(t, err)
	t.Cleanup(func() { _ = keepOpen.Close() })
	block, err := os.OpenFile(blockPath, os.O_RDWR, 0)
	require.NoError(t, err)
	defer func() { _ = block.Close() }() // Release the child even if an assertion fails.

	require.NoError(t, os.WriteFile(filepath.Join(dir, "probe"), []byte(blockedProbe), 0o700))
	path := filepath.Join(dir, "subfleet.yaml")
	require.NoError(t, os.WriteFile(path, []byte(blockedProbeConfig), 0o600))
	cfg, err := app.LoadConfig(path)
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	daemon, err := app.New(ctx, cfg)
	require.NoError(t, err)
	served := make(chan struct{})
	var serveErr error
	go func() {
		serveErr = daemon.Serve(ctx)
		close(served)
	}()
	t.Cleanup(func() {
		select {
		case <-served:
		case <-time.After(10 * time.Second):
			t.Error("daemon still running during cleanup")
		}
	})
	session := connect(t, "http://"+daemon.Addr()+"/mcp")
	token := initialize(t, session)
	call := make(chan bool, 1)
	go func() {
		result, callErr := session.CallTool(
			t.Context(),
			discoveryParams(map[string]string{"orchestrator_token": token}),
		)
		call <- callErr != nil || result.IsError
	}()

	// Act only once the child holds the signal writer and can no longer exit on its own.
	require.NoError(t, signal.SetReadDeadline(time.Now().Add(10*time.Second)))
	reader := bufio.NewReader(signal)
	started, err := reader.ReadString('\n')
	require.NoError(t, err)
	require.Equal(t, "started\n", started)
	require.NoError(t, keepOpen.Close())
	shutdown, stopWaiting := context.WithTimeout(t.Context(), 3*time.Second)
	defer stopWaiting()
	deadline, _ := shutdown.Deadline()
	require.NoError(t, signal.SetReadDeadline(deadline))
	cancel()

	// Assert the child closed its writer, the daemon drained, and the call did not succeed.
	_, err = reader.ReadByte()
	require.ErrorIs(t, err, io.EOF)
	select {
	case <-served:
		require.NoError(t, serveErr)
	case <-shutdown.Done():
		t.Fatal("daemon did not drain discovery after cancellation")
	}
	select {
	case failed := <-call:
		require.True(t, failed, "interrupted discovery returned success")
	case <-shutdown.Done():
		t.Fatal("discovery call did not return after cancellation")
	}
}

// blockedProbe keeps a descendant alive until cancellation kills the probe group or the test releases it.
const blockedProbe = `#!/bin/sh
cd "${0%/*}" || exit
(
  exec 3>./started
  exec 4<./blocked
  printf 'started\n' >&3
  IFS= read -r line <&4
) &
wait
`

// blockedProbeConfig permits discovery of exactly one role backed by the blocking executable.
const blockedProbeConfig = `server: {port: 0, state_dir: state}
backends: {fixture: {type: pi, bin: ./probe}}
agents: {reviewer: {backend: fixture, description: Review}}
callers: {default: {allowed_agents: '*'}}
`
