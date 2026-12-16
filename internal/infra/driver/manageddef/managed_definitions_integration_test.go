//go:build integration

package manageddef

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestManagedDefinitionStoreMaterializeAndPrune verifies atomic creation, symlink defense, and safe pruning.
func TestManagedDefinitionStoreMaterializeAndPrune(t *testing.T) {
	t.Parallel()

	// Arrange two definitions in a temporary directory and a store tracking daemon-created files.
	dir := t.TempDir()
	store := NewManagedDefinitionStore()

	defA := ManagedDefinition{
		Name:      ManagedDefinitionName("subfleet-acp-", "alpha", []byte("alpha-v1")),
		Extension: ".md",
		Dir:       dir,
		Content:   "alpha-content",
	}
	defB := ManagedDefinition{
		Name:      ManagedDefinitionName("subfleet-acp-", "beta", []byte("beta-v1")),
		Extension: ".md",
		Dir:       dir,
		Content:   "beta-content",
	}

	// Act by materializing both definitions and recording them.
	infoA, err := defA.Materialize()
	require.NoError(t, err)
	createdA, okA := infoA.Get()
	require.True(t, okA)
	store.Record(defA, createdA)

	infoB, err := defB.Materialize()
	require.NoError(t, err)
	createdB, okB := infoB.Get()
	require.True(t, okB)
	store.Record(defB, createdB)

	// Assert re-materializing identical content succeeds without reporting new creation.
	againA, err := defA.Materialize()
	require.NoError(t, err)
	require.False(t, againA.IsPresent())

	// Assert materializing conflicting content at the same path fails.
	conflictA := defA
	conflictA.Content = "different-content"
	_, err = conflictA.Materialize()
	require.Error(t, err)

	// Assert symlink at target path is rejected.
	symDef := ManagedDefinition{
		Name:      ManagedDefinitionName("subfleet-acp-", "sym", []byte("sym")),
		Extension: ".md",
		Dir:       dir,
		Content:   "sym-content",
	}
	require.NoError(t, os.Symlink(filepath.Join(dir, "nonexistent"), symDef.Path()))
	_, err = symDef.Materialize()
	require.Error(t, err)

	// Act by pruning unreferenced defB while keeping defA referenced.
	require.NoError(t, store.Prune(t.Context(), map[string]struct{}{defA.Path(): {}}))

	// Assert defA remains and unchanged unreferenced defB was removed.
	_, err = os.Stat(defA.Path())
	require.NoError(t, err)
	_, err = os.Stat(defB.Path())
	require.ErrorIs(t, err, os.ErrNotExist)

	// Act by modifying defA externally, then pruning with empty references.
	require.NoError(t, os.WriteFile(defA.Path(), []byte("user-edited"), 0o600))
	require.NoError(t, store.Prune(t.Context(), nil))

	// Assert user-edited defA is preserved.
	data, err := os.ReadFile(defA.Path())
	require.NoError(t, err)
	require.Equal(t, "user-edited", string(data))
}

// TestManagedDefinitionStoreConcurrentAccess verifies Record, Empty, and Prune are race-free under concurrent use.
func TestManagedDefinitionStoreConcurrentAccess(t *testing.T) {
	t.Parallel()

	// Arrange a shared store and temporary directory for concurrent materialization and pruning.
	dir := t.TempDir()
	store := NewManagedDefinitionStore()
	const workers = 8
	defs := make([]ManagedDefinition, 0, workers)
	keep := make(map[string]struct{}, workers)
	for i := range workers {
		content := fmt.Sprintf("body-%d", i)
		d := ManagedDefinition{
			Name:      ManagedDefinitionName("subfleet-acp-", fmt.Sprintf("w%d", i), []byte(content)),
			Extension: ".md",
			Dir:       dir,
			Content:   content,
		}
		defs = append(defs, d)
		keep[d.Path()] = struct{}{}
	}

	// Act by invoking Materialize+Record, Empty, and Prune concurrently across goroutines.
	var wg sync.WaitGroup
	for i := range workers {
		wg.Go(func() {
			infoOpt, err := defs[i].Materialize()
			require.NoError(t, err)
			if info, ok := infoOpt.Get(); ok {
				store.Record(defs[i], info)
			}
			_ = store.Empty()
			require.NoError(t, store.Prune(t.Context(), keep))
		})
	}
	wg.Wait()

	// Assert store tracked entries and final prune removes all unreferenced files cleanly.
	require.False(t, store.Empty())
	require.NoError(t, store.Prune(t.Context(), nil))
	require.True(t, store.Empty())
}
