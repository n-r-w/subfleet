//go:build integration

package gitworktree

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/infra/operationoutput"
	wsuc "github.com/n-r-w/subfleet/internal/usecase/workspace"
)

// TestSetupScript verifies shell input, exact byte counts, and untruncated private output.
func TestSetupScript(t *testing.T) {
	t.Parallel()
	// Arrange a multiline script and an isolated checkout with a source .env.
	root, path := t.TempDir(), t.TempDir()
	put(t, root, ".env", "fixture contents")
	output := filepath.Join(t.TempDir(), "logs")
	store := operationoutput.New(output)
	writer, err := store.Create("setup")
	require.NoError(t, err)
	const script = `set -eu
[ "$PWD" = "$SUBFLEET_WORKTREE_PATH" ]
[ "$SUBFLEET_BRANCH" = test-branch ]
[ "$SUBFLEET_PROJECT_NAME" = 'Project Name' ]
cp "$SUBFLEET_ROOT_PATH/.env" "$SUBFLEET_WORKTREE_PATH/.env"
printf 'start\n'
head -c 70000 /dev/zero | tr '\000' x
printf '\nend\n' >&2`
	s := New(hostfile.New(), 0)

	// Act on the multiline script and read the complete output from disk.
	err = s.RunSetupScript(t.Context(), wsuc.SetupScriptParams{
		Script:       script,
		RootPath:     root,
		WorktreePath: path,
		Branch:       "test-branch",
		ProjectName:  "Project Name",
		Output:       writer,
	})
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	result := writer.Summary()
	out, err := os.ReadFile(filepath.Join(output, "setup.log"))
	require.NoError(t, err)
	info, err := os.Stat(filepath.Join(output, "setup.log"))
	require.NoError(t, err)
	copied, err := os.ReadFile(filepath.Join(path, ".env"))
	// Assert the copied file, both output markers and the private output contract.
	require.NoError(t, err)
	require.Equal(t, "fixture contents", string(copied))
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	require.EqualValues(t, len(out), result.OutputBytes)
	require.Greater(t, len(out), 64*1024)
	require.Contains(t, string(out), "start\n")
	require.Contains(t, string(out), "\nend\n")
	require.Contains(t, result.OutputPreview, "start\n")
	require.Equal(t, string(out[:4096]), result.OutputPreview)
}

// TestSetupCancellation waits for a shell and child to hold a FIFO, then verifies group teardown.
func TestSetupCancellation(t *testing.T) {
	t.Parallel()
	// Arrange a FIFO whose write end is inherited by a long-running setup child.
	dir := t.TempDir()
	fifo := filepath.Join(dir, "ready")
	require.NoError(t, syscall.Mkfifo(fifo, 0o600))
	const script = `exec 3>ready
sleep 300 &
echo ready >&3
wait`
	s := New(hostfile.New(), 5*time.Second)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	signals := make(chan error, 2)
	done := make(chan error, 1)
	go func() {
		reader, err := os.Open(fifo)
		if err != nil {
			signals <- err
			return
		}
		defer func() { _ = reader.Close() }()
		b := bufio.NewReader(reader)
		line, err := b.ReadString('\n')
		if err == nil && line != "ready\n" {
			err = errors.New("unexpected setup readiness signal")
		}
		signals <- err
		_, err = b.ReadByte()
		signals <- err
	}()
	go func() {
		err := s.RunSetupScript(ctx, wsuc.SetupScriptParams{
			Script:       script,
			RootPath:     dir,
			WorktreePath: dir,
			Branch:       "",
			ProjectName:  "",
			Output:       io.Discard,
		})
		done <- err
	}()
	// Act only once the shell confirms the background child has started.
	select {
	case err := <-signals:
		require.NoError(t, err)
	case err := <-done:
		// Unblock the FIFO reader when the script never starts.
		writer, openErr := os.OpenFile(fifo, os.O_WRONLY, 0)
		require.NoError(t, openErr)
		require.NoError(t, writer.Close())
		t.Fatalf("setup exited before readiness: %v", err)
	case <-time.After(7 * time.Second):
		t.Fatal("setup did not signal readiness")
	}
	cancel()
	// Assert the script returns cancellation and no descendant keeps its FIFO descriptor open.
	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(time.Second):
		t.Fatal("canceled setup did not exit")
	}
	select {
	case err := <-signals:
		require.ErrorIs(t, err, io.EOF)
	case <-time.After(time.Second):
		t.Fatal("a setup descendant kept the FIFO open")
	}
}
