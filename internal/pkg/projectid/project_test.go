//go:build !integration

package projectid

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestIdentity checks the canonical Git, directory and pathless project identities.
func TestIdentity(t *testing.T) {
	t.Parallel()
	// Arrange a linked worktree with a canonical Git directory.
	const git = "/repos/main/.git"
	// Act
	identity := Identity(git, "/worktrees/feature")
	// Assert
	require.Equal(t, Project{
		Name:  "main",
		Path:  "/repos/main",
		IsGit: true,
	}, identity)
	require.Equal(t, Key(git, "/repos/main"), Key(git, "/worktrees/feature"))
	require.NotEqual(t, Key(git, ""), Key("", "/repos/main"))
	require.Equal(t, Project{
		Name:  "Unknown project",
		Path:  "",
		IsGit: false,
	}, Identity("", ""))
}
