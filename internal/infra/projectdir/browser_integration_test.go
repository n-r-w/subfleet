//go:build integration

package projectdir

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/usecase/filebrowser"
	"github.com/n-r-w/subfleet/internal/usecase/webfile"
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

	// Act on the project listing.
	tree, err := browser.ListProjectTree(t.Context(), root, "", true, false)
	// Assert only the real directory crosses the project boundary.
	require.NoError(t, err)
	require.Len(t, tree.Entries, 1)
	require.Equal(t, "docs", tree.Entries[0].Name)
	// Act on the alias and protected file directly.
	_, aliasErr := browser.ValidateProjectFile(t.Context(), root, "alias/readme.md")
	_, protectedErr := browser.ValidateProjectFile(t.Context(), root, "secret.txt")
	// Assert each inadmissible path retains its own classification.
	require.ErrorIs(t, aliasErr, filebrowser.ErrNotRegular)
	require.ErrorIs(t, protectedErr, filebrowser.ErrProtected)

	// Act on navigation discovery under the same project policy.
	paths, truncated, err := browser.NavigationPaths(t.Context(), root)
	// Assert only admitted regular files can reach the engine.
	require.NoError(t, err)
	require.False(t, truncated)
	require.Equal(t, []string{filepath.Join(root, "docs/readme.md")}, paths)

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
	writeReviewFile(t, upstream, "tracked-match.txt", "tracked")
	runGit(t, upstream, "add", "tracked-match.txt")
	runGit(t, upstream, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-m", "fixture")
	root := reviewDir(t)
	runGit(t, root, "init")
	runGit(t, root, "-c", "protocol.file.allow=always", "submodule", "add", upstream, "lib")
	writeReviewFile(t, root, "match.txt", "visible")
	writeReviewFile(t, root, "lib/.gitignore", "match.txt\n")
	writeReviewFile(t, root, "lib/match.txt", "ignored")
	runGit(t, root, "clone", upstream, "untracked")
	writeReviewFile(t, root, "untracked/.gitignore", "match.txt\n")
	writeReviewFile(t, root, "untracked/match.txt", "ignored")
	files := hostfile.New()
	browser := NewBrowser(files, root)

	// Act on the default search and ranked mention paths.
	defaultResult, err := browser.SearchProjectFiles(t.Context(), root, "match.txt", false, false, 100)
	require.NoError(t, err)
	mentions, err := NewReview(files, root).Search(t.Context(), root, "match.txt", 100)
	require.NoError(t, err)
	// Assert tracked files in both nested checkout types survive their own standard exclusions.
	require.False(t, defaultResult.Truncated)
	require.False(t, mentions.Truncated)
	require.Len(t, defaultResult.Entries, 3)
	require.Len(t, mentions.Entries, 3)
	for i, path := range []string{"match.txt", "lib/tracked-match.txt", "untracked/tracked-match.txt"} {
		require.Equal(t, path, defaultResult.Entries[i].Path)
		require.Equal(t, filepath.Join(root, path), mentions.Entries[i].AbsPath)
	}

	// Act on an include-ignored query whose results span the main checkout and submodule.
	result, err := browser.SearchProjectFiles(t.Context(), root, "match.txt", true, false, 100)
	// Assert the submodule result survives and is labeled using its own ignore rules.
	require.NoError(t, err)
	require.Len(t, result.Entries, 5)
	require.Equal(t, "match.txt", result.Entries[0].Path)
	require.False(t, result.Entries[0].Ignored)
	require.Equal(t, "lib/match.txt", result.Entries[1].Path)
	require.True(t, result.Entries[1].Ignored)
	require.Equal(t, "untracked/match.txt", result.Entries[2].Path)
	require.True(t, result.Entries[2].Ignored)
}

// TestBrowserGitExclusions distinguishes tracked matches from both Git exclusion sources.
func TestBrowserGitExclusions(t *testing.T) {
	t.Parallel()
	// Arrange a staged file before adding a rule that also matches an untracked sibling.
	root := reviewDir(t)
	runGit(t, root, "init")
	writeReviewFile(t, root, "tracked-match.txt", "staged")
	runGit(t, root, "add", "tracked-match.txt")
	writeReviewFile(t, root, ".gitignore", "*tracked-match.txt\n")
	writeReviewFile(t, root, "untracked-match.txt", "ignored")
	writeReviewFile(t, root, ".git/info/exclude", "excluded-match.txt\n")
	writeReviewFile(t, root, "excluded-match.txt", "excluded")
	browser := NewBrowser(hostfile.New(), root)

	for _, includeIgnored := range []bool{false, true} {
		// Act on both browsing routes with the same ignore setting.
		tree, err := browser.ListProjectTree(t.Context(), root, "", includeIgnored, false)
		require.NoError(t, err)
		search, err := browser.SearchProjectFiles(t.Context(), root, "match.txt", includeIgnored, false, 100)
		require.NoError(t, err)

		// Assert the staged match is always unmarked; only the toggle admits either exclusion.
		expected := map[string]bool{"tracked-match.txt": false}
		if includeIgnored {
			expected["untracked-match.txt"] = true
			expected["excluded-match.txt"] = true
		}
		for _, entries := range [][]filebrowser.Entry{tree.Entries, search.Entries} {
			flags := make(map[string]bool)
			for _, entry := range entries {
				if entry.Name != ".gitignore" {
					flags[entry.Path] = entry.Ignored
				}
			}
			require.Equal(t, expected, flags, "include_ignored=%t", includeIgnored)
		}
	}
}

// TestBrowserAliasedChildren checks intermediate path policy in every Host listing reader.
func TestBrowserAliasedChildren(t *testing.T) {
	t.Parallel()
	// Arrange a two-hop alias whose intermediate spelling denies one child only.
	root := reviewDir(t)
	for _, name := range []string{"private", "public"} {
		require.NoError(t, os.MkdirAll(filepath.Join(root, "real", name), 0o700))
	}
	alias := filepath.Join(root, "alias")
	require.NoError(t, os.Symlink("real", filepath.Join(root, "hop")))
	require.NoError(t, os.Symlink("hop", alias))
	blocked := filepath.Join(root, "hop", "private")
	files := hostfile.New(func(path string) bool { return path == blocked })
	browser, picker, review := NewBrowser(files, root), New(files), NewReview(files, root)

	// Act on the aliased folder, including a spelling whose display path is normalized.
	for _, path := range []string{alias, alias + "/../alias"} {
		host, err := browser.ListHostEntries(t.Context(), path, false, false, mo.None[string]())
		require.NoError(t, err)
		dirs, err := picker.ListDirectories(t.Context(), path, false)
		require.NoError(t, err)
		mentions, err := review.Search(t.Context(), root, path+"/", 100)
		require.NoError(t, err)
		// Assert all readers omit only the protected child.
		require.Len(t, host.Entries, 1, "%s", path)
		require.Len(t, dirs.Entries, 1, "%s", path)
		require.Len(t, mentions.Entries, 1, "%s", path)
		require.Equal(t, "public", host.Entries[0].Name)
		require.Equal(t, "public", dirs.Entries[0].Name)
		require.Equal(t, "public", mentions.Entries[0].Name)
		require.Equal(t, mo.Some(path+"/public/"), mentions.Entries[0].NavPath)
	}

	// Act with an unavailable home and a caller limit below the host completion cap.
	missingHome, err := NewReview(files, "").Search(t.Context(), root, "~/", 100)
	require.NoError(t, err)
	limited, err := review.Search(t.Context(), root, alias+"/", 0)

	// Assert that unavailable home is empty and a capped available listing is truncated.
	require.NoError(t, err)
	require.Empty(t, missingHome.Entries)
	require.False(t, missingHome.Truncated)
	require.Empty(t, limited.Entries)
	require.True(t, limited.Truncated)
}

// TestBrowserUnreadableChild keeps a readable sibling available while preserving direct permission errors.
func TestBrowserUnreadableChild(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("requires an unprivileged user")
	}
	// Arrange a link through an unsearchable directory and a readable sibling.
	root := reviewDir(t)
	closed, alias := filepath.Join(root, "closed"), filepath.Join(root, "alias")
	writeReviewFile(t, root, "closed/leaf/file.txt", "hidden by permissions")
	writeReviewFile(t, root, "readable.txt", "visible")
	require.NoError(t, os.Symlink("closed/leaf", alias))
	require.NoError(t, os.Chmod(closed, 0))
	t.Cleanup(func() { require.NoError(t, os.Chmod(closed, 0o700)) })
	browser := NewBrowser(hostfile.New(), root)

	// Act on the parent and then explicitly select the inaccessible link and its child.
	listing, err := browser.ListHostEntries(t.Context(), root, false, false, mo.None[string]())
	_, folderErr := browser.ListHostEntries(t.Context(), alias, false, false, mo.None[string]())
	_, fileErr := browser.ResolveHostPath(filepath.Join(alias, "file.txt"))
	// Assert only the individual link is skipped.
	require.NoError(t, err)
	require.Len(t, listing.Entries, 2)
	require.Equal(t, "readable.txt", listing.Entries[1].Name)
	require.ErrorIs(t, folderErr, webfile.ErrPermission)
	require.ErrorIs(t, fileErr, webfile.ErrPermission)
}

// TestBrowserUTF8Names omits names that cannot be sent without changing their bytes.
func TestBrowserUTF8Names(t *testing.T) {
	t.Parallel()
	// Arrange distinct names that a lossy encoder could otherwise collapse into one.
	root := reviewDir(t)
	const valid = "name�"
	if err := os.WriteFile(filepath.Join(root, "name\xff"), []byte("invalid"), 0o600); err != nil {
		// Filesystems such as macOS APFS reject invalid UTF-8 names at the kernel boundary.
		if errors.Is(err, syscall.EILSEQ) {
			t.Skip("filesystem rejects non-UTF-8 filenames")
		}
		require.NoError(t, err)
	}
	writeReviewFile(t, root, valid, "valid")
	require.NoError(t, os.Mkdir(filepath.Join(root, "dir\xff"), 0o700))
	files := hostfile.New()
	browser := NewBrowser(files, root)

	// Act on all immediate listing readers.
	tree, err := browser.ListProjectTree(t.Context(), root, "", true, false)
	require.NoError(t, err)
	host, err := browser.ListHostEntries(t.Context(), root, false, false, mo.None[string]())
	require.NoError(t, err)
	dirs, err := New(files).ListDirectories(t.Context(), root, false)
	require.NoError(t, err)
	// Assert only the representable file is listed and its path opens that exact file.
	require.Empty(t, dirs.Entries)
	require.Len(t, tree.Entries, 1)
	require.Len(t, host.Entries, 1)
	require.Equal(t, valid, tree.Entries[0].Path)
	require.Equal(t, filepath.Join(root, valid), host.Entries[0].Path)
	opened, err := files.Open(t.Context(), host.Entries[0].Path)
	require.NoError(t, err)
	require.EqualValues(t, len("valid"), opened.Size)
	require.NoError(t, opened.Content.Close())
}
