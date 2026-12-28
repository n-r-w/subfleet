//go:build integration

package gitops

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/review"
)

// TestHistoricalDiffContents compares full text from a base and from a single commit.
func TestHistoricalDiffContents(t *testing.T) {
	t.Parallel()
	// Arrange a modified rename plus empty, binary and oversized blobs.
	root := repo(t, true)
	base := fixtureGit(t, root, "rev-parse", "HEAD")
	const renamed = "renamed\napp"
	fixtureGit(t, root, "mv", "app", renamed)
	put(t, root, renamed, "original\nnew\n")
	put(t, root, "empty", "")
	put(t, root, "binary", "\x00")
	put(t, root, "oversized", strings.Repeat("x", review.MaxPreviewBlobBytes+1))
	fixtureGit(t, root, "add", ".")
	fixtureGit(t, root, "commit", "-qm", "change")
	svc := adapter(t)

	// Act and assert both historical scopes use the admitted rename pair.
	got, err := svc.CommittedContents(t.Context(), root, base, renamed)
	require.NoError(t, err)
	require.Equal(t, review.Text, got.Preview)
	require.Equal(t, mo.Some("app"), got.OldName)
	require.Equal(t, mo.Some("original\n"), got.OldContent)
	require.Equal(t, mo.Some(renamed), got.NewName)
	require.Equal(t, mo.Some("original\nnew\n"), got.NewContent)
	single, err := svc.CommitFileContents(t.Context(), root, "HEAD", renamed)
	require.NoError(t, err)
	require.Equal(t, got, single)

	// Act and assert absent sides, empty text, and non-text previews are distinct.
	empty, err := svc.CommitFileContents(t.Context(), root, "HEAD", "empty")
	require.NoError(t, err)
	require.True(t, empty.OldContent.IsNone())
	require.Equal(t, mo.Some(""), empty.NewContent)
	for path, kind := range map[string]review.Preview{"binary": review.Binary, "oversized": review.Oversized} {
		opaque, readErr := svc.CommitFileContents(t.Context(), root, "HEAD", path)
		require.NoError(t, readErr)
		require.Equal(t, kind, opaque.Preview)
		require.True(t, opaque.OldContent.IsNone())
		require.True(t, opaque.NewContent.IsNone())
	}
	// Act and assert a denied rename source prevents reading through its destination.
	restricted := adapter(t, func(path string) bool { return filepath.Base(path) == "app" })
	_, err = restricted.CommitFileContents(t.Context(), root, "HEAD", renamed)
	require.ErrorIs(t, err, review.ErrProtected)
}

// TestHistoricalDiffContentsDirectoryReplacement rejects patches that include additional paths.
func TestHistoricalDiffContentsDirectoryReplacement(t *testing.T) {
	t.Parallel()
	// Arrange a commit that replaces a tracked file with a directory.
	root := repo(t, true)
	fixtureGit(t, root, "rm", "app")
	put(t, root, "app/child", "replacement is not the requested file\n")
	fixtureGit(t, root, "add", ".")
	fixtureGit(t, root, "commit", "-qm", "replace")
	svc := adapter(t)
	// Act and assert the patch and contents both decline an ambiguous selection.
	file, patch, err := svc.CommitFilePatch(t.Context(), root, "HEAD", "app")
	require.NoError(t, err)
	require.Equal(t, review.Inaccessible, file.Preview)
	require.Empty(t, patch)
	got, err := svc.CommitFileContents(t.Context(), root, "HEAD", "app")
	require.NoError(t, err)
	require.Equal(t, review.Inaccessible, got.Preview)
	require.True(t, got.OldContent.IsNone())
	require.True(t, got.NewContent.IsNone())
}
