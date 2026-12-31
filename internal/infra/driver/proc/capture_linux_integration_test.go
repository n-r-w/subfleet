//go:build integration && linux

package proc

import (
	"bytes"
	"context"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// TestRunWithStdoutKillsPipeHolderAfterLeaderExit verifies cleanup for both leader exit statuses.
func TestRunWithStdoutKillsPipeHolderAfterLeaderExit(t *testing.T) {
	t.Parallel()

	t.Run("zero exit", func(t *testing.T) {
		t.Parallel()
		assertProbeKillsPipeHolder(t, "0")
	})
	t.Run("non-zero exit", func(t *testing.T) {
		t.Parallel()
		assertProbeKillsPipeHolder(t, "1")
	})
}

// assertProbeKillsPipeHolder checks that the original probe error survives group cleanup.
func assertProbeKillsPipeHolder(t *testing.T, status string) {
	t.Helper()

	// Arrange a blocked child that inherits stdout and remains in the shell's process group.
	gate := filepath.Join(t.TempDir(), "gate")
	require.NoError(t, unix.Mkfifo(gate, 0o600))
	const script = `exec 3<>"$1"; (read -r line <&3) & printf '%s\n' "$!"; exit "$2"`
	var stdout bytes.Buffer

	// Act by running the probe with a deadline longer than the inherited-pipe wait.
	_, err := RunWithStdout(
		t.Context(),
		"/bin/sh",
		[]string{"-c", script, "probe", gate, status},
		"",
		nil,
		10*time.Second,
		&stdout,
	)
	pid, pidErr := strconv.Atoi(strings.TrimSpace(stdout.String()))
	require.NoError(t, pidErr)
	require.Positive(t, pid)
	fd, openErr := unix.PidfdOpen(pid, 0)
	if openErr == nil {
		t.Cleanup(func() {
			_ = unix.PidfdSendSignal(fd, unix.SIGKILL, nil, 0)
			_ = unix.Close(fd)
		})
	}

	// Assert the probe's failure is preserved and the child exited, even if it is an unreaped zombie.
	if status == "0" {
		require.ErrorIs(t, err, exec.ErrWaitDelay)
	} else {
		var exitErr *exec.ExitError
		require.ErrorAs(t, err, &exitErr)
		require.Equal(t, 1, exitErr.ExitCode())
	}
	require.NotErrorIs(t, err, context.DeadlineExceeded)
	if openErr != nil {
		require.ErrorIs(t, openErr, unix.ESRCH)
		return
	}
	ready, pollErr := unix.Poll([]unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN, Revents: 0}}, 1000)
	require.NoError(t, pollErr)
	require.Equal(t, 1, ready, "probe returned without terminating its stdout holder")
}
