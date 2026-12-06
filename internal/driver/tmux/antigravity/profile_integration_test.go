//go:build integration

package antigravity

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/driver/tmux"
)

// TestRestoreSettledReturnsNilObserver verifies that settled recovery returns an untyped nil tmux.Observer.
func TestRestoreSettledReturnsNilObserver(t *testing.T) {
	t.Parallel()
	// Arrange a persisted transcript with an acknowledged input record and matching checkpoint.
	const id = "abcd1234"
	data := t.TempDir()
	logPath := filepath.Join(data, "brain", id, ".system_generated", "logs", "transcript_full.jsonl")
	require.NoError(t, os.MkdirAll(filepath.Dir(logPath), 0o700))

	prof := defaultProfile()
	obs, err := prof.Begin(t.Context(), tmux.ObservationContext{
		DataDir:        data,
		ConversationID: id,
		LogPath:        "",
	}, "")
	require.NoError(t, err)
	const record = `{"type":"USER_INPUT","source":"USER_EXPLICIT","content":"hi"}` + "\n"
	require.NoError(t, os.WriteFile(logPath, []byte(record), 0o600))
	saved, err := obs.Acknowledge(t.Context(), id)
	require.NoError(t, err)
	require.NotEmpty(t, saved)

	// Act by restoring in settled mode (active=false).
	restored, err := prof.Restore(t.Context(), tmux.ObservationContext{
		DataDir:        data,
		ConversationID: id,
		LogPath:        "",
	}, saved, false)

	// Assert that no error occurred and the returned tmux.Observer interface is an untyped nil.
	require.NoError(t, err)
	var want tmux.Observer
	require.Equal(t, want, restored)
}
