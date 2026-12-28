//go:build integration

package projectdir

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/review"
	"github.com/n-r-w/subfleet/internal/infra/hostfile"
)

// TestLocalDiffContents compares the exact sides of unborn additions and renames.
func TestLocalDiffContents(t *testing.T) {
	t.Parallel()
	// Arrange an unborn index with an empty file whose name contains a newline.
	dir := reviewDir(t)
	svc := NewReview(hostfile.New(), "")
	runGit(t, dir, "init", "-b", "work")
	runGit(t, dir, "config", "user.name", "Review")
	runGit(t, dir, "config", "user.email", "review@example.com")
	const old, renamed, moved = "old\nname", "renamed\nname", "moved\nname"
	writeReviewFile(t, dir, old, "")
	runGit(t, dir, "add", "--", old)
	// Act and assert an empty blob is present, unlike the unborn before side.
	got, err := svc.Contents(t.Context(), dir, old, true)
	require.NoError(t, err)
	require.Equal(t, review.Text, got.Preview)
	require.True(t, got.OldContent.IsNone())
	require.Equal(t, mo.Some(""), got.NewContent)
	runGit(t, dir, "commit", "-m", "initial")

	// Arrange a staged rename with subsequent unstaged edits.
	runGit(t, dir, "mv", old, renamed)
	const replacement = "working edit\n"
	writeReviewFile(t, dir, renamed, replacement)
	// Act and assert the two sections use different before paths.
	got, err = svc.Contents(t.Context(), dir, renamed, true)
	require.NoError(t, err)
	require.Equal(t, mo.Some(old), got.OldName)
	require.Equal(t, mo.Some(renamed), got.NewName)
	require.Equal(t, mo.Some(""), got.OldContent)
	require.Equal(t, mo.Some(""), got.NewContent)
	got, err = svc.Contents(t.Context(), dir, renamed, false)
	require.NoError(t, err)
	require.Equal(t, mo.Some(renamed), got.OldName)
	require.Equal(t, mo.Some(""), got.OldContent)
	require.Equal(t, mo.Some(replacement), got.NewContent)

	// Arrange a modified unstaged intent-to-add rename.
	const base = "one long line\ntwo long line\nthree long line\nfour long line\n"
	writeReviewFile(t, dir, renamed, base)
	runGit(t, dir, "add", "--", renamed)
	runGit(t, dir, "commit", "-m", "rename")
	require.NoError(t, os.Remove(filepath.Join(dir, renamed)))
	writeReviewFile(t, dir, moved, base+replacement)
	runGit(t, dir, "add", "-N", "--", moved)
	// Act and assert both the patch and its text use the original index path.
	patch, err := svc.Patch(t.Context(), dir, moved)
	require.NoError(t, err)
	require.Contains(t, patch.Worktree, "rename from")
	got, err = svc.Contents(t.Context(), dir, moved, false)
	require.NoError(t, err)
	require.Equal(t, mo.Some(renamed), got.OldName)
	require.Equal(t, mo.Some(base), got.OldContent)
	require.Equal(t, mo.Some(base+replacement), got.NewContent)
}

// TestLocalDiffContentsAddAndDelete resolves absent sides of intent-to-add, untracked and deleted entries.
func TestLocalDiffContentsAddAndDelete(t *testing.T) {
	t.Parallel()
	// Arrange a tracked file, an untracked file, and an intent-to-add entry.
	dir := reviewDir(t)
	svc := NewReview(hostfile.New(), "")
	runGit(t, dir, "init", "-b", "work")
	runGit(t, dir, "config", "user.name", "Review")
	runGit(t, dir, "config", "user.email", "review@example.com")
	const text, added = "file contents\n", "independent addition\n"
	writeReviewFile(t, dir, "tracked", text)
	runGit(t, dir, "add", "tracked")
	runGit(t, dir, "commit", "-m", "initial")
	writeReviewFile(t, dir, "untracked", added)
	writeReviewFile(t, dir, "intent", added)
	runGit(t, dir, "add", "-N", "intent")

	// Act and assert each kind of addition lacks a before blob or name.
	for _, path := range []string{"intent", "untracked"} {
		got, err := svc.Contents(t.Context(), dir, path, false)
		require.NoError(t, err)
		require.Equal(t, review.Text, got.Preview)
		require.True(t, got.OldName.IsNone())
		require.True(t, got.OldContent.IsNone())
		require.Equal(t, mo.Some(path), got.NewName)
		require.Equal(t, mo.Some(added), got.NewContent)
	}
	// Arrange a deletion, then verify both unstaged and staged views as it moves into the index.
	require.NoError(t, os.Remove(filepath.Join(dir, "tracked")))
	for _, staged := range []bool{false, true} {
		if staged {
			runGit(t, dir, "add", "-u", "tracked")
		}
		// Act and assert each deletion lacks an after blob or name.
		got, err := svc.Contents(t.Context(), dir, "tracked", staged)
		require.NoError(t, err)
		require.Equal(t, review.Text, got.Preview)
		require.Equal(t, mo.Some("tracked"), got.OldName)
		require.Equal(t, mo.Some(text), got.OldContent)
		require.True(t, got.NewName.IsNone())
		require.True(t, got.NewContent.IsNone())
	}
}

// TestLocalDiffContentsOpaque denies side bodies for protected or unreadable changes.
func TestLocalDiffContentsOpaque(t *testing.T) {
	t.Parallel()
	// Arrange a checkout with non-text entries and an escaping symlink.
	dir := reviewDir(t)
	svc := NewReview(hostfile.New(func(path string) bool { return filepath.Base(path) == "protected" }), "")
	runGit(t, dir, "init", "-b", "work")
	writeReviewFile(t, dir, "protected", "secret")
	writeReviewFile(t, dir, "binary", "\x00")
	writeReviewFile(t, dir, "oversized", strings.Repeat("x", review.MaxPreviewBlobBytes+1))
	outside := t.TempDir()
	writeReviewFile(t, outside, "outside", "outside text")
	require.NoError(t, os.Symlink(filepath.Join(outside, "outside"), filepath.Join(dir, "escape")))

	// Act and assert each inaccessible or non-text path returns no text.
	for path, preview := range map[string]review.Preview{
		"binary": review.Binary, "oversized": review.Oversized, "escape": review.Inaccessible,
	} {
		got, err := svc.Contents(t.Context(), dir, path, false)
		require.NoError(t, err)
		require.Equal(t, preview, got.Preview)
		require.True(t, got.OldContent.IsNone())
		require.True(t, got.NewContent.IsNone())
	}
	// Act and assert the protected path is rejected outright.
	_, err := svc.Contents(t.Context(), dir, "protected", false)
	require.ErrorIs(t, err, review.ErrProtected)
}
