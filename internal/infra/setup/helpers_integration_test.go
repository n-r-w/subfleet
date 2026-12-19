//go:build integration

package setup

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestExpandHomePath verifies bare "~", "~/" expansion, and clean handling of regular paths.
func TestExpandHomePath(t *testing.T) {
	t.Parallel()

	// Arrange the current user's home directory.
	home, err := os.UserHomeDir()
	require.NoError(t, err)

	// Act & Assert "~", "~/sub", and non-tilde paths resolve accurately.
	gotHome, err := ExpandHomePath("~")
	require.NoError(t, err)
	require.Equal(t, home, gotHome)

	gotSub, err := ExpandHomePath("~/custom/dir")
	require.NoError(t, err)
	require.Equal(t, filepath.Join(home, "custom/dir"), gotSub)

	gotClean, err := ExpandHomePath("/tmp/foo/../bar")
	require.NoError(t, err)
	require.Equal(t, "/tmp/bar", gotClean)
}

// TestAtomicWriteFile verifies directory creation, default permissions, and mode preservation on replacement.
func TestAtomicWriteFile(t *testing.T) {
	t.Parallel()

	// Arrange a target path inside a not-yet-existing nested directory.
	target := filepath.Join(t.TempDir(), "nested", "config.json")

	// Act create file with default 0o600 permissions.
	require.NoError(t, AtomicWriteFile(target, []byte("v1\n"), DefaultFilePerm))

	// Assert file content and default permissions.
	got, err := os.ReadFile(target)
	require.NoError(t, err)
	require.Equal(t, "v1\n", string(got))
	info, err := os.Stat(target)
	require.NoError(t, err)
	require.Equal(t, DefaultFilePerm, info.Mode().Perm())

	// Arrange an updated custom permission on the existing file.
	require.NoError(t, os.Chmod(target, 0o640))

	// Act overwrite file atomically.
	require.NoError(t, AtomicWriteFile(target, []byte("v2\n"), DefaultFilePerm))

	// Assert updated content and preserved 0o640 permissions.
	got, err = os.ReadFile(target)
	require.NoError(t, err)
	require.Equal(t, "v2\n", string(got))
	info, err = os.Stat(target)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o640), info.Mode().Perm())
}

// TestResolveExecutablePath verifies ResolveExecutablePath returns an existing absolute executable path.
func TestResolveExecutablePath(t *testing.T) {
	t.Parallel()

	// Act resolve the current test binary executable path.
	exe, err := ResolveExecutablePath()

	// Assert the resolved path is non-empty, absolute, and points to an existing file.
	require.NoError(t, err)
	require.True(t, filepath.IsAbs(exe))
	_, statErr := os.Stat(exe)
	require.NoError(t, statErr)
}
