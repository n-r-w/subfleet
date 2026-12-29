//go:build integration

package projectdir

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/usecase/filebrowser"
)

// TestDecorateProjectFiles checks index and worktree folding in a Files directory below the real Git root.
func TestDecorateProjectFiles(t *testing.T) {
	t.Parallel()
	// Arrange tracked files with a rename and a staged delete followed by an untracked replacement.
	root := reviewDir(t)
	runGit(t, root, "init", "-b", "main")
	writeReviewFile(t, root, "docs/old.txt", "renamed content\n")
	writeReviewFile(t, root, "docs/deleted/file.txt", "original\n")
	writeReviewFile(t, root, ".gitignore", "*.tmp\n")
	runGit(t, root, "add", "--all")
	runGit(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-m", "initial")
	runGit(t, root, "mv", "docs/old.txt", "docs/renamed.txt")
	runGit(t, root, "rm", "docs/deleted/file.txt")
	writeReviewFile(t, root, "docs/deleted/file.txt", "replacement\n")
	writeReviewFile(t, root, "docs/added.txt", "added\n")
	writeReviewFile(t, root, "docs/added-edited.txt", "added\n")
	runGit(t, root, "add", "docs/added.txt", "docs/added-edited.txt")
	writeReviewFile(t, root, "docs/added-edited.txt", "edited after staging\n")
	writeReviewFile(t, root, "docs/ignored/child.tmp", "ignored\n")
	browser := NewBrowser(hostfile.New(), root)

	// Act on a Files root below the repository and include both directories and files.
	result, err := browser.DecorateProjectFiles(t.Context(), filepath.Join(root, "docs"), []string{
		"added.txt", "added-edited.txt", "renamed.txt", "deleted", "deleted/file.txt", "ignored", "ignored/child.tmp",
	})

	// Assert the strongest marker, independent ignore state, and preserved deletion on the ancestor.
	require.NoError(t, err)
	require.Empty(t, result.Error)
	require.Equal(t, map[string]filebrowser.Decoration{
		"added.txt":         {Status: "A", FolderStatus: "", Ignored: false},
		"added-edited.txt":  {Status: "M", FolderStatus: "", Ignored: false},
		"renamed.txt":       {Status: "R", FolderStatus: "", Ignored: false},
		"deleted":           {Status: "", FolderStatus: "modified", Ignored: false},
		"deleted/file.txt":  {Status: "U", FolderStatus: "", Ignored: false},
		"ignored":           {Status: "", FolderStatus: "", Ignored: false},
		"ignored/child.tmp": {Status: "", FolderStatus: "", Ignored: true},
	}, result.Entries)
}

// TestGitWatchMetadataDistinguishesLinkedControls checks actual private and shared paths and a tracked exception.
func TestGitWatchMetadataDistinguishesLinkedControls(t *testing.T) {
	t.Parallel()
	// Arrange a linked worktree and an ignored rule which also matches a directory with a tracked child.
	parent := reviewDir(t)
	root, linked := filepath.Join(parent, "main"), filepath.Join(parent, "linked")
	require.NoError(t, os.Mkdir(root, 0o700))
	runGit(t, root, "init", "-b", "main")
	writeReviewFile(t, root, "dist/kept.txt", "tracked\n")
	runGit(t, root, "add", "--all")
	runGit(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-m", "initial")
	runGit(t, root, "worktree", "add", "-b", "linked", linked)
	writeReviewFile(t, linked, ".gitignore", "dist/\nvendor/\n")

	// Act by discovering watch dependencies through Git, not by inspecting `.git` spelling in the adapter.
	bindings, err := NewReview(hostfile.New(), parent).ResolveGitWatch(t.Context(), linked)

	// Assert private HEAD and index differ from main but refs and common config are shared.
	require.NoError(t, err)
	paths := make([]string, 0, len(bindings))
	for _, binding := range bindings {
		paths = append(paths, binding.Path)
	}
	require.Contains(t, paths, filepath.Join(root, ".git", "worktrees", "linked", "HEAD"))
	require.Contains(t, paths, filepath.Join(root, ".git", "worktrees", "linked", "index"))
	require.Contains(t, paths, filepath.Join(root, ".git", "refs"))
	require.Contains(t, paths, filepath.Join(root, ".git", "config"))
	require.NotContains(t, paths, filepath.Join(root, ".git", "objects"))
	require.False(t, bindings[0].SkipDir("dist"))
	require.True(t, bindings[0].SkipDir("vendor"))
}
