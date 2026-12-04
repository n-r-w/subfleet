//go:build integration

package projectdir

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestResolveWorkingDirectory checks physical paths and preserves filesystem failures.
func TestResolveWorkingDirectory(t *testing.T) {
	t.Parallel()
	// Arrange an absolute real directory, a symlink, and a regular file.
	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	alias := filepath.Join(t.TempDir(), "working-alias")
	require.NoError(t, os.Symlink(dir, alias))
	file := filepath.Join(dir, "not-a-directory")
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	svc := New()
	// Act and assert each requested path's physical path or original error.
	for _, path := range []string{dir, alias} {
		physical, resolveErr := svc.ResolveWorkingDirectory(path)
		require.NoError(t, resolveErr)
		require.Equal(t, dir, physical)
	}
	_, err = svc.ResolveWorkingDirectory(filepath.Join(dir, "missing"))
	require.ErrorIs(t, err, os.ErrNotExist)
	require.ErrorContains(t, err, "resolve working directory")
	_, err = svc.ResolveWorkingDirectory(file)
	require.ErrorContains(t, err, "is not a directory")
	_, err = svc.ResolveWorkingDirectory("relative")
	require.EqualError(t, err, "cwd must be an absolute directory")
}

// TestResolveSearchOnlyDirectory checks that obtaining the physical path requires no directory read access.
func TestResolveSearchOnlyDirectory(t *testing.T) {
	t.Parallel()
	// Arrange a directory whose owner can search it but cannot enumerate its entries.
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	dir := filepath.Join(root, "SearchOnly")
	require.NoError(t, os.Mkdir(dir, 0o100))
	t.Cleanup(func() { require.NoError(t, os.Chmod(dir, 0o700)) })

	// Act by resolving the directory through a symlink.
	alias := filepath.Join(root, "alias")
	require.NoError(t, os.Symlink(dir, alias))
	physical, err := New().ResolveWorkingDirectory(alias)

	// Assert the physical spelling can be read without opening the directory for enumeration.
	require.NoError(t, err)
	require.Equal(t, dir, physical)
}
