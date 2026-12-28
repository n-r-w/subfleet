//go:build integration && linux

package proc

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// TestRunWithStdinStdoutCapturesExit checks input delivery, bounded stdout and stderr, and exit status.
func TestRunWithStdinStdoutCapturesExit(t *testing.T) {
	t.Parallel()

	// Arrange a process that reads its input, emits diagnostics, and fails.
	const script = `IFS= read -r line; printf 'seen:%s' "$line"; printf 'native failure\n' >&2; exit 7`

	// Act by running it with a small stdout budget.
	stdout, stderr, err := RunWithStdinStdout(
		t.Context(), "probe", "/bin/sh", "", []string{"-c", script}, nil, "body\n", 7,
	)

	// Assert the prompt was read, the prefix was bounded, and stderr and exit code survived.
	require.Error(t, err)
	require.Equal(t, "seen:bo", stdout)
	require.Equal(t, "native failure\n", stderr)
	var exitErr *exec.ExitError
	require.ErrorAs(t, err, &exitErr)
	require.Equal(t, 7, exitErr.ExitCode())
}

// TestRunWithStdinStdoutCancelsGroup checks in-flight cancellation reaches descendants.
func TestRunWithStdinStdoutCancelsGroup(t *testing.T) {
	t.Parallel()

	// Arrange a readiness FIFO for reporting the child's PID before cancellation.
	path := filepath.Join(t.TempDir(), "ready")
	require.NoError(t, unix.Mkfifo(path, 0o600))
	ready, err := os.OpenFile(path, os.O_RDWR, 0)
	require.NoError(t, err)
	t.Cleanup(func() { _ = ready.Close() })
	require.NoError(t, ready.SetReadDeadline(time.Now().Add(5*time.Second)))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan error, 1)
	const script = `/bin/sleep 30 & printf '%s\n' "$!" > "$1"; wait`

	// Act after the child has started and the process group is blocked.
	go func() {
		_, _, runErr := RunWithStdinStdout(
			ctx, "probe", "/bin/sh", "", []string{"-c", script, "probe", path}, nil, "", 128,
		)
		result <- runErr
	}()
	line, err := bufio.NewReader(ready).ReadString('\n')
	require.NoError(t, err)
	pid, err := strconv.Atoi(strings.TrimSpace(line))
	require.NoError(t, err)
	fd, err := unix.PidfdOpen(pid, 0)
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = unix.PidfdSendSignal(fd, unix.SIGKILL, nil, 0)
		_ = unix.Close(fd)
	})
	cancel()

	// Assert the call returned cancellation and the descendant terminated.
	select {
	case err = <-result:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(5 * time.Second):
		t.Fatal("canceled command did not return")
	}
	count, err := unix.Poll([]unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN, Revents: 0}}, 1000)
	require.NoError(t, err)
	require.Equal(t, 1, count)
}
