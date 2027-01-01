//go:build integration

package submission

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestSavedHistory requires loaded messages even when the saved transcript matches the launch.
func TestSavedHistory(t *testing.T) {
	t.Parallel()
	// Arrange a valid transcript created before the continuation process.
	dir := t.TempDir()
	launchTime := time.Now().UTC().Truncate(time.Millisecond)
	header := nativeHeader{
		Type:    "session",
		ID:      "session",
		CWD:     dir,
		Created: launchTime.Add(-time.Second),
	}
	data, err := json.Marshal(header)
	require.NoError(t, err)
	var state nativeState
	state.ID, state.File = header.ID, filepath.Join(dir, "session.jsonl")
	require.NoError(t, os.WriteFile(state.File, append(data, '\n'), 0o600))

	// Act with the same transcript and only the loaded count changed.
	emptyErr := state.validateSaved(header.ID, dir, launchTime)
	state.Messages = 1
	loadedErr := state.validateSaved(header.ID, dir, launchTime)

	// Assert only the loaded history qualifies for resume.
	require.Error(t, emptyErr)
	require.NoError(t, loadedErr)
}
