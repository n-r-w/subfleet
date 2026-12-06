//go:build integration

package common

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestLogOffsetAndReadLogTail verifies empty/missing files, offset clamping, and bounded tail reading.
func TestLogOffsetAndReadLogTail(t *testing.T) {
	t.Parallel()

	// Arrange a non-existent path and empty path.
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.log")
	require.Equal(t, int64(0), LogOffset(""))
	require.Equal(t, int64(0), LogOffset(missing))
	require.Empty(t, ReadLogTail("", 0, 0))
	require.Empty(t, ReadLogTail(missing, 0, 0))

	// Arrange a log file with initial content, record offset, then append more bytes.
	logPath := filepath.Join(dir, "launch.log")
	require.NoError(t, os.WriteFile(logPath, []byte("old-header\n"), 0o600))
	offset := LogOffset(logPath)
	require.Equal(t, int64(len("old-header\n")), offset)

	// Act when no new bytes were written.
	require.Empty(t, ReadLogTail(logPath, offset, 0))

	// Act after appending new content and with negative offset clamping.
	f, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = f.WriteString("new-line-1\nnew-line-2\n")
	require.NoError(t, err)
	require.NoError(t, f.Close())

	// Assert only bytes after offset are returned, and negative offset clamps to 0.
	require.Equal(t, "new-line-1\nnew-line-2\n", ReadLogTail(logPath, offset, 0))
	require.Equal(t, "old-header\nnew-line-1\nnew-line-2\n", ReadLogTail(logPath, -10, 0))
	require.Empty(t, ReadLogTail(logPath, offset+1000, 0))

	// Act with a file exceeding defaultMaxLogTailBytes.
	largePath := filepath.Join(dir, "large.log")
	prefix := strings.Repeat("a", int(defaultMaxLogTailBytes)+128)
	tail := "END_TAIL_MARKER\n"
	require.NoError(t, os.WriteFile(largePath, []byte(prefix+tail), 0o600))

	// Assert default cap returns only the trailing defaultMaxLogTailBytes bytes.
	got := ReadLogTail(largePath, 0, 0)
	require.Len(t, got, int(defaultMaxLogTailBytes))
	require.True(t, strings.HasSuffix(got, tail))

	// Assert explicit custom maxBytes cap is honored.
	require.Equal(t, tail, ReadLogTail(largePath, 0, int64(len(tail))))
}
