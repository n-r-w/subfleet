//go:build integration

package submission

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestRemovedSkill checks availability even while Pi still advertises a cached resource.
func TestRemovedSkill(t *testing.T) {
	t.Parallel()
	// Arrange a catalog entry with a real, readable file.
	var entry nativeCommand
	entry.Name, entry.Source = "skill:review", "skill"
	entry.SourceInfo.Path = filepath.Join(t.TempDir(), "SKILL.md")
	require.NoError(t, os.WriteFile(entry.SourceInfo.Path, []byte("Review"), 0o600))
	var registry nativeRegistry
	registry.Commands = []nativeCommand{entry}
	_, err := registry.checkPrompt("/skill:review task", false)
	require.NoError(t, err)
	// Act after the backing file disappears without a catalog reload.
	require.NoError(t, os.Remove(entry.SourceInfo.Path))
	_, err = registry.checkPrompt("/skill:review task", false)
	// Assert the native failure is retained before writing the prompt.
	require.ErrorIs(t, err, os.ErrNotExist)
}
