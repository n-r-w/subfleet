//go:build integration

package hostfile

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/usecase/webfile"
)

// TestOpenSymlinks checks absolute and relative redirections before probing their full destination.
func TestOpenSymlinks(t *testing.T) {
	t.Parallel()
	// Arrange synthetic subtrees only. A missing denied target distinguishes denial from a failed probe.
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	protected := filepath.Join(root, "private")
	report := filepath.Join(protected, "brain", "report")
	require.NoError(t, os.MkdirAll(filepath.Dir(report), 0o700))
	require.NoError(t, os.WriteFile(report, []byte("report"), 0o600))
	denied := filepath.Join(protected, "missing")
	for name, target := range map[string]string{
		"file": denied, "dir": protected, "safe": "private/brain/report", "chain": "safe", "loop": "loop",
	} {
		require.NoError(t, os.Symlink(target, filepath.Join(root, name)))
	}
	svc := New(func(path string) bool { return strings.HasPrefix(path, protected) && path != report })
	for _, path := range []string{denied, "relative", root + "/file", root + "/dir/missing", root + "/loop"} {
		// Act on direct, indirect and looping denied references.
		_, openErr := svc.Open(t.Context(), path)
		// Assert denial even though the destination does not exist.
		require.ErrorIs(t, openErr, webfile.ErrDenied, path)
	}
	for _, path := range []string{report, root + "/dir/brain/report", root + "/safe", root + "/chain"} {
		// Act on allowlisted leaves, including a symlinked parent.
		file, openErr := svc.Open(t.Context(), path)
		// Assert canonical identity, content and ownership.
		require.NoError(t, openErr)
		require.Equal(t, report, file.Path)
		require.Equal(t, int64(6), file.Size)
		data, readErr := io.ReadAll(file.Content)
		require.NoError(t, file.Content.Close())
		require.NoError(t, readErr)
		require.Equal(t, "report", string(data))
	}
}

// TestOpenRegularOnly checks refusal of non-regular files without waiting for a FIFO writer.
func TestOpenRegularOnly(t *testing.T) {
	t.Parallel()
	// Arrange real special files and an unreadable regular file.
	dir := t.TempDir()
	socket := filepath.Join(dir, "sock")
	fifo := filepath.Join(dir, "fifo")
	path := filepath.Join(dir, "closed")
	require.NoError(t, syscall.Mkfifo(fifo, 0o600))
	ln, err := new(net.ListenConfig).Listen(t.Context(), "unix", socket)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, ln.Close()) })
	require.NoError(t, os.WriteFile(path, []byte("x"), 0o600))
	require.NoError(t, os.Chmod(path, 0))
	svc := New()
	for _, target := range []string{dir, socket, fifo} {
		// Act without a writer or connected peer.
		_, err = svc.Open(t.Context(), target)
		// Assert no special file is returned.
		require.ErrorIs(t, err, webfile.ErrNonRegular)
	}
	if os.Geteuid() != 0 {
		// Act without read permission.
		_, err = svc.Open(t.Context(), path)
		// Assert permission failures retain the OS cause.
		require.ErrorIs(t, err, webfile.ErrPermission)
		require.ErrorIs(t, err, os.ErrPermission)
	}
	// Act after deletion.
	require.NoError(t, os.Remove(path))
	_, err = svc.Open(t.Context(), path)
	// Assert missing and canceled operations are distinguishable.
	require.ErrorIs(t, err, webfile.ErrNotFound)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = svc.Open(ctx, path)
	require.ErrorIs(t, err, context.Canceled)
}

// TestNoFollow rejects a leaf replaced by a symlink after the final metadata check.
func TestNoFollow(t *testing.T) {
	t.Parallel()
	// Arrange a deterministic replacement at the final policy check.
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	path := filepath.Join(root, "leaf")
	require.NoError(t, os.WriteFile(path, nil, 0o600))
	checks := 0
	svc := New(func(candidate string) bool {
		if candidate == path {
			checks++
			if checks == 2 {
				require.NoError(t, os.Remove(path))
				require.NoError(t, os.Symlink("missing", path))
			}
		}
		return false
	})
	// Act during the replacement.
	_, err = svc.Open(t.Context(), path)
	// Assert the kernel refused to follow the new link, even to a missing target.
	require.ErrorIs(t, err, webfile.ErrDenied)
	require.ErrorIs(t, err, syscall.ELOOP)
}
