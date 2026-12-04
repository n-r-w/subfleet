//go:build integration

package antigravity

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestAcknowledgmentWaitsForCompleteRecord observes a flushed but unterminated native input record.
func TestAcknowledgmentWaitsForCompleteRecord(t *testing.T) {
	t.Parallel()
	// Arrange an observer before the native writer adds any input.
	const id = "abcd1234"
	data := t.TempDir()
	log := filepath.Join(data, "brain", id, ".system_generated", "logs", "transcript_full.jsonl")
	require.NoError(t, os.MkdirAll(filepath.Dir(log), 0o700))
	observer, err := (Profile{}).Begin(t.Context(), data, id, "")
	require.NoError(t, err)
	file, err := os.OpenFile(log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, file.Close()) })
	const record = `{"type":"USER_INPUT","source":"USER_EXPLICIT","content":"native input"}`
	_, err = file.WriteString(record)
	require.NoError(t, err)

	// Act by sampling the actual file before allowing the writer to append a newline.
	before, err := observer.Acknowledge(t.Context(), id)
	require.NoError(t, err)
	// Assert the complete JSON object alone did not acknowledge input.
	require.Empty(t, before)

	// Act by finishing the record and sampling the same observer again.
	_, err = file.WriteString("\n")
	require.NoError(t, err)
	after, err := observer.Acknowledge(t.Context(), id)
	require.NoError(t, err)
	// Assert the acknowledged checkpoint spans the original bytes and terminator exactly once.
	var saved checkpoint
	require.NoError(t, json.Unmarshal([]byte(after), &saved))
	require.Equal(t, id, saved.ID)
	require.Equal(t, int64(len(record)+1), saved.Offset)
}
