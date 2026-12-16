//go:build integration

package checkpoint

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestReaderLatestCheckpointStep verifies CHECKPOINT detection, step_index precedence, line fallback, and errors.
func TestReaderLatestCheckpointStep(t *testing.T) {
	t.Parallel()

	reader := New()
	dir := t.TempDir()

	t.Run("no_checkpoint_records", func(t *testing.T) {
		t.Parallel()

		// Arrange transcript with only non-checkpoint lines.
		path := filepath.Join(dir, "no-cp.jsonl")
		require.NoError(t, os.WriteFile(path, []byte("{\"type\":\"MESSAGE\"}\nnot json\n"), 0o600))

		// Act & Assert no checkpoint is found.
		step, found, err := reader.LatestCheckpointStep(path)
		require.NoError(t, err)
		require.False(t, found)
		require.Zero(t, step)
	})

	t.Run("explicit_step_index_and_max_selection", func(t *testing.T) {
		t.Parallel()

		// Arrange transcript with multiple CHECKPOINT entries out of order.
		path := filepath.Join(dir, "explicit.jsonl")
		content := "{\"type\":\"CHECKPOINT\",\"step_index\":10}\n" +
			"{\"type\":\"MESSAGE\"}\n" +
			"{\"type\":\"CHECKPOINT\",\"step_index\":25}\n" +
			"{\"type\":\"CHECKPOINT\",\"step_index\":12}\n"
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))

		// Act & Assert maximum step_index is returned.
		step, found, err := reader.LatestCheckpointStep(path)
		require.NoError(t, err)
		require.True(t, found)
		require.Equal(t, int64(25), step)
	})

	t.Run("line_number_fallback_when_step_index_absent", func(t *testing.T) {
		t.Parallel()

		// Arrange transcript with CHECKPOINT lacking step_index on line 3.
		path := filepath.Join(dir, "fallback.jsonl")
		content := "{\"type\":\"MESSAGE\"}\n{\"type\":\"MESSAGE\"}\n{\"type\":\"CHECKPOINT\"}"
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))

		// Act & Assert 1-based line number is returned.
		step, found, err := reader.LatestCheckpointStep(path)
		require.NoError(t, err)
		require.True(t, found)
		require.Equal(t, int64(3), step)
	})

	t.Run("missing_file_returns_error", func(t *testing.T) {
		t.Parallel()

		// Act & Assert missing transcript returns an error.
		_, found, err := reader.LatestCheckpointStep(filepath.Join(dir, "missing.jsonl"))
		require.Error(t, err)
		require.False(t, found)
	})
}
