//go:build integration

package proc

import (
	"bufio"
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Environment keys and mode selectors for the re-executed helper subprocesses.
const (
	helperModeEnv    = "SUBFLEET_COMMON_TEST_HELPER"
	helperSockEnv    = "SUBFLEET_COMMON_TEST_SOCK"
	helperModeLeader = "leader-with-detached-child"
	helperModeChild  = "detached-child"
	helperModeTrap   = "trap-sigterm"
)

// TestMain dispatches helper subprocess modes used by process-tree integration tests.
func TestMain(m *testing.M) {
	switch os.Getenv(helperModeEnv) {
	case helperModeLeader:
		runLeaderWithDetachedChild()
	case helperModeChild:
		runDetachedChild()
	case helperModeTrap:
		runTrapSIGTERM()
	default:
		os.Exit(m.Run())
	}
}

// runLeaderWithDetachedChild spawns a setsid child holding stderr, prints its PID, and waits for stdin EOF.
func runLeaderWithDetachedChild() {
	exe, err := os.Executable()
	if err != nil {
		os.Exit(2)
	}
	//nolint:noctx // Self-reexec helper intentionally outlives parent in its own session while holding stderr.
	child := exec.Command(exe)
	child.Env = append(os.Environ(), helperModeEnv+"="+helperModeChild)
	child.Stderr = os.Stderr
	//nolint:exhaustruct_v5 // Only Setsid is needed to detach the child into a separate session and PGID.
	child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if startErr := child.Start(); startErr != nil {
		os.Exit(3)
	}
	_, _ = fmt.Fprintf(os.Stdout, "%d\n", child.Process.Pid)
	// Wait on stdin EOF so the leader stays alive until the test confirms the child is connected and calls Close().
	_, _ = io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}

// runDetachedChild signals readiness over the test Unix socket when configured and then blocks indefinitely.
func runDetachedChild() {
	sockPath := os.Getenv(helperSockEnv)
	if sockPath != "" {
		dialCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		conn, err := (&net.Dialer{}).DialContext(dialCtx, "unix", sockPath)
		cancel()
		if err != nil {
			os.Exit(4)
		}
		defer func() { _ = conn.Close() }()
		if _, writeErr := conn.Write([]byte{'R'}); writeErr != nil {
			os.Exit(5)
		}
		select {}
	}
	select {}
}

// runTrapSIGTERM announces readiness and prints each received SIGTERM without exiting.
func runTrapSIGTERM() {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGTERM)
	_, _ = fmt.Fprintln(os.Stdout, "ready")
	for {
		<-ch
		_, _ = fmt.Fprintln(os.Stdout, "sigterm")
	}
}

// TestStartProcessWithLaunchMarkerTeardownKillsDetachedChild verifies opt-in launch-marker teardown kills
// detached descendants in separate sessions holding stderr open without hanging Close() or WaitForExit().
func TestStartProcessWithLaunchMarkerTeardownKillsDetachedChild(t *testing.T) {
	t.Parallel()

	// Arrange a short Unix socket path (below macOS's 103-byte limit) to observe child readiness and exit.
	sockDir, err := os.MkdirTemp("", "sf-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sockPath := filepath.Join(sockDir, "c.sock")
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", sockPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })

	// Arrange a self-executable helper process with WithLaunchMarkerTeardown enabled.
	exe, err := os.Executable()
	require.NoError(t, err)
	proc, err := StartProcess(
		t.Context(),
		"helper",
		"stdio",
		exe,
		t.TempDir(),
		nil,
		map[string]string{
			helperModeEnv: helperModeLeader,
			helperSockEnv: sockPath,
		},
		nil,
		WithLaunchMarkerTeardown(),
	)
	require.NoError(t, err)

	// Read the detached child's PID and register cleanup before waiting for socket readiness.
	scanner := bufio.NewScanner(proc.Output)
	require.True(t, scanner.Scan(), "expected detached child PID on stdout")
	childPID, err := strconv.Atoi(strings.TrimSpace(scanner.Text()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = syscall.Kill(childPID, syscall.SIGKILL) })

	// Wait with an explicit deadline for the detached child to connect and send its 1-byte readiness marker.
	unixLn, ok := ln.(*net.UnixListener)
	require.True(t, ok)
	require.NoError(t, unixLn.SetDeadline(time.Now().Add(10*time.Second)))
	conn, err := ln.Accept()
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(10*time.Second)))
	var ready [1]byte
	_, err = io.ReadFull(conn, ready[:])
	require.NoError(t, err)
	require.Equal(t, byte('R'), ready[0])

	// Act by closing the process (closes stdin, terminates leader, and triggers launch-marker descendant teardown).
	require.NoError(t, proc.Close())

	// Assert the detached child's socket fd closed with io.EOF within a bounded deadline.
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(10*time.Second)))
	var eofBuf [1]byte
	_, err = conn.Read(eofBuf[:])
	require.ErrorIs(t, err, io.EOF)
}

// TestReapLaunchDescendantsSendsSIGKILLWhenOuterContextExpires verifies that SIGKILL is still issued
// to surviving owned targets when the outer context expires during the SIGTERM grace wait.
func TestReapLaunchDescendantsSendsSIGKILLWhenOuterContextExpires(t *testing.T) {
	t.Parallel()

	// Arrange a subprocess that ignores SIGTERM and carries a unique launch marker.
	exe, err := os.Executable()
	require.NoError(t, err)
	markerVal := "sf-" + strings.ToLower(rand.Text())
	//nolint:noctx // Subprocess lifetime is controlled explicitly by ReapLaunchDescendants.
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(),
		helperModeEnv+"="+helperModeTrap,
		processLaunchMarkerEnv+"="+markerVal,
	)
	//nolint:exhaustruct_v5 // Only Setsid is needed to isolate the target into its own session and PGID.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = cmd.Wait()
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-done
	})

	// Wait until the signal handler for SIGTERM is installed.
	scanner := bufio.NewScanner(stdout)
	require.True(t, scanner.Scan())
	require.Equal(t, "ready", scanner.Text())

	// Act by canceling the outer context as soon as SIGTERM is delivered during the grace window.
	outerCtx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reapDone := make(chan error, 1)
	go func() {
		reapDone <- ReapLaunchDescendants(outerCtx, ReapOptions{
			EnvName:      processLaunchMarkerEnv,
			EnvValue:     markerVal,
			LiveLeader:   cmd.Process.Pid,
			ExcludedPIDs: nil,
			Grace:        5 * time.Second,
		})
	}()

	require.True(t, scanner.Scan())
	require.Equal(t, "sigterm", scanner.Text())
	cancel()

	require.NoError(t, <-reapDone)

	// Assert the SIGTERM-ignoring process was still SIGKILLed and exited.
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("process ignoring SIGTERM was not SIGKILLed after outer context expiry")
	}
}
