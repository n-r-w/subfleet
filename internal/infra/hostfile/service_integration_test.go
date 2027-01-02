//go:build integration

package hostfile

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/usecase/webfile"
)

// TestOpenSymlinks checks physical identity and distinguishes invalid paths from filesystem failures.
func TestOpenSymlinks(t *testing.T) {
	t.Parallel()
	// Arrange a symlink chain, directory alias and loop.
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	report := filepath.Join(root, "docs", "report")
	require.NoError(t, os.MkdirAll(filepath.Dir(report), 0o700))
	require.NoError(t, os.WriteFile(report, []byte("report"), 0o600))
	for name, target := range map[string]string{
		"dir":   filepath.Dir(report),
		"safe":  "docs/report",
		"chain": "safe",
		"loop":  "loop",
	} {
		require.NoError(t, os.Symlink(target, filepath.Join(root, name)))
	}
	svc := New()
	for path, cause := range map[string]error{
		"relative":            webfile.ErrInvalidPath,
		report + "\x00":       webfile.ErrInvalidPath,
		root + "/loop":        syscall.ELOOP,
		report + "/":          syscall.ENOTDIR,
		report + "/../report": syscall.ENOTDIR,
	} {
		// Act on a path that cannot identify a regular file.
		_, openErr := svc.Open(t.Context(), path)
		// Assert the specific failure is retained.
		require.ErrorIs(t, openErr, cause, path)
	}
	for _, path := range []string{report, root + "/dir/report", root + "/chain"} {
		// Act through a symlinked parent or leaf.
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

// TestResolvePathPhysicalParent checks that dot-dot follows relative and absolute symlink targets physically.
func TestResolvePathPhysicalParent(t *testing.T) {
	t.Parallel()
	// Arrange both a lexical and a physical target.
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	child := filepath.Join(root, "child")
	other := filepath.Join(root, "peer", "other")
	sub := filepath.Join(other, "sub")
	physical := filepath.Join(other, "target")
	require.NoError(t, os.Mkdir(child, 0o700))
	require.NoError(t, os.MkdirAll(sub, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(child, "target"), []byte("lexical"), 0o600))
	require.NoError(t, os.WriteFile(physical, []byte("physical"), 0o600))
	for name, target := range map[string]string{
		"relative": "../peer/other/sub", "absolute": sub,
	} {
		require.NoError(t, os.Symlink(target, filepath.Join(child, name)))
	}
	svc := New()
	for _, name := range []string{"relative", "absolute"} {
		// Act on a raw path that traverses the symlink before moving up.
		resolved, info, resolveErr := svc.ResolvePath(child + "/" + name + "/../target")
		// Assert the physical file wins over the lexical alternative.
		require.NoError(t, resolveErr)
		require.Equal(t, physical, resolved)
		require.True(t, info.Mode().IsRegular())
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
	// Act on a directory and on the filesystem root.
	physicalDir, err := filepath.EvalSymlinks(dir)
	require.NoError(t, err)
	for _, target := range []string{physicalDir, "/"} {
		resolved, info, resolveErr := svc.ResolvePath(target)
		// Assert both directories can be resolved but are not regular files.
		require.NoError(t, resolveErr)
		require.Equal(t, target, resolved)
		require.True(t, info.IsDir())
		require.False(t, svc.IsRegular(target))
	}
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
	// Arrange a resolved regular file, then substitute a symlink at the checked path.
	path := filepath.Join(t.TempDir(), "leaf")
	require.NoError(t, os.WriteFile(path, nil, 0o600))
	resolved, info, err := New().ResolvePath(path)
	require.NoError(t, err)
	require.True(t, info.Mode().IsRegular())
	require.NoError(t, os.Remove(resolved))
	require.NoError(t, os.Symlink("missing", resolved))

	// Act on the already resolved path after the replacement.
	_, err = openNoFollow(resolved)
	// Assert the kernel refused to follow the new link, even to a missing target.
	require.ErrorIs(t, err, syscall.ELOOP)
}
