//go:build integration

package projectdir

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/usecase/filebrowser"
)

// TestBrowserProjectAndHost verifies distinct link, metadata, and protected-path admission rules.
func TestBrowserProjectAndHost(t *testing.T) {
	t.Parallel()
	// Arrange a checkout with files, a symlink, Git metadata and a denied child.
	root := reviewDir(t)
	runGit(t, root, "init")
	writeReviewFile(t, root, "docs/readme.md", "readme")
	writeReviewFile(t, root, "secret.txt", "protected")
	require.NoError(t, os.Symlink("docs", filepath.Join(root, "alias")))
	browser := NewBrowser(
		hostfile.New(func(path string) bool { return path == filepath.Join(root, "secret.txt") }),
		root,
	)

	// Act on project listing and file admission.
	tree, err := browser.ListProjectTree(t.Context(), root, "", true)
	// Assert only the real directory crosses the project boundary.
	require.NoError(t, err)
	require.Len(t, tree.Entries, 1)
	require.Equal(t, "docs", tree.Entries[0].Name)
	_, err = browser.ValidateProjectFile(t.Context(), root, "alias/readme.md")
	require.ErrorIs(t, err, filebrowser.ErrNotRegular)
	_, err = browser.ValidateProjectFile(t.Context(), root, "secret.txt")
	require.ErrorIs(t, err, filebrowser.ErrProtected)

	// Act on a host completion under the same root.
	listing, err := browser.ListHostEntries(t.Context(), "~", false, true, mo.Some("ali"))
	// Assert host completion follows the allowed link and preserves its display name.
	require.NoError(t, err)
	require.Len(t, listing.Entries, 1)
	require.Equal(t, filepath.Join(root, "alias"), listing.Entries[0].Path)
}

// TestBrowserSearchSubmoduleIgnore checks ignore classification across a real nested checkout.
func TestBrowserSearchSubmoduleIgnore(t *testing.T) {
	t.Parallel()
	// Arrange a tracked submodule, with untracked matches in both repositories.
	upstream := reviewDir(t)
	runGit(t, upstream, "init")
	writeReviewFile(t, upstream, "tracked.txt", "tracked")
	runGit(t, upstream, "add", "tracked.txt")
	runGit(t, upstream, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-m", "fixture")
	root := reviewDir(t)
	runGit(t, root, "init")
	runGit(t, root, "-c", "protocol.file.allow=always", "submodule", "add", upstream, "lib")
	writeReviewFile(t, root, "match.txt", "visible")
	writeReviewFile(t, root, "lib/.gitignore", "match.txt\n")
	writeReviewFile(t, root, "lib/match.txt", "ignored")
	browser := NewBrowser(hostfile.New(), root)

	// Act on a query whose results span the main checkout and submodule.
	result, err := browser.SearchProjectFiles(t.Context(), root, "match.txt", true, 100)
	// Assert the submodule result survives and is labeled using its own ignore rules.
	require.NoError(t, err)
	require.Len(t, result.Entries, 2)
	require.Equal(t, "match.txt", result.Entries[0].Path)
	require.False(t, result.Entries[0].Ignored)
	require.Equal(t, "lib/match.txt", result.Entries[1].Path)
	require.True(t, result.Entries[1].Ignored)
}
