//go:build integration

package tests

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	agyChildEnv    = "AGY_FIXTURE_CHILD"
	agyChildSignal = "child-term"
)

// startAgyChild adds a child in the pane group and keeps the peer available to reap it.
func startAgyChild(t *testing.T) {
	t.Helper()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGHUP)
	t.Cleanup(func() { signal.Stop(signals) })
	exe, err := os.Executable()
	require.NoError(t, err)
	cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestAntigravityFixtureChild$")
	cmd.Env = append(cmd.Environ(), agyChildEnv+"=1")
	pipe, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	ready, err := bufio.NewReader(pipe).ReadString('\n')
	require.NoError(t, err)
	require.Equal(t, "ready\n", ready)
	require.NoError(t, appendAgyRecord("pids", fmt.Sprintln(cmd.Process.Pid)))
	go func() {
		if sig := <-signals; sig == syscall.SIGHUP {
			// Fixture fallback cleanup does not mimic a group SIGTERM.
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
		os.Exit(0)
	}()
}

// TestAntigravityFixtureChild records receipt of SIGTERM independently of its PTY parent.
func TestAntigravityFixtureChild(t *testing.T) {
	if os.Getenv(agyChildEnv) != "1" {
		t.Skip("subprocess entry point")
	}
	t.Parallel()
	// Arrange a child that ignores a hangup but independently waits for a group TERM.
	signal.Ignore(syscall.SIGHUP)
	termination, stop := signal.NotifyContext(t.Context(), syscall.SIGTERM)
	defer stop()
	_, err := fmt.Fprintln(os.Stdout, "ready")
	require.NoError(t, err)

	// Act when the fixture sends the process group a termination signal.
	<-termination.Done()

	// Assert the native peer can record that signal before it is reaped.
	require.NoError(t, os.WriteFile(agyChildSignal, []byte("TERM\n"), 0o600))
}
