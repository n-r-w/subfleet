//go:build integration

package ptyterm

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/usecase/terminal"
)

// TestWebTerminalPTY verifies shell I/O, resize, and output before a nonzero exit.
func TestWebTerminalPTY(t *testing.T) {
	// Arrange a real terminal and continuous output reader, independent of host startup scripts.
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("ENV", "/dev/null")
	dir := t.TempDir()
	p, err := New().Start(t.Context(), terminal.PTYSpec{
		Dir:  dir,
		Cols: 80,
		Rows: 24,
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, p.Close()) })
	lines := terminalLines(t.Context(), p)

	// Act by resizing and running a command ending with a distinct marker.
	require.NoError(t, p.Resize(91, 39))
	_, err = p.Write(t.Context(), []byte("pwd; stty size; printf 'final-%s\\n' marker; exit 7\n"))
	require.NoError(t, err)

	// Assert physical directory, dimensions, and final output are delivered before EOF.
	waitForLine(t, lines, dir)
	waitForLine(t, lines, "39 91")
	waitForLine(t, lines, "final-marker")
	code, err := p.Wait()
	require.NoError(t, err)
	require.Equal(t, 7, code)
}

// TestWebTerminalPTYCancelWrite verifies canceling backed-up input does not close the terminal.
func TestWebTerminalPTYCancelWrite(t *testing.T) {
	// Arrange a live child that disables echo, signals readiness, and stops reading input.
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("ENV", "/dev/null")
	p, err := New().Start(t.Context(), terminal.PTYSpec{
		Dir:  t.TempDir(),
		Cols: 80,
		Rows: 24,
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, p.Close()) })
	lines := terminalLines(t.Context(), p)
	_, err = p.Write(
		t.Context(),
		[]byte(
			"stty -icanon -echo; printf 'not-%s\\n' reading; kill -STOP $$; stty sane; read line; printf 'still-%s\\n' alive\n",
		),
	)
	require.NoError(t, err)
	waitForLine(t, lines, "not-reading")

	// Act by sending a large unterminated line with flow stopped and a deadline.
	ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer cancel()
	n, err := p.Write(ctx, bytes.Repeat([]byte("x"), 256<<10))

	// Assert the incomplete write was interrupted and the same shell can resume.
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Less(t, n, 256<<10)
	require.NoError(t, unix.Kill(p.(*process).cmd.Process.Pid, unix.SIGCONT))
	_, err = p.Write(t.Context(), []byte("\n"))
	require.NoError(t, err)
	waitForLine(t, lines, "still-alive")
}

// TestWebTerminalPTYCloseReader verifies close releases an idle blocked read.
func TestWebTerminalPTYCloseReader(t *testing.T) {
	// Arrange an idle shell with a reader consuming its prompt.
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("ENV", "/dev/null")
	p, err := New().Start(t.Context(), terminal.PTYSpec{
		Dir:  t.TempDir(),
		Cols: 80,
		Rows: 24,
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, p.Close()) })
	lines := terminalLines(t.Context(), p)
	_, err = p.Write(t.Context(), []byte("printf 'idle-%s\\n' ready\n"))
	require.NoError(t, err)
	waitForLine(t, lines, "idle-ready")

	// Act by closing the idle terminal.
	require.NoError(t, p.Close())

	// Assert the reader returned, not just the shell leader.
	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case _, ok := <-lines:
			if !ok {
				_, readErr := p.Read(make([]byte, 1))
				require.ErrorIs(t, readErr, io.EOF)
				return
			}
		case <-timeout.C:
			t.Fatal("PTY reader remained blocked")
		}
	}
}

// terminalLines returns scenario output until EOF or cancellation.
func terminalLines(ctx context.Context, p terminal.PTYProcess) <-chan string {
	lines := make(chan string, 64)
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(p)
		for scanner.Scan() {
			select {
			case lines <- scanner.Text():
			case <-ctx.Done():
				return
			}
		}
	}()
	return lines
}

// waitForLine consumes output until the expected marker is received.
func waitForLine(t *testing.T, lines <-chan string, want string) {
	t.Helper()
	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case line, ok := <-lines:
			require.Truef(t, ok, "terminal closed before %q", want)
			if strings.Contains(line, want) {
				return
			}
		case <-timeout.C:
			t.Fatalf("terminal did not emit %q", want)
		}
	}
}

// TestWebTerminalPTYEscalates verifies close reaps a leader that ignores hangup and terminate.
func TestWebTerminalPTYEscalates(t *testing.T) {
	// Arrange a leader that ignores both graceful termination signals.
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("ENV", "/dev/null")
	p, err := New().Start(t.Context(), terminal.PTYSpec{
		Dir:  t.TempDir(),
		Cols: 80,
		Rows: 24,
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, p.Close()) })
	lines := terminalLines(t.Context(), p)
	// Replace the interactive shell first so closing the PTY cannot race interactive exec teardown.
	_, err = p.Write(
		t.Context(),
		[]byte("exec /bin/sh -c 'trap \"\" HUP TERM; printf \"ignore-%s\\n\" ready; exec sleep 15'\n"),
	)
	require.NoError(t, err)
	waitForLine(t, lines, "ignore-ready")

	// Act by closing the resistant leader's terminal.
	require.NoError(t, p.Close())

	// Assert the leader was killed and reaped, and repeated close is safe.
	code, err := p.Wait()
	require.NoError(t, err)
	require.Equal(t, 137, code)
	require.NoError(t, p.Close())
}

// TestWebTerminalPTYAdmission verifies canceled launch, failed launch, and fallback shell selection.
func TestWebTerminalPTYAdmission(t *testing.T) {
	// Arrange an unusable preferred shell and a default grid.
	t.Setenv("SHELL", filepath.Join(t.TempDir(), "unavailable"))
	service := New()
	dir := t.TempDir()
	spec := terminal.PTYSpec{
		Dir:  dir,
		Cols: 80,
		Rows: 24,
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	// Act and assert neither a canceled context nor a missing directory can spawn a shell.
	_, err := service.Start(ctx, spec)
	require.ErrorIs(t, err, context.Canceled)
	_, err = service.Start(t.Context(), terminal.PTYSpec{
		Dir:  filepath.Join(dir, "missing"),
		Cols: 80,
		Rows: 24,
	})
	require.Error(t, err)

	// Act with a valid directory to accept the executable fallback.
	p, err := service.Start(t.Context(), spec)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, p.Close()) })

	// Assert the preferred invalid path did not prevent launch and canceled stdin is rejected.
	require.Contains(t, []string{"/bin/bash", "/bin/sh"}, p.Shell())
	_, err = p.Write(ctx, []byte("exit\n"))
	require.ErrorIs(t, err, context.Canceled)
	require.NoError(t, p.Close())
}
