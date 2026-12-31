//go:build integration

package gitops

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/review"
)

// TestHistoricalDiffSections compares full text, mode-only, empty, binary, and oversized sections
// from base and commit diffs.
func TestHistoricalDiffSections(t *testing.T) {
	t.Parallel()
	// Arrange a modified rename plus empty, mode-only, binary, and oversized blobs.
	root := repo(t, true)
	put(t, root, "script.sh", "#!/bin/sh\necho one\n")
	fixtureGit(t, root, "add", "script.sh")
	fixtureGit(t, root, "commit", "-qm", "add script")
	base := fixtureGit(t, root, "rev-parse", "HEAD")

	const renamed = "renamed\napp"
	fixtureGit(t, root, "mv", "app", renamed)
	put(t, root, renamed, "original\nnew\n")
	require.NoError(t, os.Chmod(filepath.Join(root, "script.sh"), 0o755))
	put(t, root, "empty", "")
	put(t, root, "binary", "\x00")
	put(t, root, "oversized", strings.Repeat("x", review.MaxPreviewBlobBytes+1))
	fixtureGit(t, root, "add", ".")
	fixtureGit(t, root, "commit", "-qm", "change")
	svc := adapter(t)

	// Act and assert both historical scopes use the admitted rename pair with companion metadata note.
	file, got, err := svc.CommittedDiff(t.Context(), root, base, renamed)
	require.NoError(t, err)
	require.Equal(t, review.Text, file.Preview)
	require.Equal(t, "committed", got.Layer)
	require.Equal(t, review.SectionText, got.Kind)
	require.Equal(t, mo.Some("app"), got.OldName)
	require.Equal(t, mo.Some("original\n"), got.OldContent)
	require.Equal(t, mo.Some(renamed), got.NewName)
	require.Equal(t, mo.Some("original\nnew\n"), got.NewContent)
	require.Contains(t, got.MetadataNote.OrEmpty(), "Renamed from")

	_, single, err := svc.CommitFileDiff(t.Context(), root, "HEAD", renamed)
	require.NoError(t, err)
	require.Equal(t, "commit", single.Layer)
	require.Equal(t, got.OldContent, single.OldContent)
	require.Equal(t, got.NewContent, single.NewContent)

	// Act and assert mode-only commit falls back to SectionMetadata with plain_patch.
	_, modeSec, err := svc.CommitFileDiff(t.Context(), root, "HEAD", "script.sh")
	require.NoError(t, err)
	require.Equal(t, review.SectionMetadata, modeSec.Kind)
	require.True(t, modeSec.OldContent.IsNone())
	require.True(t, modeSec.NewContent.IsNone())
	require.Contains(t, modeSec.PlainPatch.OrEmpty(), "new mode 100755")

	// Act and assert absent sides, empty text, and non-text previews are distinct.
	_, empty, err := svc.CommitFileDiff(t.Context(), root, "HEAD", "empty")
	require.NoError(t, err)
	require.Equal(t, review.SectionText, empty.Kind)
	require.True(t, empty.OldContent.IsNone())
	require.Equal(t, mo.Some(""), empty.NewContent)
	for path, kind := range map[string]review.Preview{"binary": review.Binary, "oversized": review.Oversized} {
		meta, opaque, readErr := svc.CommitFileDiff(t.Context(), root, "HEAD", path)
		require.NoError(t, readErr)
		require.Equal(t, kind, meta.Preview)
		require.Equal(t, review.SectionUnavailable, opaque.Kind)
		require.True(t, opaque.OldContent.IsNone())
		require.True(t, opaque.NewContent.IsNone())
		require.True(t, opaque.Diagnostic.IsSome())
	}
	// Act and assert a denied rename source prevents reading through its destination.
	restricted := adapter(t, func(path string) bool { return filepath.Base(path) == "app" })
	_, _, err = restricted.CommitFileDiff(t.Context(), root, "HEAD", renamed)
	require.ErrorIs(t, err, review.ErrProtected)
}

// TestHistoricalDiffDirectoryReplacement rejects selections that include additional paths.
func TestHistoricalDiffDirectoryReplacement(t *testing.T) {
	t.Parallel()
	// Arrange a commit that replaces a tracked file with a directory.
	root := repo(t, true)
	fixtureGit(t, root, "rm", "app")
	put(t, root, "app/child", "replacement is not the requested file\n")
	fixtureGit(t, root, "add", ".")
	fixtureGit(t, root, "commit", "-qm", "replace")
	svc := adapter(t)
	// Act and assert the historical diff declines an ambiguous selection.
	file, got, err := svc.CommitFileDiff(t.Context(), root, "HEAD", "app")
	require.NoError(t, err)
	require.Equal(t, review.Inaccessible, file.Preview)
	require.Equal(t, review.SectionUnavailable, got.Kind)
	require.True(t, got.OldContent.IsNone())
	require.True(t, got.NewContent.IsNone())
}

// TestHistoricalDiffEncodingOnlyAndTrailingNewline checks that EOL-only and BOM-only commits
// fall back to read-only metadata patches while trailing-newline and real CRLF text edits stay SectionText.
func TestHistoricalDiffEncodingOnlyAndTrailingNewline(t *testing.T) {
	t.Parallel()
	// Arrange a repository with committed LF->CRLF, BOM-only, trailing-newline, and changed CRLF files.
	root := repo(t, true)
	put(t, root, "eol.txt", "line1\nline2\n")
	put(t, root, "bom.txt", "alpha\n")
	put(t, root, "trail.txt", "no-newline")
	put(t, root, "crlf-edit.txt", "first\r\nsecond\r\n")
	fixtureGit(t, root, "add", ".")
	fixtureGit(t, root, "commit", "-qm", "base encoding")
	base := fixtureGit(t, root, "rev-parse", "HEAD")

	put(t, root, "eol.txt", "line1\r\nline2\r\n")
	put(t, root, "bom.txt", "\xef\xbb\xbfalpha\n")
	put(t, root, "trail.txt", "no-newline\n")
	put(t, root, "crlf-edit.txt", "first\r\nupdated\r\n")
	fixtureGit(t, root, "add", ".")
	fixtureGit(t, root, "commit", "-qm", "encoding transitions")
	svc := adapter(t)

	// Act and assert EOL-only and BOM-only commits return SectionMetadata with bounded patch and descriptive note.
	for path, wantNote := range map[string]string{
		"eol.txt": "Line endings changed",
		"bom.txt": "UTF-8 BOM changed",
	} {
		_, got, err := svc.CommittedDiff(t.Context(), root, base, path)
		require.NoError(t, err, path)
		require.Equal(t, review.SectionMetadata, got.Kind, path)
		require.True(t, got.OldContent.IsNone(), path)
		require.True(t, got.NewContent.IsNone(), path)
		require.Equal(t, mo.Some(wantNote), got.MetadataNote, path)
		require.NotEmpty(t, got.PlainPatch.OrEmpty(), path)
	}

	// Act and assert trailing-newline addition and changed CRLF text remain SectionText.
	for _, path := range []string{"trail.txt", "crlf-edit.txt"} {
		_, got, err := svc.CommitFileDiff(t.Context(), root, "HEAD", path)
		require.NoError(t, err, path)
		require.Equal(t, review.SectionText, got.Kind, path)
		require.True(t, got.OldContent.IsSome(), path)
		require.True(t, got.NewContent.IsSome(), path)
	}
}
