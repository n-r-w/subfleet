//go:build integration

package common

import (
	"os"
	"path/filepath"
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
