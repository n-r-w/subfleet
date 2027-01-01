//go:build integration

package gitworktree

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	wsuc "github.com/n-r-w/subfleet/internal/usecase/workspace"
)

// TestWorktreeStatus verifies dirt, ignored files, lock state and distinct merge targets.
func TestWorktreeStatus(t *testing.T) {
	t.Parallel()
	// Arrange an ignored env file and a local-only branch ahead of main.
	root := repo(t)
	put(t, root, ".gitignore", ".env\n")
	fixtureGit(t, root, "add", ".gitignore")
	fixtureGit(t, root, "commit", "-qm", "ignore local env")
	path := filepath.Join(t.TempDir(), "linked")
	fixtureGit(t, root, "worktree", "add", "-qb", "topic", path)
	path, err := filepath.EvalSymlinks(path)
	require.NoError(t, err)
	put(t, path, ".env", "ignored fixture")
	s := New(hostfile.New(), 0)
	ctx := t.Context()
	params := wsuc.StatusParams{
		DisplayOnly:  false,
		KnownLocked:  mo.None[bool](),
		RepoRoot:     root,
		WorktreePath: path,
		BaseRef:      mo.Some("refs/heads/topic"),
	}

	// Act on the clean checkout before it diverges.
	status, err := s.InspectWorktreeStatus(ctx, params)
	// Assert ignored files do not count as dirt, and the distinct main branch proves the merge.
	require.NoError(t, err)
	require.True(t, status.IgnoredPresent)
	require.Zero(t, status.ModifiedCount)
	require.Zero(t, status.UntrackedCount)
	require.True(t, status.Merged)
	require.True(t, status.CanDeleteBranch)

	// Act after divergence, a lock, and two sorts of uncommitted changes.
	fixtureGit(t, path, "commit", "-qm", "unique", "--allow-empty")
	put(t, path, "tracked", "edited")
	put(t, path, "new", "untracked")
	fixtureGit(t, root, "worktree", "lock", path)
	status, err = s.InspectWorktreeStatus(ctx, params)
	// Assert that using the recorded branch itself as base cannot authorize deletion.
	require.NoError(t, err)
	require.Equal(t, 1, status.ModifiedCount)
	require.Equal(t, 1, status.UntrackedCount)
	require.True(t, status.Locked)
	require.False(t, status.Merged)
	require.False(t, status.CanDeleteBranch)
	require.Equal(t, fixtureGit(t, path, "rev-parse", "HEAD"), status.HeadOID.OrEmpty())

	// Act with a policy denying a tracked path.
	restricted := New(hostfile.New(func(p string) bool { return p == filepath.Join(path, "tracked") }), 0)
	_, err = restricted.InspectWorktreeStatus(ctx, params)
	// Assert the result fails closed instead of claiming cleanliness.
	require.ErrorIs(t, err, workspace.ErrWorktreeStatusRestricted)

	// Act on a private configuration redirect and assert status refuses the alternate tree.
	fixtureGit(t, root, "config", "extensions.worktreeConfig", "true")
	fixtureGit(t, path, "config", "--worktree", "core.worktree", t.TempDir())
	_, err = s.InspectWorktreeStatus(ctx, params)
	require.ErrorIs(t, err, workspace.ErrWorktreeNotFound)
}

// TestHiddenTrackedStatus distinguishes sparse absence from local edits hidden by index flags.
func TestHiddenTrackedStatus(t *testing.T) {
	t.Parallel()
	// Arrange a sparse checkout with one excluded file and two flagged files still on disk.
	root := repo(t)
	require.NoError(t, os.Mkdir(filepath.Join(root, "excluded"), 0o700))
	put(t, root, "excluded/sparse", "sparse\n")
	put(t, root, "assumed", "assumed\n")
	fixtureGit(t, root, "add", "--", "excluded", "assumed")
	fixtureGit(t, root, "commit", "-qm", "status fixtures")
	path := filepath.Join(t.TempDir(), "linked")
	fixtureGit(t, root, "worktree", "add", "-qb", "topic", path)
	path, err := filepath.EvalSymlinks(path)
	require.NoError(t, err)
	fixtureGit(t, path, "sparse-checkout", "set", "--cone")
	fixtureGit(t, path, "update-index", "--skip-worktree", "tracked")
	fixtureGit(t, path, "update-index", "--assume-unchanged", "assumed")
	require.NoFileExists(t, filepath.Join(path, "excluded", "sparse"))
	s := New(hostfile.New(), 0)
	params := wsuc.StatusParams{
		DisplayOnly:  false,
		KnownLocked:  mo.None[bool](),
		RepoRoot:     root,
		WorktreePath: path,
		BaseRef:      mo.None[string](),
	}

	// Act on an untouched sparse checkout, then assert absence alone is clean.
	status, err := s.InspectWorktreeStatus(t.Context(), params)
	require.NoError(t, err)
	require.Zero(t, status.ModifiedCount)

	// Act after editing the files whose index flags hide their changes.
	put(t, path, "tracked", "local skip-worktree edit\n")
	put(t, path, "assumed", "local assume-unchanged edit\n")
	status, err = s.InspectWorktreeStatus(t.Context(), params)
	// Assert both existing tracked edits require discard consent.
	require.NoError(t, err)
	require.Equal(t, 2, status.ModifiedCount)

	// Act on a skipped deletion inside the sparse rules, unlike the excluded sparse entry.
	put(t, path, "assumed", "assumed\n")
	require.NoError(t, os.Remove(filepath.Join(path, "tracked")))
	status, err = s.InspectWorktreeStatus(t.Context(), params)
	// Assert one expected file is missing while the excluded file still does not count.
	require.NoError(t, err)
	require.Equal(t, 1, status.ModifiedCount)
}

// TestSubmoduleAndDetachedStatus distinguishes a clean submodule pointer change from submodule dirt.
func TestSubmoduleAndDetachedStatus(t *testing.T) {
	t.Parallel()
	// Arrange a committed submodule and no upstream for the parent.
	root, source := repo(t), repo(t)
	fixtureGit(t, root, "-c", "protocol.file.allow=always", "submodule", "add", "-q", source, "sub")
	fixtureGit(t, root, "commit", "-qm", "add submodule")
	sub := filepath.Join(root, "sub")
	s := New(hostfile.New(), 0)
	ctx := t.Context()
	params := wsuc.StatusParams{
		DisplayOnly:  false,
		KnownLocked:  mo.None[bool](),
		RepoRoot:     root,
		WorktreePath: root,
		BaseRef:      mo.None[string](),
	}

	// Act on a tracked submodule, then assert its own Git metadata is not a nested checkout conflict.
	require.NoError(t, s.FindNestedCheckout(ctx, root))

	// Act with dirty submodule contents, then commit the same contents in the submodule.
	put(t, sub, "tracked", "edited")
	dirty, err := s.InspectWorktreeStatus(ctx, params)
	require.NoError(t, err)
	fixtureGit(t, sub, "commit", "-qam", "advance")
	pointer, err := s.InspectWorktreeStatus(ctx, params)
	// Assert only uncommitted submodule contents set the dirty-submodule flag.
	require.NoError(t, err)
	require.True(t, dirty.DirtySubmodules)
	require.False(t, pointer.DirtySubmodules)
	require.Equal(t, 1, pointer.ModifiedCount)

	// Act after detaching and committing a parent change not on any branch.
	fixtureGit(t, root, "checkout", "-q", "--detach")
	fixtureGit(t, root, "commit", "-qam", "unreferenced")
	detached, err := s.InspectWorktreeStatus(ctx, params)
	// Assert the detached work is surfaced, and no branch deletion is authorized.
	require.NoError(t, err)
	require.True(t, detached.Detached)
	require.True(t, detached.DetachedUnreferencedCommits)
	// Act with the lock already observed in a display inventory.
	params.DisplayOnly, params.KnownLocked = true, mo.Some(true)
	display, err := s.InspectWorktreeStatus(ctx, params)
	// Assert detached display retains lock state without removal evidence.
	require.NoError(t, err)
	require.True(t, display.Locked)
	require.True(t, display.Detached)
	require.False(t, display.DetachedUnreferencedCommits)
	require.True(t, detached.Branch.IsNone())
	require.False(t, detached.CanDeleteBranch)
}

// TestUnbornStatus reads a status for an initialized repo without inventing commit evidence.
func TestUnbornStatus(t *testing.T) {
	t.Parallel()
	// Arrange an empty Git repository whose HEAD already points at main.
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	fixtureGit(t, root, "init", "-q", "-b", "main")
	s := New(hostfile.New(), 0)

	// Act on the checkout before the first commit.
	status, err := s.InspectWorktreeStatus(t.Context(), wsuc.StatusParams{
		DisplayOnly:  false,
		KnownLocked:  mo.None[bool](),
		RepoRoot:     root,
		WorktreePath: root,
		BaseRef:      mo.None[string](),
	})
	// Assert HEAD's symbolic name is available, but not a tip or evidence of merge.
	require.NoError(t, err)
	require.Equal(t, "main", status.Branch.OrEmpty())
	require.True(t, status.HeadOID.IsNone())
	require.False(t, status.Merged)
	require.False(t, status.CanDeleteBranch)

	// Act on branch discovery before the first commit.
	refs, err := s.ListRefs(t.Context(), root)
	// Assert the unborn branch is not offered as a base ref with a usable tip.
	require.NoError(t, err)
	require.Empty(t, refs.Local)
	require.True(t, refs.PickerDefault.IsNone())
}

// TestUnpushedStatus counts actual commits relative to the upstream or remote default.
func TestUnpushedStatus(t *testing.T) {
	t.Parallel()
	// Arrange a remote-tracking default and a local branch ahead by one commit.
	root := repo(t)
	fixtureGit(t, root, "remote", "add", "origin", remoteFixture(t, root))
	fixtureGit(t, root, "fetch", "-q", "origin")
	fixtureGit(t, root, "checkout", "-qb", "topic")
	fixtureGit(t, root, "commit", "-qm", "ahead", "--allow-empty")
	s := New(hostfile.New(), 0)
	params := wsuc.StatusParams{
		DisplayOnly:  false,
		KnownLocked:  mo.None[bool](),
		RepoRoot:     root,
		WorktreePath: root,
		BaseRef:      mo.None[string](),
	}

	// Act with no upstream and then with a configured upstream.
	fallback, err := s.InspectWorktreeStatus(t.Context(), params)
	require.NoError(t, err)
	fixtureGit(t, root, "branch", "--set-upstream-to=origin/main", "topic")
	upstream, err := s.InspectWorktreeStatus(t.Context(), params)
	// Assert both comparisons find the same unpushed commit.
	require.NoError(t, err)
	require.Equal(t, 1, fallback.UnpushedCount.MustGet())
	require.Equal(t, 1, upstream.UnpushedCount.MustGet())
	// Act on the published tip after main catches up.
	fixtureGit(t, root, "branch", "-f", "main", "topic")
	params.BaseRef = mo.Some("refs/heads/main")
	params.DisplayOnly = true
	display, err := s.InspectWorktreeStatus(t.Context(), params)
	// Assert display still counts outgoing commits but does not assess deletion.
	require.NoError(t, err)
	require.Equal(t, 1, display.UnpushedCount.MustGet())
	require.False(t, display.Merged)
	require.False(t, display.CanDeleteBranch)
}

// TestTargetedRemoval verifies Git enforces cleanliness and locks and removes only its target.
func TestTargetedRemoval(t *testing.T) {
	t.Parallel()
	// Arrange clean, dirty, locked and two prunable checkouts.
	root := repo(t)
	base := t.TempDir()
	for _, name := range []string{"clean", "dirty", "locked", "stale", "keep"} {
		fixtureGit(t, root, "worktree", "add", "-qb", name, filepath.Join(base, name))
	}
	path := func(name string) string { return filepath.Join(base, name) }
	put(t, path("dirty"), "untracked", "dirty")
	fixtureGit(t, root, "worktree", "lock", path("locked"))
	require.NoError(t, os.RemoveAll(path("stale")))
	require.NoError(t, os.RemoveAll(path("keep")))
	s := New(hostfile.New(), 0)
	ctx := t.Context()

	// Act on each target using the clean and explicitly forced removal modes.
	require.NoError(t, s.RemoveWorktree(ctx, root, path("clean"), false))
	require.Error(t, s.RemoveWorktree(ctx, root, path("dirty"), false))
	require.NoError(t, s.RemoveWorktree(ctx, root, path("dirty"), true))
	require.Error(t, s.RemoveWorktree(ctx, root, path("locked"), true))
	require.NoError(t, s.RemoveWorktree(ctx, root, path("stale"), false))
	// Assert only the untouched locked and unrelated prunable entries remain.
	entries, err := s.ListLinkedWorktrees(ctx, root)
	require.NoError(t, err)
	require.Len(t, entries, 3)
	for _, entry := range entries[1:] {
		switch filepath.Base(entry.Path) {
		case "keep":
			require.True(t, entry.Prunable)
		case "locked":
			require.True(t, entry.Locked)
		default:
			t.Fatalf("unexpected checkout %q", entry.Path)
		}
	}
}

// TestDeleteBranchCAS removes an exact ref even when main diverged, but preserves an advanced ref.
func TestDeleteBranchCAS(t *testing.T) {
	t.Parallel()
	// Arrange two candidate refs at the same commit, then advance one independently.
	root := repo(t)
	fixtureGit(t, root, "checkout", "-qb", "candidate-tip")
	fixtureGit(t, root, "commit", "-qm", "candidate", "--allow-empty")
	old := fixtureGit(t, root, "rev-parse", "HEAD")
	fixtureGit(t, root, "branch", "delete-me")
	fixtureGit(t, root, "commit", "-qm", "advanced", "--allow-empty")
	fixtureGit(t, root, "branch", "preserve-me")
	advanced := fixtureGit(t, root, "rev-parse", "HEAD")
	fixtureGit(t, root, "checkout", "-qb", "divergent", "main")
	fixtureGit(t, root, "commit", "-qm", "divergent", "--allow-empty")
	s := New(hostfile.New(), 0)

	// Act using the reviewed commit for both deletion attempts.
	deleted := s.DeleteBranchCAS(t.Context(), root, "delete-me", old)
	stale := s.DeleteBranchCAS(t.Context(), root, "preserve-me", old)
	// Assert the divergent main checkout does not affect CAS and mismatched refs survive.
	require.NoError(t, deleted)
	require.Error(t, stale)
	require.Empty(t, fixtureGit(t, root, "branch", "--list", "delete-me"))
	require.Equal(t, advanced, fixtureGit(t, root, "rev-parse", "refs/heads/preserve-me"))
}
