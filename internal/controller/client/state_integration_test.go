//go:build integration

package client

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestStateStoreLifecycleAndConcurrency verifies locking, atomic writes, and field preservation in hook-state.json.
func TestStateStoreLifecycleAndConcurrency(t *testing.T) {
	t.Parallel()

	// Arrange a fresh state directory.
	stateDir := filepath.Join(t.TempDir(), "state")
	store := NewStateStore(stateDir)

	// Act & Assert loading before directory creation returns default NoCheckpoint state.
	initial, err := store.Load("conv-1")
	require.NoError(t, err)
	require.Empty(t, initial.OrchestratorToken)
	require.Equal(t, NoCheckpoint, initial.LastCheckpointStep)

	// Act & Assert SaveSessionStart sets token and resets checkpoint cursor.
	require.NoError(t, store.SaveSessionStart("conv-1", "sfo_token1"))
	loaded, err := store.Load("conv-1")
	require.NoError(t, err)
	require.Equal(t, "sfo_token1", loaded.OrchestratorToken)
	require.Equal(t, NoCheckpoint, loaded.LastCheckpointStep)

	// Act & Assert SetCheckpoint preserves token and UpdateToken preserves checkpoint.
	require.NoError(t, store.SetCheckpoint("conv-1", 42))
	require.NoError(t, store.UpdateToken("conv-1", "sfo_token2"))
	loaded, err = store.Load("conv-1")
	require.NoError(t, err)
	require.Equal(t, "sfo_token2", loaded.OrchestratorToken)
	require.Equal(t, int64(42), loaded.LastCheckpointStep)

	// Act: perform concurrent updates across distinct conversations.
	const workers = 10
	errs := make(chan error, workers*2)
	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			id := fmt.Sprintf("conv-concurrent-%d", idx)
			errs <- store.SaveSessionStart(id, fmt.Sprintf("sfo_%d", idx))
			errs <- store.SetCheckpoint(id, int64(idx+1))
		}(i)
	}
	wg.Wait()
	close(errs)
	for opErr := range errs {
		require.NoError(t, opErr)
	}

	// Assert all concurrent updates survived intact.
	for i := range 10 {
		id := fmt.Sprintf("conv-concurrent-%d", i)
		st, loadErr := store.Load(id)
		require.NoError(t, loadErr)
		require.Equal(t, fmt.Sprintf("sfo_%d", i), st.OrchestratorToken)
		require.Equal(t, int64(i+1), st.LastCheckpointStep)
	}

	// Arrange corrupt JSON on disk and verify store recovers cleanly instead of failing hooks.
	require.NoError(t, os.WriteFile(filepath.Join(stateDir, stateFileName), []byte("{corrupt"), 0o600))
	recovered, err := store.Load("conv-1")
	require.NoError(t, err)
	require.Equal(t, NoCheckpoint, recovered.LastCheckpointStep)
}
