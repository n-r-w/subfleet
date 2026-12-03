//go:build integration

package logging

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestWriterRotatesAndRetainsPrivateFiles checks the MiB boundary, archive retention and file permissions.
func TestWriterRotatesAndRetainsPrivateFiles(t *testing.T) {
	t.Parallel()
	// Arrange a writer and an older archive in a private state directory.
	dir := filepath.Join(t.TempDir(), "state")
	writer, err := New(dir, 1, 1)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, writer.Close()) })
	active := filepath.Join(dir, "subfleet.log")
	archivePattern := filepath.Join(dir, "subfleet-*.log")
	old := filepath.Join(dir, "subfleet-2000-01-01T00-00-00.000.log")
	require.NoError(t, os.WriteFile(old, nil, 0o600))
	const mib = 1 << 20
	// Act by filling the file exactly to its limit, then cross the threshold once.
	_, err = writer.Write(make([]byte, mib-1))
	require.NoError(t, err)
	_, err = writer.Write([]byte{0})
	require.NoError(t, err)
	info, err := os.Stat(active)
	require.NoError(t, err)
	require.Equal(t, int64(mib), info.Size())
	_, err = writer.Write([]byte{0})
	require.NoError(t, err)
	// Assert the library retained only the newest complete archive and kept the active log private.
	require.Eventually(
		t,
		func() bool { _, statErr := os.Stat(old); return os.IsNotExist(statErr) },
		time.Second,
		time.Millisecond,
	)
	archives, err := filepath.Glob(archivePattern)
	require.NoError(t, err)
	require.Len(t, archives, 1)
	archive, err := os.Stat(archives[0])
	require.NoError(t, err)
	require.Equal(t, int64(mib), archive.Size())
	require.Equal(t, os.FileMode(0o600), archive.Mode().Perm())
	current, err := os.Stat(active)
	require.NoError(t, err)
	require.Equal(t, int64(1), current.Size())
	require.Equal(t, os.FileMode(0o600), current.Mode().Perm())
	parent, err := os.Stat(dir)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o700), parent.Mode().Perm())
}

// TestWriterKeepsExistingFilePrivate checks the active file before lumberjack can inherit its permissions.
func TestWriterKeepsExistingFilePrivate(t *testing.T) {
	t.Parallel()
	// Arrange an existing file that was created with broader permissions.
	dir := t.TempDir()
	path := filepath.Join(dir, "subfleet.log")
	require.NoError(t, os.WriteFile(path, nil, 0o600))
	require.NoError(t, os.Chmod(path, 0o640))
	// Act by setting up rotation for the existing file.
	writer, err := New(dir, 1, 1)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, writer.Close()) })
	// Assert the file cannot be read by the group and rotated copies inherit private permissions.
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}
