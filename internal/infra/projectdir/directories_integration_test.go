//go:build integration

package projectdir

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
)

// TestListDirectories follows directory links but keeps navigation paths lexical.
func TestListDirectories(t *testing.T) {
	t.Parallel()
	// Arrange a checkout, linked worktree, ordinary folder, file and two links.
	dir := t.TempDir()
	child := func(name string) string { return filepath.Join(dir, name) }
	require.NoError(t, os.MkdirAll(child("alpha/.git"), 0o700))
	require.NoError(t, os.Mkdir(child("Bravo"), 0o700))
	require.NoError(t, os.Mkdir(child(".work"), 0o700))
	require.NoError(t, os.WriteFile(child(".work/.git"), nil, 0o600))
	require.NoError(t, os.WriteFile(child("file"), nil, 0o600))
	require.NoError(t, os.Symlink(child("alpha"), child("link")))
	require.NoError(t, os.Symlink(child("missing"), child("broken")))
	svc := New(hostfile.New())

	// Act with default visibility.
	listing, err := svc.ListDirectories(t.Context(), dir+"/.", false)
	// Assert clean paths, case-insensitive ordering, filtering and direct Git detection.
	require.NoError(t, err)
	require.Equal(t, dir, listing.Path)
	require.Equal(t, filepath.Dir(dir), listing.ParentPath.MustGet())
	require.False(t, listing.IsRoot)
	require.Equal(t, []workbench.DirectoryEntry{
		{Name: "alpha", Path: child("alpha"), IsGit: true},
		{Name: "Bravo", Path: child("Bravo"), IsGit: false},
		{Name: "link", Path: child("link"), IsGit: true},
	}, listing.Entries)

	// Act with hidden entries enabled.
	all, err := svc.ListDirectories(t.Context(), dir, true)
	// Assert the worktree file is also a marker.
	require.NoError(t, err)
	require.Len(t, all.Entries, 4)
	require.Equal(t, workbench.DirectoryEntry{
		Name:  ".work",
		Path:  child(".work"),
		IsGit: true,
	}, all.Entries[0])

	// Act inside the link.
	linked, err := svc.ListDirectories(t.Context(), child("link"), false)
	// Assert the link remains navigable and its hidden metadata stays hidden.
	require.NoError(t, err)
	require.Equal(t, child("link"), linked.Path)
	require.Empty(t, linked.Entries)

	// Arrange a link whose target has a different parent.
	require.NoError(t, os.Symlink(child("alpha/.git"), child("Bravo/link")))
	target := child("Bravo/link") + "/.."
	physical, err := svc.ResolveWorkingDirectory(target)
	require.NoError(t, err)

	// Act on the alias and then traverse its parent explicitly.
	alias, err := svc.ListDirectories(t.Context(), child("Bravo/link"), false)
	// Assert ordinary navigation retains the alias.
	require.NoError(t, err)
	require.Equal(t, child("Bravo/link"), alias.Path)
	// Act with the uncleaned path used at launch.
	parent, err := svc.ListDirectories(t.Context(), target, true)
	// Assert the listing and its children agree with launch resolution.
	require.NoError(t, err)
	require.Equal(t, physical, parent.Path)
	require.Len(t, parent.Entries, 1)
	require.Equal(t, filepath.Join(physical, ".git"), parent.Entries[0].Path)

	// Act on invalid inputs.
	for _, path := range []string{"relative", child("missing"), child("missing") + "/..", child("file")} {
		_, err = svc.ListDirectories(t.Context(), path, false)
		// Assert callers can recognize input failures without losing the path.
		require.ErrorIs(t, err, workbench.ErrInvalidDirectory)
		require.ErrorContains(t, err, path)
	}
}

// TestFilterExistingDirectories retains live directories in first-seen order.
func TestFilterExistingDirectories(t *testing.T) {
	t.Parallel()
	// Arrange directories, a regular file, and live and broken directory links.
	first, second := t.TempDir(), t.TempDir()
	file := filepath.Join(first, "file")
	missing := filepath.Join(first, "missing")
	link := filepath.Join(first, "link")
	broken := filepath.Join(first, "broken")
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	require.NoError(t, os.Symlink(second, link))
	require.NoError(t, os.Symlink(missing, broken))

	// Act on a recent-directory list with duplicates and stale entries.
	got := New(
		hostfile.New(),
	).FilterExistingDirectories(t.Context(), []string{missing, second, file, link, broken, first, second})

	// Assert a stable order and that live links retain their supplied paths.
	require.Equal(t, []string{second, link, first}, got)
}

// TestDirectoryHome verifies blank input and the no-home fallback.
func TestDirectoryHome(t *testing.T) {
	// Arrange an isolated home for this process.
	home := t.TempDir()
	t.Setenv("HOME", home)
	// Act on whitespace.
	listing, err := New(hostfile.New()).ListDirectories(t.Context(), "  ", false)
	// Assert blank input selects home.
	require.NoError(t, err)
	require.Equal(t, home, listing.Path)
	require.Equal(t, home, listing.HomePath)

	// Arrange no available home.
	t.Setenv("HOME", "")
	// Act without a path.
	listing, err = New(hostfile.New()).ListDirectories(t.Context(), "", false)
	// Assert fallback to root does not invent a home or parent.
	require.NoError(t, err)
	require.Equal(t, "/", listing.Path)
	require.Empty(t, listing.HomePath)
	require.True(t, listing.IsRoot)
	require.True(t, listing.ParentPath.IsNone())
}
