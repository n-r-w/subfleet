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

// TestLocalDiffSections compares layer-exact sections for unborn additions, renames, and intent-to-add changes.
func TestLocalDiffSections(t *testing.T) {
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

	// Act and assert an empty blob is present as Some(""), distinct from an absent unborn before side,
	// and requesting the absent unstaged layer returns ErrStale.
	got, err := svc.Diff(t.Context(), dir, old, review.LayerStaged)
	require.NoError(t, err)
	require.Len(t, got.Sections, 1)
	sec := got.Sections[0]
	require.Equal(t, "staged", sec.Layer)
	require.Equal(t, review.SectionText, sec.Kind)
	require.True(t, sec.OldContent.IsNone())
	require.Equal(t, mo.Some(""), sec.NewContent)

	_, err = svc.Diff(t.Context(), dir, old, review.LayerUnstaged)
	require.ErrorIs(t, err, review.ErrStale)
	runGit(t, dir, "commit", "-m", "initial")

	// Arrange a staged pure rename with subsequent unstaged text edits at the destination.
	runGit(t, dir, "mv", old, renamed)
	const replacement = "working edit\n"
	writeReviewFile(t, dir, renamed, replacement)

	// Act on local layer and assert staged (pure rename -> metadata) and unstaged (text + content_hash)
	// use distinct layer-specific before paths from one snapshot.
	both, err := svc.Diff(t.Context(), dir, renamed, review.LayerLocal)
	require.NoError(t, err)
	require.Len(t, both.Sections, 2)

	stagedSec, unstagedSec := both.Sections[0], both.Sections[1]
	require.Equal(t, "staged", stagedSec.Layer)
	require.Equal(t, review.SectionMetadata, stagedSec.Kind)
	require.Equal(t, mo.Some(old), stagedSec.OldName)
	require.Equal(t, mo.Some(renamed), stagedSec.NewName)
	require.Contains(t, stagedSec.PlainPatch.OrEmpty(), "rename from")

	require.Equal(t, "unstaged", unstagedSec.Layer)
	require.Equal(t, review.SectionText, unstagedSec.Kind)
	require.Equal(t, mo.Some(renamed), unstagedSec.OldName)
	require.Equal(t, mo.Some(renamed), unstagedSec.NewName)
	require.Equal(t, mo.Some(""), unstagedSec.OldContent)
	require.Equal(t, mo.Some(replacement), unstagedSec.NewContent)

	// Arrange a modified unstaged intent-to-add rename.
	const base = "one long line\ntwo long line\nthree long line\nfour long line\n"
	writeReviewFile(t, dir, renamed, base)
	runGit(t, dir, "add", "--", renamed)
	runGit(t, dir, "commit", "-m", "rename")
	require.NoError(t, os.Remove(filepath.Join(dir, renamed)))
	writeReviewFile(t, dir, moved, base+replacement)
	runGit(t, dir, "add", "-N", "--", moved)

	// Act and assert the unstaged rename uses the original index path and carries a rename metadata note.
	movedDiff, err := svc.Diff(t.Context(), dir, moved, review.LayerUnstaged)
	require.NoError(t, err)
	require.Len(t, movedDiff.Sections, 1)
	movedSec := movedDiff.Sections[0]
	require.Equal(t, review.SectionText, movedSec.Kind)
	require.Equal(t, mo.Some(renamed), movedSec.OldName)
	require.Equal(t, mo.Some(moved), movedSec.NewName)
	require.Equal(t, mo.Some(base), movedSec.OldContent)
	require.Equal(t, mo.Some(base+replacement), movedSec.NewContent)
	require.Contains(t, movedSec.MetadataNote.OrEmpty(), "Renamed from")
}

// TestLocalDiffModeAndTypeChange checks mode-only, text+mode, and tracked type-change (T) section classification.
func TestLocalDiffModeAndTypeChange(t *testing.T) {
	t.Parallel()
	// Arrange a committed regular text file.
	dir := reviewDir(t)
	svc := NewReview(hostfile.New(), "")
	runGit(t, dir, "init", "-b", "work")
	runGit(t, dir, "config", "user.name", "Review")
	runGit(t, dir, "config", "user.email", "review@example.com")
	const initial = "#!/bin/sh\necho hi\n"
	writeReviewFile(t, dir, "run.sh", initial)
	runGit(t, dir, "add", "run.sh")
	runGit(t, dir, "commit", "-m", "initial")

	// Act with a mode-only change (100644 -> 100755) and assert metadata fallback with plain_patch.
	scriptPath := filepath.Join(dir, "run.sh")
	require.NoError(t, os.Chmod(scriptPath, 0o755))
	modeOnly, err := svc.Diff(t.Context(), dir, "run.sh", review.LayerUnstaged)
	require.NoError(t, err)
	require.Len(t, modeOnly.Sections, 1)
	require.Equal(t, review.SectionMetadata, modeOnly.Sections[0].Kind)
	require.True(t, modeOnly.Sections[0].OldContent.IsNone())
	require.True(t, modeOnly.Sections[0].NewContent.IsNone())
	require.Contains(t, modeOnly.Sections[0].PlainPatch.OrEmpty(), "new mode 100755")
	require.Contains(t, modeOnly.Sections[0].MetadataNote.OrEmpty(), "100755")

	// Act with both text and mode changes and assert text kind with companion metadata_note.
	const edited = "#!/bin/sh\necho updated\n"
	require.NoError(t, os.WriteFile(scriptPath, []byte(edited), 0o755))
	textAndMode, err := svc.Diff(t.Context(), dir, "run.sh", review.LayerUnstaged)
	require.NoError(t, err)
	require.Len(t, textAndMode.Sections, 1)
	require.Equal(t, review.SectionText, textAndMode.Sections[0].Kind)
	require.Equal(t, mo.Some(initial), textAndMode.Sections[0].OldContent)
	require.Equal(t, mo.Some(edited), textAndMode.Sections[0].NewContent)
	require.Contains(t, textAndMode.Sections[0].MetadataNote.OrEmpty(), "100755")

	// Act with a tracked type-change (regular file replaced by symlink) and assert metadata fallback.
	require.NoError(t, os.Remove(scriptPath))
	require.NoError(t, os.Symlink("target.sh", scriptPath))
	typeChanged, err := svc.Diff(t.Context(), dir, "run.sh", review.LayerUnstaged)
	require.NoError(t, err)
	require.Len(t, typeChanged.Sections, 1)
	require.Equal(t, review.SectionMetadata, typeChanged.Sections[0].Kind)
	require.Contains(t, typeChanged.Sections[0].PlainPatch.OrEmpty(), "120000")
}

// TestLocalDiffAddAndDelete resolves absent sides of intent-to-add, untracked, and deleted entries.
func TestLocalDiffAddAndDelete(t *testing.T) {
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

	// Act and assert each kind of addition lacks a before side and carries worktree content_hash.
	for _, path := range []string{"intent", "untracked"} {
		got, err := svc.Diff(t.Context(), dir, path, review.LayerUnstaged)
		require.NoError(t, err)
		require.Len(t, got.Sections, 1)
		sec := got.Sections[0]
		require.Equal(t, review.SectionText, sec.Kind)
		require.True(t, sec.OldName.IsNone())
		require.True(t, sec.OldContent.IsNone())
		require.Equal(t, mo.Some(path), sec.NewName)
		require.Equal(t, mo.Some(added), sec.NewContent)
	}
	// Arrange a deletion, then verify both unstaged and staged views as it moves into the index.
	require.NoError(t, os.Remove(filepath.Join(dir, "tracked")))
	for _, selection := range []review.LayerSelection{review.LayerUnstaged, review.LayerStaged} {
		if selection == review.LayerStaged {
			runGit(t, dir, "add", "-u", "tracked")
		}
		// Act and assert each deletion lacks an after side.
		got, err := svc.Diff(t.Context(), dir, "tracked", selection)
		require.NoError(t, err)
		require.Len(t, got.Sections, 1)
		sec := got.Sections[0]
		require.Equal(t, review.SectionText, sec.Kind)
		require.Equal(t, mo.Some("tracked"), sec.OldName)
		require.Equal(t, mo.Some(text), sec.OldContent)
		require.True(t, sec.NewName.IsNone())
		require.True(t, sec.NewContent.IsNone())
	}
}

// TestLocalDiffOpaque denies side bodies for protected, binary, oversized, or escaping entries.
func TestLocalDiffOpaque(t *testing.T) {
	t.Parallel()
	// Arrange a checkout with non-text entries and an escaping untracked symlink.
	dir := reviewDir(t)
	svc := NewReview(hostfile.New(func(path string) bool { return filepath.Base(path) == "protected" }), "")
	runGit(t, dir, "init", "-b", "work")
	writeReviewFile(t, dir, "protected", "secret")
	writeReviewFile(t, dir, "binary", "\x00")
	writeReviewFile(t, dir, "oversized", strings.Repeat("x", review.MaxPreviewBlobBytes+1))
	outside := t.TempDir()
	writeReviewFile(t, outside, "outside", "outside text")
	require.NoError(t, os.Symlink(filepath.Join(outside, "outside"), filepath.Join(dir, "escape")))

	// Act and assert each inaccessible or non-text path returns SectionUnavailable with no text.
	for path, preview := range map[string]review.Preview{
		"binary": review.Binary, "oversized": review.Oversized, "escape": review.Inaccessible,
	} {
		got, err := svc.Diff(t.Context(), dir, path, review.LayerUnstaged)
		require.NoError(t, err)
		require.Equal(t, preview, got.File.Preview)
		require.Len(t, got.Sections, 1)
		sec := got.Sections[0]
		require.Equal(t, review.SectionUnavailable, sec.Kind)
		require.True(t, sec.OldContent.IsNone())
		require.True(t, sec.NewContent.IsNone())
		require.True(t, sec.Diagnostic.IsSome())
	}
	// Act and assert the protected path is rejected outright.
	_, err := svc.Diff(t.Context(), dir, "protected", review.LayerUnstaged)
	require.ErrorIs(t, err, review.ErrProtected)
}

// TestLocalDiffIndependentLayerClassification verifies that opaque HEAD or worktree sides do not taint
// an independent textual layer, and that Git-declared binary attributes are respected per layer.
func TestLocalDiffIndependentLayerClassification(t *testing.T) {
	t.Parallel()
	// Arrange a repo with binary HEAD -> text index -> text worktree, oversized HEAD -> text index -> text worktree,
	// text HEAD -> text index -> oversized worktree, and a .gitattributes binary text-like file.
	dir := reviewDir(t)
	svc := NewReview(hostfile.New(), "")
	runGit(t, dir, "init", "-b", "work")
	runGit(t, dir, "config", "user.name", "Review")
	runGit(t, dir, "config", "user.email", "review@example.com")

	writeReviewFile(t, dir, ".gitattributes", "*.dat binary\n")
	writeReviewFile(t, dir, "bin-to-text.txt", "head\x00binary")
	writeReviewFile(t, dir, "big-to-text.txt", strings.Repeat("h", review.MaxPreviewBlobBytes+1))
	writeReviewFile(t, dir, "text-to-big.txt", "head\n")
	writeReviewFile(t, dir, "attr.dat", "head text\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-m", "initial")

	writeReviewFile(t, dir, "bin-to-text.txt", "stage\n")
	writeReviewFile(t, dir, "big-to-text.txt", "stage\n")
	writeReviewFile(t, dir, "text-to-big.txt", "stage\n")
	writeReviewFile(t, dir, "attr.dat", "stage text\n")
	runGit(t, dir, "add", "bin-to-text.txt", "big-to-text.txt", "text-to-big.txt", "attr.dat")

	writeReviewFile(t, dir, "bin-to-text.txt", "dirty\n")
	writeReviewFile(t, dir, "big-to-text.txt", "dirty\n")
	writeReviewFile(t, dir, "text-to-big.txt", strings.Repeat("w", review.MaxPreviewBlobBytes+1))
	writeReviewFile(t, dir, "attr.dat", "dirty text\n")

	// Act and assert unstaged diffs stay valid SectionText even when HEAD is binary or oversized.
	for path, wantStagedPreview := range map[string]review.Preview{
		"bin-to-text.txt": review.Binary,
		"big-to-text.txt": review.Oversized,
	} {
		unstaged, err := svc.Diff(t.Context(), dir, path, review.LayerUnstaged)
		require.NoError(t, err, path)
		require.Len(t, unstaged.Sections, 1, path)
		require.Equal(t, review.SectionText, unstaged.Sections[0].Kind, path)
		require.Equal(t, mo.Some("stage\n"), unstaged.Sections[0].OldContent, path)
		require.Equal(t, mo.Some("dirty\n"), unstaged.Sections[0].NewContent, path)

		both, err := svc.Diff(t.Context(), dir, path, review.LayerLocal)
		require.NoError(t, err, path)
		require.Len(t, both.Sections, 2, path)
		require.Equal(t, review.SectionUnavailable, both.Sections[0].Kind, path)
		require.Equal(t, wantStagedPreview, both.Sections[0].Preview, path)
		require.Equal(t, review.SectionText, both.Sections[1].Kind, path)
		require.Equal(t, mo.Some("stage\n"), both.Sections[1].OldContent, path)
		require.Equal(t, mo.Some("dirty\n"), both.Sections[1].NewContent, path)
	}

	// Act and assert explicit staged diff stays SectionText when worktree is oversized.
	stagedOnly, err := svc.Diff(t.Context(), dir, "text-to-big.txt", review.LayerStaged)
	require.NoError(t, err)
	require.Len(t, stagedOnly.Sections, 1)
	require.Equal(t, review.SectionText, stagedOnly.Sections[0].Kind)
	require.Equal(t, mo.Some("head\n"), stagedOnly.Sections[0].OldContent)
	require.Equal(t, mo.Some("stage\n"), stagedOnly.Sections[0].NewContent)

	// Act and assert Git-declared binary attribute marks both staged and unstaged sections unavailable/binary.
	for _, sel := range []review.LayerSelection{review.LayerStaged, review.LayerUnstaged} {
		got, attrErr := svc.Diff(t.Context(), dir, "attr.dat", sel)
		require.NoError(t, attrErr, sel)
		require.Len(t, got.Sections, 1, sel)
		require.Equal(t, review.SectionUnavailable, got.Sections[0].Kind, sel)
		require.Equal(t, review.Binary, got.Sections[0].Preview, sel)
	}
}

// TestLocalDiffEncodingOnlyAndTrailingNewline checks that pure EOL/BOM changes fall back to metadata patches
// while trailing-newline changes and real CRLF text edits remain SectionText.
func TestLocalDiffEncodingOnlyAndTrailingNewline(t *testing.T) {
	t.Parallel()
	// Arrange committed LF, BOM-free, no-trailing-newline, and CRLF files.
	dir := reviewDir(t)
	svc := NewReview(hostfile.New(), "")
	runGit(t, dir, "init", "-b", "work")
	runGit(t, dir, "config", "user.name", "Review")
	runGit(t, dir, "config", "user.email", "review@example.com")
	runGit(t, dir, "config", "core.autocrlf", "false")

	writeReviewFile(t, dir, "eol.txt", "a\nb\n")
	writeReviewFile(t, dir, "bom.txt", "hello\n")
	writeReviewFile(t, dir, "trail.txt", "hello")
	writeReviewFile(t, dir, "crlf-edit.txt", "one\r\ntwo\r\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-m", "initial")

	writeReviewFile(t, dir, "eol.txt", "a\r\nb\r\n")
	writeReviewFile(t, dir, "bom.txt", "\xef\xbb\xbfhello\n")
	writeReviewFile(t, dir, "trail.txt", "hello\n")
	writeReviewFile(t, dir, "crlf-edit.txt", "one\r\nthree\r\n")

	// Act and assert pure EOL and BOM changes return SectionMetadata with bounded patch and clear note.
	for path, wantNote := range map[string]string{
		"eol.txt": "Line endings changed",
		"bom.txt": "UTF-8 BOM changed",
	} {
		got, err := svc.Diff(t.Context(), dir, path, review.LayerUnstaged)
		require.NoError(t, err, path)
		require.Len(t, got.Sections, 1, path)
		require.Equal(t, review.SectionMetadata, got.Sections[0].Kind, path)
		require.True(t, got.Sections[0].OldContent.IsNone(), path)
		require.True(t, got.Sections[0].NewContent.IsNone(), path)
		require.Equal(t, mo.Some(wantNote), got.Sections[0].MetadataNote, path)
		require.NotEmpty(t, got.Sections[0].PlainPatch.OrEmpty(), path)
	}

	// Act and assert trailing-newline addition and changed CRLF text remain SectionText.
	for _, path := range []string{"trail.txt", "crlf-edit.txt"} {
		got, err := svc.Diff(t.Context(), dir, path, review.LayerUnstaged)
		require.NoError(t, err, path)
		require.Len(t, got.Sections, 1, path)
		require.Equal(t, review.SectionText, got.Sections[0].Kind, path)
		require.True(t, got.Sections[0].OldContent.IsSome(), path)
		require.True(t, got.Sections[0].NewContent.IsSome(), path)
	}
}

// TestLocalDiffPinnedIndexConsistency verifies that combined sections reuse the pinned index OID from one
// status snapshot even if the index changes concurrently, and return ErrStale when a layer disappears.
func TestLocalDiffPinnedIndexConsistency(t *testing.T) {
	t.Parallel()
	// Arrange a committed file with distinct HEAD, index, and worktree snapshots.
	dir := reviewDir(t)
	svc := NewReview(hostfile.New(), "")
	runGit(t, dir, "init", "-b", "work")
	runGit(t, dir, "config", "user.name", "Review")
	runGit(t, dir, "config", "user.email", "review@example.com")
	writeReviewFile(t, dir, "app.txt", "v0\n")
	runGit(t, dir, "add", "app.txt")
	runGit(t, dir, "commit", "-m", "initial")
	writeReviewFile(t, dir, "app.txt", "v1\n")
	runGit(t, dir, "add", "app.txt")
	writeReviewFile(t, dir, "app.txt", "v2\n")

	status, _, meta, err := svc.readStatus(t.Context(), dir, mo.Some("app.txt"), false)
	require.NoError(t, err)
	require.Len(t, status.Files, 1)
	file := status.Files[0]

	// Act by mutating the index after porcelain status was captured, then building both sections from the snapshot.
	writeReviewFile(t, dir, "app.txt", "v1-other\n")
	runGit(t, dir, "add", "app.txt")
	writeReviewFile(t, dir, "app.txt", "v2\n")

	reader := localDiffReader{
		root:        dir,
		unborn:      status.Unborn,
		file:        &file,
		meta:        meta,
		indexLoaded: false,
		indexBytes:  nil,
		indexErr:    nil,
	}
	stagedSec, err := reader.buildSection(t.Context(), true)
	require.NoError(t, err)
	unstagedSec, err := reader.buildSection(t.Context(), false)
	require.NoError(t, err)

	// Assert staged.NewContent and unstaged.OldContent both come from the pinned index OID ("v1\n").
	require.Equal(t, mo.Some("v0\n"), stagedSec.OldContent)
	require.Equal(t, mo.Some("v1\n"), stagedSec.NewContent)
	require.Equal(t, stagedSec.NewContent, unstagedSec.OldContent)
	require.Equal(t, mo.Some("v2\n"), unstagedSec.NewContent)

	// Act after staging the worktree bytes so the unstaged diff disappears; assert ErrStale.
	runGit(t, dir, "add", "app.txt")
	_, staleErr := reader.buildSection(t.Context(), false)
	require.ErrorIs(t, staleErr, review.ErrStale)
}
