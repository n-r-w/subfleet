//go:build integration

package projectdir

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/review"
	"github.com/n-r-w/subfleet/internal/infra/hostfile"
)

// reviewDir returns a symlink-resolved temporary directory for review integration tests.
func reviewDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	return dir
}

// writeReviewFile creates parent directories and writes content to path inside dir.
func writeReviewFile(t *testing.T, dir, path, content string) {
	t.Helper()
	file := filepath.Join(dir, path)
	require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o700))
	require.NoError(t, os.WriteFile(file, []byte(content), 0o600))
}

// searchPaths projects structured ranked hits onto the relative paths used by ranking assertions.
func searchPaths(ctx context.Context, svc *Review, cwd, query string, limit int) ([]string, bool, error) {
	result, err := svc.Search(ctx, cwd, query, limit)
	paths := make([]string, 0, len(result.Entries))
	for _, entry := range result.Entries {
		if entry.IsDir {
			paths = append(paths, entry.NavPath.OrEmpty())
		} else {
			paths = append(paths, strings.TrimPrefix(entry.AbsPath, cwd+"/"))
		}
	}
	return paths, result.Truncated, err
}

// TestReviewLayers retains both sides of canceling edits, literal rename paths and bounded previews.
func TestReviewLayers(t *testing.T) {
	t.Parallel()
	// Arrange staged changes on an unborn branch with a literal pathspec and a tracked deletion.
	ctx := t.Context()
	dir := reviewDir(t)
	svc := NewReview(hostfile.New(), "")
	runGit(t, dir, "init", "-b", "work")
	runGit(t, dir, "config", "user.name", "Review")
	runGit(t, dir, "config", "diff.noprefix", "true")
	runGit(t, dir, "config", "user.email", "review@example.com")
	const literal = ":(glob)*.db"
	writeReviewFile(t, dir, literal, "zone\n")
	writeReviewFile(t, dir, "old name", "rename\n")
	writeReviewFile(t, dir, "gone", "gone\n")
	runGit(t, dir, "add", ".")
	// Act before the initial commit.
	initial, err := svc.Status(ctx, dir)
	// Assert the branch is present even though HEAD has no object.
	require.NoError(t, err)
	require.True(t, initial.Unborn)
	require.Equal(t, mo.Some("work"), initial.Branch)
	require.Len(t, initial.Files, 3)
	// Arrange mixed edits, rename, untracked, ignored, oversized and binary files.
	runGit(t, dir, "commit", "-m", "base")
	runGit(t, dir, "mv", "old name", "a\tb\nc")
	writeReviewFile(t, dir, literal, "staged\ntwo\n")
	runGit(t, dir, "add", ".")
	writeReviewFile(t, dir, literal, "zone\n")
	require.NoError(t, os.Remove(filepath.Join(dir, "gone")))
	writeReviewFile(t, dir, ".gitignore", "ignored\n")
	writeReviewFile(t, dir, "ignored", "hidden")
	writeReviewFile(t, dir, "new file", "one\ntwo")
	writeReviewFile(t, dir, "binary", "\x00bytes")
	writeReviewFile(t, dir, "big", strings.Repeat("a", 2<<20))
	require.NoError(t, os.Symlink(filepath.Join(t.TempDir(), "secret"), filepath.Join(dir, "link")))
	// Act and assert separate counts; rename source is not an extra status row.
	status, err := svc.Status(ctx, dir)
	require.NoError(t, err)
	require.False(t, status.Unborn)
	byPath := map[string]review.Change{}
	for _, file := range status.Files {
		byPath[file.Path] = file
	}
	require.Len(t, status.Files, 8)
	require.Equal(t, mo.Some("old name"), byPath["a\tb\nc"].Original)
	require.Equal(t, "M", byPath[literal].Index.Status)
	require.Equal(t, "M", byPath[literal].Worktree.Status)
	require.Equal(t, review.Lines{
		Added:   2,
		Removed: 1,
	}, byPath[literal].Index.Lines.MustGet())
	require.Equal(t, review.Lines{
		Added:   1,
		Removed: 2,
	}, byPath[literal].Worktree.Lines.MustGet())
	require.Equal(t, review.Lines{
		Added:   2,
		Removed: 0,
	}, byPath["new file"].Worktree.Lines.MustGet())
	require.Equal(t, review.Binary, byPath["binary"].Preview)
	require.Equal(t, review.Oversized, byPath["big"].Preview)
	require.Equal(t, review.Inaccessible, byPath["link"].Preview)
	// Act by selecting individual paths, including a non-previewable one.
	diff, err := svc.Diff(ctx, dir, literal, review.LayerLocal)
	// Assert only this literal file appears with both staged and unstaged sections.
	require.NoError(t, err)
	require.Len(t, diff.Sections, 2)
	require.Equal(t, "staged", diff.Sections[0].Layer)
	require.Equal(t, review.SectionText, diff.Sections[0].Kind)
	require.Equal(t, mo.Some("staged\ntwo\n"), diff.Sections[0].NewContent)
	require.Equal(t, "unstaged", diff.Sections[1].Layer)
	require.Equal(t, review.SectionText, diff.Sections[1].Kind)
	require.Equal(t, mo.Some("staged\ntwo\n"), diff.Sections[1].OldContent)
	require.Equal(t, mo.Some("zone\n"), diff.Sections[1].NewContent)
	// Act and assert pure rename, deletion, untracked addition and blocked preview outcomes.
	diff, err = svc.Diff(ctx, dir, "a\tb\nc", review.LayerLocal)
	require.NoError(t, err)
	require.Len(t, diff.Sections, 1)
	require.Equal(t, review.SectionMetadata, diff.Sections[0].Kind)
	require.Contains(t, diff.Sections[0].PlainPatch.OrEmpty(), "rename from")
	diff, err = svc.Diff(ctx, dir, "gone", review.LayerLocal)
	require.NoError(t, err)
	require.Len(t, diff.Sections, 1)
	require.Equal(t, review.SectionText, diff.Sections[0].Kind)
	require.Equal(t, mo.Some("gone\n"), diff.Sections[0].OldContent)
	require.True(t, diff.Sections[0].NewContent.IsNone())
	diff, err = svc.Diff(ctx, dir, "new file", review.LayerLocal)
	require.NoError(t, err)
	require.Len(t, diff.Sections, 1)
	require.Equal(t, review.SectionText, diff.Sections[0].Kind)
	require.True(t, diff.Sections[0].OldContent.IsNone())
	require.Equal(t, mo.Some("one\ntwo"), diff.Sections[0].NewContent)
	diff, err = svc.Diff(ctx, dir, "link", review.LayerLocal)
	require.NoError(t, err)
	require.Equal(t, review.Inaccessible, diff.File.Preview)
	require.Len(t, diff.Sections, 1)
	require.Equal(t, review.SectionUnavailable, diff.Sections[0].Kind)
	// Act on an indexed file whose directory was replaced by a symlink.
	writeReviewFile(t, dir, "tree/gone", "text")
	runGit(t, dir, "add", "tree")
	require.NoError(t, os.RemoveAll(filepath.Join(dir, "tree")))
	require.NoError(t, os.Symlink(t.TempDir(), filepath.Join(dir, "tree")))
	paths, _, err := searchPaths(ctx, svc, dir, "tree", 10)
	// Assert an obsolete index entry does not trigger symlink descent or break the entire search.
	require.NoError(t, err)
	require.Empty(t, paths)
	// Act after the untracked file disappears and with an arbitrary traversal.
	require.NoError(t, os.Remove(filepath.Join(dir, "new file")))
	for _, name := range []string{"new file", "../outside", "ignored", "old name"} {
		_, err = svc.Diff(ctx, dir, name, review.LayerLocal)
		// Assert current status membership is required.
		require.ErrorIs(t, err, review.ErrStale)
	}
	// Act with a tracked deletion and an ignored file during search.
	matches, more, err := searchPaths(ctx, svc, dir, "", 20)
	// Assert suggestions omit ignored, deleted and symbolic files.
	require.NoError(t, err)
	require.False(t, more)
	require.ElementsMatch(t, []string{literal, "a\tb\nc", ".gitignore", "big", "binary"}, matches)
}

// TestReviewProtection prevents Git itself from opening a blocked tracked file for comparison.
func TestReviewProtection(t *testing.T) {
	t.Parallel()
	// Arrange a tracked file whose Git clean filter would fail if Git compared its bytes.
	dir := reviewDir(t)
	runGit(t, dir, "init")
	writeReviewFile(t, dir, "denied", "old")
	writeReviewFile(t, dir, "ordinary", "text")
	runGit(t, dir, "add", ".")
	writeReviewFile(t, dir, ".gitattributes", "denied filter=blocked\n")
	runGit(t, dir, "config", "filter.blocked.required", "true")
	runGit(t, dir, "config", "filter.blocked.clean", "false")
	writeReviewFile(t, dir, "denied", "new")
	old := time.Unix(1, 0)
	require.NoError(t, os.Chtimes(filepath.Join(dir, "denied"), old, old))
	svc := NewReview(hostfile.New(func(path string) bool { return filepath.Base(path) == "denied" }), "")
	// Act on the checkout and one allowed file.
	status, err := svc.Status(t.Context(), dir)
	// Assert Git reports the accessible changes, never probing the excluded file to compute status.
	require.NoError(t, err)
	require.Len(t, status.Files, 2)
	require.True(t, status.Restricted)
	diff, err := svc.Diff(t.Context(), dir, "ordinary", review.LayerLocal)
	require.NoError(t, err)
	require.Len(t, diff.Sections, 1)
	require.Equal(t, mo.Some("text"), diff.Sections[0].NewContent)
	// Act directly on the protected name.
	_, err = svc.Diff(t.Context(), dir, "denied", review.LayerLocal)
	// Assert no preview can be selected.
	require.ErrorIs(t, err, review.ErrProtected)
}

// TestReviewConflict checks unmerged files and gitlinks without opening them as ordinary files.
func TestReviewConflict(t *testing.T) {
	t.Parallel()
	// Arrange competing commits and an unmerged worktree.
	dir := reviewDir(t)
	runGit(t, dir, "init", "-b", "main")
	runGit(t, dir, "config", "user.name", "Review")
	runGit(t, dir, "config", "user.email", "review@example.com")
	writeReviewFile(t, dir, "file", "base")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-m", "base")
	runGit(t, dir, "checkout", "-b", "other")
	writeReviewFile(t, dir, "file", "other")
	runGit(t, dir, "commit", "-am", "other")
	runGit(t, dir, "checkout", "main")
	writeReviewFile(t, dir, "file", "main")
	runGit(t, dir, "commit", "-am", "main")
	cmd := exec.CommandContext(t.Context(), gitBinary, "merge", "other")
	cmd.Dir = dir
	require.Error(t, cmd.Run())
	runGit(t, dir, "update-index", "--add", "--cacheinfo", "160000,0000000000000000000000000000000000000001,module")
	svc := NewReview(hostfile.New(), "")
	// Act and assert neither selection returns a misleading text patch.
	for path, want := range map[string]review.Preview{"file": review.Conflict, "module": review.Submodule} {
		diff, err := svc.Diff(t.Context(), dir, path, review.LayerLocal)
		require.NoError(t, err)
		require.Equal(t, want, diff.File.Preview)
		require.NotEmpty(t, diff.Sections)
		for _, sec := range diff.Sections {
			require.Equal(t, review.SectionUnavailable, sec.Kind)
		}
	}
	// Act during a conflict where Git lists the same path for several index stages.
	matches, more, err := searchPaths(t.Context(), svc, dir, "file", 1)
	// Assert duplicates do not falsely signal truncation.
	require.NoError(t, err)
	require.False(t, more)
	require.Equal(t, []string{"file"}, matches)
}

// TestReviewFallback observes nested ignore rules and protection without a Git repository.
func TestReviewFallback(t *testing.T) {
	t.Parallel()
	// Arrange ignored siblings, a child override, a denied directory and an external symlink.
	dir := reviewDir(t)
	writeReviewFile(t, dir, ".gitignore", "*.tmp\nskip/\n")
	writeReviewFile(t, dir, "a/.gitignore", "!keep.tmp\n")
	for _, path := range []string{"a/keep.tmp", "b/keep.tmp", "skip/keep", "secret/keep", ".hg/keep"} {
		writeReviewFile(t, dir, path, "")
	}
	require.NoError(t, os.Symlink(t.TempDir(), filepath.Join(dir, "keep")))
	svc := NewReview(hostfile.New(func(path string) bool { return strings.HasSuffix(path, "/secret") }), "")
	// Act and assert a non-Git directory permits search but not a clean status.
	_, err := svc.Worktree(t.Context(), dir)
	require.ErrorIs(t, err, review.ErrNotRepository)
	matches, more, err := searchPaths(t.Context(), svc, dir, "keep", 10)
	require.NoError(t, err)
	require.False(t, more)
	require.Equal(t, []string{"a/keep.tmp"}, matches)
	// Act and assert a vanished directory is distinguishable from a broken repository.
	_, err = svc.Worktree(t.Context(), filepath.Join(dir, "missing"))
	require.ErrorIs(t, err, review.ErrMissingDirectory)
	writeReviewFile(t, dir, "broken/.git", "gitdir: missing\n")
	_, err = svc.Worktree(t.Context(), filepath.Join(dir, "broken"))
	require.Error(t, err)
	require.NotErrorIs(t, err, review.ErrNotRepository)
	// Act and assert incremental truncation and cancellation.
	for i := range 5 {
		writeReviewFile(t, dir, fmt.Sprintf("match%d", i), "")
	}
	matches, more, err = searchPaths(t.Context(), svc, dir, "match", 2)
	require.NoError(t, err)
	require.True(t, more)
	require.Len(t, matches, 2)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = svc.Search(ctx, dir, "", 2)
	require.ErrorIs(t, err, context.Canceled)
}

// TestReviewUnreadable prevents a successful Git exit with incomplete enumeration from looking clean.
func TestReviewUnreadable(t *testing.T) {
	t.Parallel()
	// Arrange an unreadable directory holding the only worktree change.
	dir := reviewDir(t)
	runGit(t, dir, "init")
	writeReviewFile(t, dir, "hidden/file", "text")
	hidden := filepath.Join(dir, "hidden")
	require.NoError(t, os.Chmod(hidden, 0o100))
	t.Cleanup(func() { require.NoError(t, os.Chmod(hidden, 0o700)) })
	if _, err := os.ReadDir(hidden); err == nil {
		t.Skip("directory is readable with elevated privileges")
	}
	svc := NewReview(hostfile.New(), "")
	// Act and assert neither enumeration reports an empty success.
	_, err := svc.Status(t.Context(), dir)
	require.Error(t, err)
	_, _, err = searchPaths(t.Context(), svc, dir, "", 5)
	require.Error(t, err)
}

// TestReviewGitEnvironment isolates inherited discovery overrides and distinguishes missing Git from clean.
func TestReviewGitEnvironment(t *testing.T) {
	// Arrange a clean, detached checkout and inherited overrides targeting another repository.
	dir := reviewDir(t)
	runGit(t, dir, "init")
	runGit(
		t,
		dir,
		"-c",
		"user.name=Review",
		"-c",
		"user.email=test@example.com",
		"commit",
		"--allow-empty",
		"-m",
		"base",
	)
	runGit(t, dir, "checkout", "--detach")
	other := reviewDir(t)
	runGit(t, other, "init")
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)
	t.Setenv("GIT_INDEX_FILE", t.TempDir())
	svc := NewReview(hostfile.New(), "")
	// Act through the launch grouping and review adapters for the selected directory.
	common, err := New(hostfile.New()).ResolveGitCommonDir(t.Context(), dir)
	require.NoError(t, err)
	root, err := svc.Worktree(t.Context(), dir)
	require.NoError(t, err)
	status, err := svc.Status(t.Context(), dir)
	// Assert both identify the selected checkout, which is detached and clean.
	require.Equal(t, dir, root)
	require.Equal(t, filepath.Join(root, ".git"), common.OrEmpty())
	require.NoError(t, err)
	require.Empty(t, status.Files)
	require.True(t, status.Branch.IsNone())
	require.False(t, status.Unborn)
	// Arrange missing Git and a real file.
	t.Setenv("PATH", t.TempDir())
	writeReviewFile(t, dir, "file", "text")
	// Act and assert search falls back without exposing .git internals while discovery retains the cause.
	_, err = svc.Worktree(t.Context(), dir)
	require.ErrorIs(t, err, review.ErrGitUnavailable)
	require.ErrorIs(t, err, exec.ErrNotFound)
	matches, _, err := searchPaths(t.Context(), svc, dir, "", 2)
	require.NoError(t, err)
	require.Equal(t, []string{"file"}, matches)
}

// TestReviewSearchRanksBeyondLimit verifies exact directories and files beat alphabetically earlier descendants.
func TestReviewSearchRanksBeyondLimit(t *testing.T) {
	t.Parallel()

	// Arrange a Git repo with more alphabetically earlier descendants than limit, plus exact directory/file matches.
	dir := reviewDir(t)
	runGit(t, dir, "init")
	for i := range 10 {
		writeReviewFile(t, dir, fmt.Sprintf("docs/specs/issues/aaa-%02d/problem.md", i), "")
	}
	writeReviewFile(t, dir, "docs/specs/issues/issues.md", "")
	writeReviewFile(t, dir, "web/src/components/Disclosure.tsx", "")
	runGit(t, dir, "add", ".")
	svc := NewReview(hostfile.New(), "")

	// Act: search for "issues" with limit smaller than total matching paths.
	matches, more, err := searchPaths(t.Context(), svc, dir, "issues", 5)

	// Assert exact directory and exact stem file appear first and truncation is still reported.
	require.NoError(t, err)
	require.True(t, more)
	require.Len(t, matches, 5)
	require.Equal(t, "docs/specs/issues/", matches[0])
	require.Equal(t, "docs/specs/issues/issues.md", matches[1])
}
