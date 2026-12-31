//go:build integration

package quota

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestCountLinesAndObserveRejectReadError verifies missing logs count as zero while unreadable paths fail with path.
func TestCountLinesAndObserveRejectReadError(t *testing.T) {
	t.Parallel()

	// Arrange a directory containing a missing counter path and an unreadable directory standing in for an invocation log.
	dir := t.TempDir()
	missingPath := filepath.Join(dir, "missing.invocations")
	dirAsFile := filepath.Join(dir, "unreadable.invocations")
	require.NoError(t, os.Mkdir(dirAsFile, 0o700))

	// Act by counting both paths directly.
	missingCount, missingErr := CountLines(missingPath)
	_, dirErr := CountLines(dirAsFile)

	// Assert missing files report zero without error while non-NotExist read failures return the path error.
	require.NoError(t, missingErr)
	require.Zero(t, missingCount)
	require.Error(t, dirErr)
	require.ErrorContains(t, dirErr, dirAsFile)

	// Arrange a fixture whose agy invocation counter path is replaced by a directory.
	fixDir := t.TempDir()
	fix := New(t, fixDir)
	require.NoError(t, os.WriteFile(filepath.Join(fixDir, "subfleet.yaml"), []byte("server: {}\n"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(fix.stateDir, agyInvocationsFile), 0o700))

	// Act by observing the fixture state.
	_, observeErr := fix.Observe(t.Context(), struct{}{})

	// Assert Observe propagates the read error with the failing path instead of reporting zero invocations.
	require.Error(t, observeErr)
	require.ErrorContains(t, observeErr, agyInvocationsFile)
}
