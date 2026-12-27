//go:build integration

package harness

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestWriteFileWithoutReader verifies that a lost fixture peer cannot strand its caller.
func TestWriteFileWithoutReader(t *testing.T) {
	t.Parallel()
	// Arrange a release gate left behind by a peer that already exited.
	dir := t.TempDir()
	const name = "gate"
	path := filepath.Join(dir, name)
	require.NoError(t, syscall.Mkfifo(path, 0o600))

	// Act without a reader, as happens when a child fails before release.
	done := make(chan error, 1)
	go func() { done <- WriteFile(dir, name, "go") }()

	// Assert the caller sees the missing reader rather than waiting for a future peer.
	select {
	case err := <-done:
		require.ErrorIs(t, err, syscall.ENXIO)
	case <-time.After(Timeout):
		// Unblock a regressed writer before test cleanup removes the FIFO.
		reader, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
		require.NoError(t, err)
		<-done
		require.NoError(t, reader.Close())
		t.Fatal("release blocked without a reader")
	}
}
