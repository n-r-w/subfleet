//go:build integration

package gitops

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/review"
	"github.com/n-r-w/subfleet/internal/infra/gitworktree"
	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	gituc "github.com/n-r-w/subfleet/internal/usecase/gitops"
)

func fixtureGit(t *testing.T, root string, args ...string) string {
	t.Helper()
	options := []string{
		"-C", root, "-c", "user.name=Subfleet", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false",
	}
	cmd := exec.CommandContext(t.Context(), "git", append(options, args...)...)
	cmd.Env = append(gitEnv(cmd.Environ(), write), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	require.NoErrorf(t, err, "%v: %s", args, out)
	return strings.TrimSpace(string(out))
}

func put(t *testing.T, root, path, text string) {
	t.Helper()
	name := filepath.Join(root, path)
	require.NoError(t, os.MkdirAll(filepath.Dir(name), 0o700))
	require.NoError(t, os.WriteFile(name, []byte(text), 0o600))
}

func repo(t *testing.T, born bool) string {
	t.Helper()
	root := t.TempDir()
	fixtureGit(t, root, "init", "-q", "-b", "main")
	if born {
		put(t, root, "app", "original\n")
		fixtureGit(t, root, "add", "app")
		fixtureGit(t, root, "commit", "-qm", "initial")
	}
	return root
}

func adapter(t *testing.T) *Service {
	t.Helper()
	return New(gitworktree.New(hostfile.New(), 0))
}

func observe(t *testing.T, s *Service, root string) gitops.CheckoutState {
	t.Helper()
	state, err := s.InspectState(t.Context(), root, mo.None[string](), mo.None[string]())
	require.NoError(t, err)
	return state
}

// TestIndexDraftAndCommit keeps later unstaged edits out of both the hash and the commit.
func TestIndexDraftAndCommit(t *testing.T) {
	t.Parallel()
	// Arrange an initially clean index and stage a fix.
	s, root := adapter(t), repo(t, true)
	require.Empty(t, observe(t, s, root).IndexHash)
	put(t, root, "app", "staged fix\n")
	require.NoError(t, s.Stage(t.Context(), root, []string{"app"}, false))
	single := observe(t, s, root).IndexHash
	put(t, root, "second", "additional fix\n")
	fixtureGit(t, root, "add", "second")
	before := observe(t, s, root).IndexHash
	require.NotEqual(t, single, before)
	require.Regexp(t, `^[a-f0-9]{64}$`, before)
	// Act by adding a later unstaged edit and drafting from the index.
	put(t, root, "app", "staged fix\nlater debug\n")
	diff, hash, cut, err := s.StagedDiffForDraft(t.Context(), root, before, 4096)
	// Assert the draft and live state describe both staged files and include branch context.
	require.NoError(t, err)
	require.False(t, cut)
	require.Equal(t, before, hash)
	require.Equal(t, before, observe(t, s, root).IndexHash)
	require.Contains(t, diff, "Branch: main")
	require.Contains(t, diff, "+staged fix")
	require.Contains(t, diff, "+additional fix")
	require.NotContains(t, diff, "later debug")
	// Act with a limited draft budget and commit the same snapshot.
	excerpt, limitedHash, cut, err := s.StagedDiffForDraft(t.Context(), root, before, 11)
	require.NoError(t, err)
	fixtureGit(t, root, "config", "user.name", "Subfleet")
	fixtureGit(t, root, "config", "user.email", "test@example.invalid")
	oid, short, err := s.Commit(t.Context(), root, "commit the fix\n\nbody")
	// Assert only staged content was committed and the working edit survived.
	require.NoError(t, err)
	require.Len(t, excerpt, 11)
	require.True(t, cut)
	require.Equal(t, before, limitedHash)
	require.True(t, strings.HasPrefix(oid, short))
	require.Equal(t, "additional fix", fixtureGit(t, root, "show", "HEAD:second"))
	require.Equal(t, "staged fix", fixtureGit(t, root, "show", "HEAD:app"))
	require.Contains(t, fixtureGit(t, root, "diff"), "+later debug")
	require.Empty(t, observe(t, s, root).IndexHash)
	// Act by drafting an old snapshot, then the current empty index.
	_, _, _, staleErr := s.StagedDiffForDraft(t.Context(), root, before, 4096)
	_, _, _, emptyErr := s.StagedDiffForDraft(t.Context(), root, "", 4096)
	// Assert stale takes precedence over empty, while a matching empty index cannot be drafted.
	require.ErrorIs(t, staleErr, gitops.ErrStaleIndex)
	require.ErrorIs(t, emptyErr, gitops.ErrNothingStaged)

	// Act by adding an intent-to-add entry, then actually staging it.
	put(t, root, "intent", "new\n")
	fixtureGit(t, root, "add", "-N", "intent")
	intent := observe(t, s, root).IndexHash
	require.NoError(t, s.Stage(t.Context(), root, []string{"intent"}, false))
	// Assert both operations invalidate the previous snapshot.
	require.Regexp(t, `^[a-f0-9]{64}$`, intent)
	require.NotEqual(t, intent, observe(t, s, root).IndexHash)
	// Act by removing a different intent-to-add working file before it is staged.
	put(t, root, "absent-intent", "not staged\n")
	fixtureGit(t, root, "add", "-N", "absent-intent")
	beforeRemoval := observe(t, s, root).IndexHash
	require.NoError(t, os.Remove(filepath.Join(root, "absent-intent")))
	// Assert the intent placeholder is still reflected in the index with neither worktree status.
	require.Equal(t, beforeRemoval, observe(t, s, root).IndexHash)

	// Arrange one oversized staged file ahead of a small staged fix to verify fair per-file budgeting.
	put(t, root, "a_generated.txt", strings.Repeat("generated line payload\n", 400))
	put(t, root, "z_fix.go", "package fix\n// small change\n")
	require.NoError(t, s.Stage(t.Context(), root, []string{"a_generated.txt", "z_fix.go"}, false))
	fairHash := observe(t, s, root).IndexHash
	// Act by drafting with a budget smaller than a_generated.txt alone.
	fairDraft, gotHash, fairCut, err := s.StagedDiffForDraft(t.Context(), root, fairHash, 2048)
	// Assert stat summary and the small trailing file stay intact while the huge file is truncated cleanly.
	require.NoError(t, err)
	require.True(t, fairCut)
	require.Equal(t, fairHash, gotHash)
	require.LessOrEqual(t, len(fairDraft), 2048)
	require.Contains(t, fairDraft, "a_generated.txt")
	require.Contains(t, fairDraft, "z_fix.go")
	require.Contains(t, fairDraft, "+// small change")
	require.Contains(t, fairDraft, "...(diff truncated,")
}

// TestInvalidStagedPath rejects incomplete snapshots for both additions and deletions.
func TestInvalidStagedPath(t *testing.T) {
	t.Parallel()
	// Arrange a valid staged edit alongside a filename Git can store but JSON cannot represent.
	s, root := adapter(t), repo(t, true)
	const invalid = "bad-\xff"
	put(t, root, "app", "staged\n")
	fixtureGit(t, root, "add", "app")
	// Insert directly into the index so the fixture also works on UTF-8-only filesystems.
	blob := fixtureGit(t, root, "rev-parse", "HEAD:app")
	fixtureGit(t, root, "update-index", "--add", "--cacheinfo", "100644", blob, invalid)
	// Act and assert inspection cannot issue a partial fingerprint.
	_, err := s.InspectState(t.Context(), root, mo.None[string](), mo.None[string]())
	require.ErrorIs(t, err, gitops.ErrInvalidPath)

	// Arrange a deletion whose name no longer appears in the index.
	fixtureGit(t, root, "commit", "-qm", "base")
	fixtureGit(t, root, "rm", "--cached", "--", invalid)
	// Act and assert the staged status still prevents an incomplete snapshot.
	_, err = s.InspectState(t.Context(), root, mo.None[string](), mo.None[string]())
	require.ErrorIs(t, err, gitops.ErrInvalidPath)
}

// TestDraftRejectsConcurrentStaging injects an external index change between draft sections.
func TestDraftRejectsConcurrentStaging(t *testing.T) {
	// Arrange a staged change and a fixture Git command that stages another version after the stat.
	s, root := adapter(t), repo(t, true)
	put(t, root, "app", "first staged version\n")
	fixtureGit(t, root, "add", "app")
	realGit, err := exec.LookPath("git")
	require.NoError(t, err)
	dir := t.TempDir()
	const wrapper = `#!/bin/sh
"$TEST_REAL_GIT" "$@" || exit $?
for arg in "$@"; do
  if [ "$arg" = --stat ]; then
    printf '%s\n' 'different staged version' > "$TEST_DRAFT_CHECKOUT/app"
    "$TEST_REAL_GIT" -C "$TEST_DRAFT_CHECKOUT" add app || exit $?
    break
  fi
done
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "git"), []byte(wrapper), 0o700))
	t.Setenv("TEST_REAL_GIT", realGit)
	t.Setenv("TEST_DRAFT_CHECKOUT", root)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	// Act by reading the stat followed by a patch after the external staging.
	text, _, _, err := s.StagedDiffForDraft(t.Context(), root, observe(t, s, root).IndexHash, 4096)
	// Assert the adapter never attaches the old fingerprint to a mixed-version draft.
	require.ErrorIs(t, err, gitops.ErrStaleIndex)
	require.Empty(t, text)
}

// TestUnbornUnstage preserves a working file edited after staging and permits branch creation.
func TestUnbornUnstage(t *testing.T) {
	t.Parallel()
	// Arrange a partially edited file before the first commit.
	s, root := adapter(t), repo(t, false)
	put(t, root, "app", "staged\n")
	fixtureGit(t, root, "add", "app")
	put(t, root, "app", "later\n")
	// Act by inspecting, unstaging, and creating a new unborn branch.
	state := observe(t, s, root)
	commits, err := s.RecentCommits(t.Context(), root, 20)
	require.NoError(t, err)
	require.NoError(t, s.Unstage(t.Context(), root, []string{"app"}, false))
	branch, err := s.CheckoutBranch(t.Context(), root, "topic", true)
	// Assert no initial commit was invented or working content lost.
	require.NoError(t, err)
	require.True(t, state.Unborn)
	require.Equal(t, "main", state.Branch.OrEmpty())
	require.Empty(t, commits)
	require.Empty(t, observe(t, s, root).IndexHash)
	require.Empty(t, fixtureGit(t, root, "ls-files"))
	require.Equal(t, "topic", branch.Branch)
	require.Equal(t, "?? app", fixtureGit(t, root, "status", "--porcelain"))
	data, err := os.ReadFile(filepath.Join(root, "app"))
	require.NoError(t, err)
	require.Equal(t, "later\n", string(data))
}

// TestPathMutations separates literal staging, tracked discard, and exact untracked deletion.
func TestPathMutations(t *testing.T) {
	t.Parallel()
	// Arrange one staged edit with later work, a removed track, and untracked leaves.
	root := repo(t, true)
	s := adapter(t)
	put(t, root, "pkg/a*", "original\n")
	put(t, root, "pkg/abc", "original\n")
	put(t, root, "pkg/gone", "restore me\n")
	fixtureGit(t, root, "add", "pkg")
	fixtureGit(t, root, "commit", "-qm", "tracked")
	put(t, root, "pkg/a*", "index\n")
	put(t, root, "pkg/abc", "discard\n")
	require.NoError(t, s.Stage(t.Context(), root, []string{"pkg/a*"}, false))
	require.Equal(t, "pkg/a*", fixtureGit(t, root, "diff", "--cached", "--name-only"))
	put(t, root, "pkg/a*", "later\n")
	put(t, root, "pkg/new", "leave me\n")
	put(t, root, "pkg/another", "another\n")
	put(t, root, ".gitignore", "ignored\n")
	put(t, root, "pkg/ignored", "ignored\n")
	require.NoError(t, os.Remove(filepath.Join(root, "pkg/gone")))
	// Arrange a nested checkout alongside untracked leaves.
	fixtureGit(t, root, "init", "nested")
	put(t, root, "nested/keep", "independent\n")
	// Act by discarding tracked dirt and trying invalid deletes before the valid exact delete.
	require.NoError(t, s.DiscardTracked(t.Context(), root, []string{"pkg"}, false))
	for _, path := range []string{"pkg", "pkg/abc", "pkg/a*", "pkg/ignored", "nested"} {
		_, err := s.DeleteUntracked(t.Context(), root, []string{"pkg/new", path})
		require.ErrorIs(t, err, gitops.ErrNotUntracked)
	}
	require.FileExists(t, filepath.Join(root, "pkg/new"))
	deleted, err := s.DeleteUntracked(t.Context(), root, []string{"pkg/new"})
	// Assert only the selected untracked leaf went away, with the index unaltered.
	require.NoError(t, err)
	require.Equal(t, []string{"pkg/new"}, deleted)
	require.FileExists(t, filepath.Join(root, "pkg/gone"))
	require.NoFileExists(t, filepath.Join(root, "pkg/new"))
	require.Empty(t, fixtureGit(t, root, "diff", "--", "pkg"))
	require.Equal(t, "pkg/a*", fixtureGit(t, root, "diff", "--cached", "--name-only"))
	// Act by staging and unstaging all paths.
	require.NoError(t, s.Stage(t.Context(), root, nil, true))
	require.Contains(t, fixtureGit(t, root, "diff", "--cached", "--name-only"), "pkg/another")
	// Assert no gitlink or nested file was added or removed.
	require.Empty(t, fixtureGit(t, root, "ls-files", "--", "nested"))
	require.FileExists(t, filepath.Join(root, "nested/keep"))
	require.NoError(t, s.Unstage(t.Context(), root, nil, true))
	// Assert the index is clear but the changed working file was not reset.
	require.Empty(t, observe(t, s, root).IndexHash)
	require.Contains(t, fixtureGit(t, root, "diff", "--", "pkg/a*"), "+index")
	// Act on an untracked replacement at a path with a staged deletion.
	fixtureGit(t, root, "rm", "pkg/gone")
	put(t, root, "pkg/gone", "untracked replacement\n")
	_, err = s.DeleteUntracked(t.Context(), root, []string{"pkg/gone"})
	// Assert the additional staged record excludes the path from exact leaf deletion.
	require.ErrorIs(t, err, gitops.ErrNotUntracked)
	require.FileExists(t, filepath.Join(root, "pkg/gone"))
}

// TestDiscardObstruction leaves an untracked directory occupying a deleted tracked path untouched.
func TestDiscardObstruction(t *testing.T) {
	t.Parallel()
	// Arrange a file deleted from disk and replaced by an untracked directory.
	s, root := adapter(t), repo(t, true)
	require.NoError(t, os.Remove(filepath.Join(root, "app")))
	put(t, root, "app/keep", "untracked\n")
	// Act by discarding the tracked deletion.
	err := s.DiscardTracked(t.Context(), root, nil, true)
	// Assert Git reports the obstruction rather than removing the directory.
	require.Error(t, err)
	require.FileExists(t, filepath.Join(root, "app/keep"))
	require.Equal(t, "app", fixtureGit(t, root, "diff", "--name-only"))
}

// TestHistoryAndDrafts compares the selected source, preserves renames,
// and retains reviewable single-file patches from commits.
func TestHistoryAndDrafts(t *testing.T) {
	t.Parallel()
	// Arrange a branch with a normal edit, a binary file, a large file and a rename.
	root := repo(t, true)
	s := adapter(t)
	put(t, root, "original", "original\n")
	fixtureGit(t, root, "add", "original")
	fixtureGit(t, root, "commit", "-qm", "rename input")
	fixtureGit(t, root, "switch", "-qc", "feature")
	fixtureGit(t, root, "mv", "original", "renamed.txt")
	put(t, root, "app", "feature only\n")
	put(t, root, "binary", "bytes\x00data")
	put(t, root, "large", strings.Repeat("a", (1<<20)+1))
	fixtureGit(t, root, "add", "-A")
	draft, _, _, err := s.StagedDiffForDraft(t.Context(), root, observe(t, s, root).IndexHash, 4096)
	require.NoError(t, err)
	require.Contains(t, draft, "renamed.txt")
	fixtureGit(t, root, "commit", "-qm", "feature commit")
	oid := fixtureGit(t, root, "rev-parse", "HEAD")
	put(t, root, "app", "local edit only\n")
	// Act by reading history and drafting the selected branch pair, including when not on source.
	state, err := s.InspectState(t.Context(), root, mo.Some("missing"), mo.Some("main"))
	require.NoError(t, err)
	changes, err := s.CommittedChanges(t.Context(), root, "main")
	require.NoError(t, err)
	recent, err := s.RecentCommits(t.Context(), root, 1)
	require.NoError(t, err)
	detail, err := s.CommitDetail(t.Context(), root, oid)
	require.NoError(t, err)
	file, section, err := s.CommittedDiff(t.Context(), root, "main", "app")
	require.NoError(t, err)
	_, commitSection, err := s.CommitFileDiff(t.Context(), root, oid, "app")
	require.NoError(t, err)
	renamed, _, err := s.CommitFileDiff(t.Context(), root, oid, "renamed.txt")
	require.NoError(t, err)
	require.Equal(t, "original", renamed.OldPath.OrEmpty())
	fixtureGit(t, root, "checkout", "-qf", "main")
	put(t, root, "app", "local edit only\n")
	text, cut, err := s.ReviewDiffForDraft(t.Context(), root, "feature", "main", 4096)
	// Assert all panels and the draft are anchored in committed scope.
	require.NoError(t, err)
	require.True(t, cut)
	require.LessOrEqual(t, len(text), 4096)
	require.Contains(t, text, "Source branch: feature")
	require.Contains(t, text, "Target branch: main")
	require.Contains(t, text, "+feature only")
	require.Equal(t, "main", state.BaseRef.OrEmpty())
	require.Equal(t, 1, changes.CommitCount)
	require.Equal(t, detail.Files, changes.Files)
	require.Len(t, recent, 1)
	require.Equal(t, oid, recent[0].OID)
	require.Equal(t, "app", file.Path)
	require.Equal(t, 1, file.Added.OrEmpty())
	require.Equal(t, review.Text, file.Preview)
	require.Equal(t, section.OldContent, commitSection.OldContent)
	require.Equal(t, section.NewContent, commitSection.NewContent)

	// Act by drafting in the opposite direction, with no commits to propose.
	empty, _, emptyErr := s.ReviewDiffForDraft(t.Context(), root, "main", "feature", 4096)
	// Assert the adapter rejects the empty range rather than extracting draft input.
	require.ErrorIs(t, emptyErr, gitops.ErrReviewNotReady)
	require.Empty(t, empty)
	require.Contains(t, text, "feature commit")
	require.Contains(t, section.NewContent.OrEmpty(), "feature only")
	require.NotContains(t, text, "local edit only")
	require.Contains(t, text, "renamed.txt")
	for path, want := range map[string]review.Preview{"binary": review.Binary, "large": review.Oversized} {
		entry, opaqueSection, patchErr := s.CommitFileDiff(t.Context(), root, oid, path)
		require.NoError(t, patchErr)
		require.Equal(t, want, entry.Preview)
		require.Equal(t, review.SectionUnavailable, opaqueSection.Kind)
	}
}

// TestMergeCommitHistory shows each file introduced by a merge relative to its first parent.
func TestMergeCommitHistory(t *testing.T) {
	t.Parallel()

	// Arrange a two-parent merge with a distinct change on each side.
	root := repo(t, true)
	s := adapter(t)
	const mergedFile = "merged.txt"
	fixtureGit(t, root, "switch", "-qc", "feature")
	put(t, root, mergedFile, "from feature\n")
	fixtureGit(t, root, "add", mergedFile)
	fixtureGit(t, root, "commit", "-qm", "add feature file")
	fixtureGit(t, root, "switch", "-q", "main")
	put(t, root, "app", "main only\n")
	fixtureGit(t, root, "commit", "-qam", "edit app on main")
	fixtureGit(t, root, "merge", "--no-ff", "-qm", "merge feature", "feature")
	oid := fixtureGit(t, root, "rev-parse", "HEAD")

	// Act by reading the merge detail and the diff section of its introduced file.
	detail, detailErr := s.CommitDetail(t.Context(), root, oid)
	file, sec, patchErr := s.CommitFileDiff(t.Context(), root, oid, mergedFile)

	// Assert each response shows the addition relative to main, not the feature parent.
	require.NoError(t, detailErr)
	require.Len(t, detail.Files, 1)
	require.Equal(t, mergedFile, detail.Files[0].Path)
	require.Equal(t, 1, detail.Files[0].Added.OrEmpty())
	require.NoError(t, patchErr)
	require.Equal(t, mergedFile, file.Path)
	require.Equal(t, review.SectionText, sec.Kind)
	require.True(t, sec.OldContent.IsNone())
	require.Equal(t, mo.Some("from feature\n"), sec.NewContent)
}

// TestRemoteOperations publishes, fetches and safely pulls or refuses divergent/stale remote updates.
func TestRemoteOperations(t *testing.T) {
	t.Parallel()
	// Arrange a local bare remote and an independent writer.
	s, root := adapter(t), repo(t, true)
	remote, peer := t.TempDir(), t.TempDir()
	fixtureGit(t, remote, "init", "--bare", "-q", "-b", "main")
	fixtureGit(t, root, "remote", "add", "origin", remote)
	params := gituc.PushParams{
		Root:                root,
		Remote:              "origin",
		DestinationBranch:   "main",
		SetUpstream:         true,
		ForceWithLease:      false,
		ExpectedUpstreamOID: mo.None[string](),
	}
	published, err := s.Push(t.Context(), params)
	require.NoError(t, err)
	require.True(t, published.SetUpstream)
	fixtureGit(t, peer, "clone", "-q", remote, ".")
	tip := observe(t, s, root).HeadOID
	put(t, peer, "app", "remote change\n")
	fixtureGit(t, peer, "add", "app")
	fixtureGit(t, peer, "commit", "-qm", "remote")
	fixtureGit(t, peer, "push", "-q")
	fixtureGit(t, root, "config", "pull.autoStash", "true")
	fixtureGit(t, root, "config", "merge.autoStash", "true")
	// Act by fetching, pulling with overwrite risk, then pulling a clean checkout.
	fetched, err := s.Fetch(t.Context(), root, mo.None[string]())
	require.NoError(t, err)
	require.Equal(t, "origin", fetched.Remote)
	state := observe(t, s, root)
	put(t, root, "app", "local edit\n")
	_, err = s.PullFFOnly(t.Context(), root)
	require.ErrorIs(t, err, gitops.ErrCheckoutConflict)
	require.NoError(t, s.DiscardTracked(t.Context(), root, nil, true))
	pulled, err := s.PullFFOnly(t.Context(), root)
	// Assert tracking and the actual fast-forward result without stashing local edits.
	require.NoError(t, err)
	require.Equal(t, 1, state.Behind)
	require.Equal(t, "origin/main", state.Upstream.OrEmpty())
	require.Equal(t, "origin", state.UpstreamRemote.OrEmpty())
	require.Equal(t, "main", state.UpstreamBranch.OrEmpty())
	require.Equal(t, tip, pulled.PreviousHeadOID)
	require.Equal(t, state.UpstreamOID.OrEmpty(), pulled.HeadOID)
	// Arrange divergent tips and stage an uncommitted file unrelated to both pushes.
	fixtureGit(t, root, "commit", "-qm", "local", "--allow-empty")
	fixtureGit(t, peer, "commit", "-qm", "remote again", "--allow-empty")
	fixtureGit(t, peer, "push", "-q")
	put(t, root, "staged", "do not send\n")
	fixtureGit(t, root, "add", "staged")
	// Act by pulling, pushing without force, and trying a stale explicit lease.
	_, err = s.PullFFOnly(t.Context(), root)
	require.ErrorIs(t, err, gitops.ErrDiverged)
	params.SetUpstream = false
	rejected, err := s.Push(t.Context(), params)
	require.Error(t, err)
	require.Equal(t, gitops.PushErrorNonFastForward, rejected.ErrorKind.OrEmpty())
	params.ForceWithLease = true
	params.ExpectedUpstreamOID = mo.Some(pulled.HeadOID)
	_, err = s.Push(t.Context(), params)
	// Assert no fallback sent the divergent commit or consumed staged contents.
	require.ErrorIs(t, err, gitops.ErrLeaseRejected)
	require.Equal(t, fixtureGit(t, peer, "rev-parse", "HEAD"), fixtureGit(t, remote, "rev-parse", "HEAD"))
	require.Equal(t, "staged", fixtureGit(t, root, "diff", "--cached", "--name-only"))

	// Act by fetching from a configured remote whose repository does not exist.
	missing := filepath.Join(t.TempDir(), "missing.git")
	fixtureGit(t, root, "remote", "set-url", "origin", missing)
	_, err = s.Fetch(t.Context(), root, mo.Some("origin"))

	// Assert the upstream failure retains its original exit error and stderr.
	var command *gitops.CommandError
	require.ErrorAs(t, err, &command)
	var exit *exec.ExitError
	require.ErrorAs(t, command.Cause, &exit)
	require.ErrorContains(t, err, missing)
	require.Equal(t, command.Cause.Error(), err.Error())
}

// TestCheckoutEdges admits detached branch creation and observes conflicts without dropping local state.
func TestCheckoutEdges(t *testing.T) {
	t.Parallel()
	// Arrange a target branch with an ignored local path and a divergent edit.
	s, root := adapter(t), repo(t, true)
	fixtureGit(t, root, "switch", "-qc", "target")
	put(t, root, "protected-local", "remote version\n")
	put(t, root, "app", "target\n")
	fixtureGit(t, root, "add", "-A")
	fixtureGit(t, root, "commit", "-qm", "target")
	fixtureGit(t, root, "switch", "-q", "main")
	put(t, root, ".gitignore", "protected-local\n")
	put(t, root, "protected-local", "local version\n")
	// Act by attempting a switch over an ignored file and creating from detached HEAD.
	_, err := s.CheckoutBranch(t.Context(), root, "target", false)
	require.ErrorIs(t, err, gitops.ErrCheckoutConflict)
	fixtureGit(t, root, "switch", "-q", "--detach")
	detached := observe(t, s, root)
	_, err = s.CheckoutBranch(t.Context(), root, "topic", true)
	// Assert the ignored file and detached observation survived unchanged.
	require.NoError(t, err)
	require.True(t, detached.Detached)
	require.True(t, detached.Branch.IsNone())
	require.Empty(t, detached.Remotes)
	data, err := os.ReadFile(filepath.Join(root, "protected-local"))
	require.NoError(t, err)
	require.Equal(t, "local version\n", string(data))
	// Arrange and act on an unresolved merge.
	require.NoError(t, os.Remove(filepath.Join(root, "protected-local")))
	put(t, root, "app", "topic\n")
	fixtureGit(t, root, "add", "app")
	fixtureGit(t, root, "commit", "-qm", "topic")
	cmd := exec.CommandContext(
		t.Context(), "git", "-C", root, "-c", "user.name=Test", "-c", "user.email=t@example.invalid", "merge", "target",
	)
	cmd.Env = append(gitEnv(cmd.Environ(), write), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	// Assert the actual conflict appears in live checkout state.
	require.Error(t, err)
	require.Contains(t, string(out), "CONFLICT")
	conflicted := observe(t, s, root)
	require.True(t, conflicted.HasConflicts)
	require.Equal(t, []string{"app"}, conflicted.ConflictFiles)
}

// TestIsAncestor verifies local commit ancestry checks and degrades missing objects to false.
func TestIsAncestor(t *testing.T) {
	t.Parallel()
	// Arrange a two-commit linear chain first -> second.
	s, root := adapter(t), repo(t, true)
	first := fixtureGit(t, root, "rev-parse", "HEAD")
	put(t, root, "app", "second\n")
	fixtureGit(t, root, "add", "app")
	fixtureGit(t, root, "commit", "-qm", "second")
	second := fixtureGit(t, root, "rev-parse", "HEAD")
	const missingOID = "0000000000000000000000000000000000000000"

	// Act across ancestor, reverse, missing, and invalid OID pairs.
	ancestor, err := s.IsAncestor(t.Context(), root, first, second)
	require.NoError(t, err)
	reverse, err := s.IsAncestor(t.Context(), root, second, first)
	require.NoError(t, err)
	missing, err := s.IsAncestor(t.Context(), root, first, missingOID)
	require.NoError(t, err)
	invalid, err := s.IsAncestor(t.Context(), root, "not-an-oid", second)
	require.NoError(t, err)

	// Assert ancestry direction matches Git history and missing or invalid OIDs return false without error.
	require.True(t, ancestor)
	require.False(t, reverse)
	require.False(t, missing)
	require.False(t, invalid)
}
