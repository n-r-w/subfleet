//go:build integration

package operationoutput

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestStoreProtectsOperationOutput checks exclusive creation and scoped cleanup on a real filesystem.
func TestStoreProtectsOperationOutput(t *testing.T) {
	t.Parallel()
	// Arrange private operation storage under a nonexistent directory.
	dir := filepath.Join(t.TempDir(), "ops")
	store := New(dir)
	// Act by creating an output and attempting to replace it.
	out, err := store.Create("retained")
	require.NoError(t, err)
	_, err = io.WriteString(out, "failure detail")
	require.NoError(t, err)
	require.NoError(t, out.Close())
	_, err = store.Create("retained")
	// Assert the first operation's output survives and the directory is private.
	require.ErrorIs(t, err, os.ErrExist)
	in, err := store.Open("retained")
	require.NoError(t, err)
	data, err := io.ReadAll(in)
	require.NoError(t, err)
	require.NoError(t, in.Close())
	require.Equal(t, "failure detail", string(data))
	info, err := os.Stat(dir)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o700), info.Mode().Perm())

	// Act with a destination whose directory is blocked by the first output file.
	_, err = New(filepath.Join(dir, "retained.log", "blocked")).Create("next")
	// Assert no writer is available when the output directory cannot be created.
	require.Error(t, err)

	// Arrange unrelated entries next to the retained log.
	unrelated := filepath.Join(dir, "unrelated.txt")
	unrelatedDir := filepath.Join(dir, "unrelated.log")
	require.NoError(t, os.WriteFile(unrelated, nil, 0o600))
	require.NoError(t, os.Mkdir(unrelatedDir, 0o700))
	// Act on startup cleanup.
	require.NoError(t, store.Sweep())
	// Assert only the operation output was removed.
	require.NoFileExists(t, filepath.Join(dir, "retained.log"))
	require.FileExists(t, unrelated)
	require.DirExists(t, unrelatedDir)
}
