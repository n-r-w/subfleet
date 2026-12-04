//go:build !integration

package watch

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestParseWorktrees retains checkout roots with literal whitespace and skips non-checkouts.
func TestParseWorktrees(t *testing.T) {
	t.Parallel()
	// Arrange porcelain records for a bare administrative repository, a stale entry and two checkouts.
	const records = "worktree /fixture/bare\x00bare\x00\x00" +
		"worktree /fixture/a space\x00HEAD deadbeef\x00branch refs/heads/base\x00\x00" +
		"worktree /fixture/prunable\x00prunable gitdir file points to non-existent location\x00\x00" +
		"worktree /fixture/a\nnewline\x00HEAD deadbeef\x00detached\x00locked reason\x00\x00"

	// Act by reading the physical checkout candidates from the porcelain stream.
	roots, err := parseWorktrees(records)

	// Assert that raw path bytes survive and neither the bare nor the stale entry is a project root.
	require.NoError(t, err)
	require.Equal(t, []string{"/fixture/a space", "/fixture/a\nnewline"}, roots)
}
