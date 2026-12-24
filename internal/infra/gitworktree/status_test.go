//go:build !integration

package gitworktree

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/infra/hostfile"
)

// TestParseStatus rejects incomplete or restricted records rather than reporting false cleanliness.
func TestParseStatus(t *testing.T) {
	t.Parallel()
	// Arrange valid HEAD metadata and invalid porcelain tails.
	const head = "# branch.head topic\x00# branch.oid 8a15449d98a088873bf2c212296092c18eec80d1\x00"
	const rename = "2 R. N... 100644 100644 100644 a b R100 new name\x00"
	root := filepath.Join(string(filepath.Separator), "checkout")
	s := New(hostfile.New(func(path string) bool { return path == filepath.Join(root, "protected") }), 0)
	invalid := []string{
		head + "broken\x00", head + "x record\x00", head + "1 .M N... file\x00", head + rename, "? untracked\x00",
	}
	for _, raw := range invalid {
		// Act on omitted headers or malformed changes.
		_, _, err := s.parseStatus(root, raw, nil)
		// Assert parsing cannot be used to approve removal.
		require.Error(t, err)
	}
	protected := []string{
		"? protected\x00", "! protected/\x00", "1 .M N... a b c a b protected\x00", rename + "protected\x00",
	}
	for _, raw := range protected {
		// Act on denied paths from each relevant record class.
		_, _, err := s.parseStatus(root, head+raw, nil)
		// Assert the result is specifically restricted.
		require.ErrorIs(t, err, workspace.ErrWorktreeStatusRestricted)
	}

	// Act on ordinary rename and unmerged records with spaces and ignored content.
	raw := head + rename + "old name\x00u UU N... a b c d a b c conflict\x00! ignored/\x00"
	status, _, err := s.parseStatus(root, raw, nil)
	// Assert the rename's source is not counted again, and the conflict counts as tracked dirt.
	require.NoError(t, err)
	require.Equal(t, 2, status.ModifiedCount)
	require.True(t, status.IgnoredPresent)
}
