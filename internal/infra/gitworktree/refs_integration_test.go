//go:build integration

package gitworktree

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	wsuc "github.com/n-r-w/subfleet/internal/usecase/workspace"
)

// remoteFixture creates a local bare remote seeded from source.
func remoteFixture(t *testing.T, source string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "remote.git")
	fixtureGit(t, source, "clone", "--bare", "-q", source, dir)
	return dir
}

// TestRefsAndFetch verifies preferred-remote defaults and local tracking after fetch.
func TestRefsAndFetch(t *testing.T) {
	t.Parallel()
	// Arrange two local remotes and a tracking branch that will fall behind.
	root := repo(t)
	source := repo(t)
	fixtureGit(t, source, "branch", "master")
	fixtureGit(t, source, "branch", "special")
	origin, other := remoteFixture(t, source), remoteFixture(t, source)
	fixtureGit(t, root, "remote", "add", "origin", origin)
	fixtureGit(t, root, "remote", "add", "alpha", other)
	fixtureGit(t, root, "fetch", "-q", "--all")
	fixtureGit(t, root, "branch", "--track", "stale", "origin/master")
	fixtureGit(t, root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/special")
	fixtureGit(t, source, "checkout", "-q", "master")
	fixtureGit(t, source, "commit", "-qm", "ahead", "--allow-empty")
	fixtureGit(t, source, "push", "-q", origin, "master")
	s := New(hostfile.New(), 0)
	ctx := t.Context()

	// Act by fetching origin and listing refs.
	require.NoError(t, s.FetchRemote(ctx, root, "origin"))
	refs, err := s.ListRefs(ctx, root)
	// Assert the default is origin's symbolic HEAD, and tracking reports the stale branch.
	require.NoError(t, err)
	require.Equal(t, []string{"alpha", "origin"}, refs.Remotes)
	require.Equal(t, "origin", refs.DefaultRemote.OrEmpty())
	require.Equal(t, "refs/remotes/origin/special", refs.DefaultRef.OrEmpty())
	require.Len(t, refs.Remote, 6)
	require.Len(t, refs.Local, 2)
	require.Equal(t, "stale", refs.Local[1].Name)
	require.Equal(t, "origin/master", refs.Local[1].Upstream.OrEmpty())
	require.Equal(t, 1, refs.Local[1].Behind.MustGet())
	require.Equal(t, 0, refs.Local[1].Ahead.MustGet())
	require.False(t, refs.Local[1].CommittedAt.IsZero())

	// Act with a symbolic remote default missing locally.
	observed, err := s.ObserveRefs(ctx, root)
	// Assert unrelated local main cannot displace the remote default.
	require.NoError(t, err)
	require.Equal(t, refs.DefaultRef, observed.RemoteDefaultRef)
	require.True(t, observed.LocalDefaultRef.IsNone())

	// Act without the symbolic default, then without origin/main.
	fixtureGit(t, root, "symbolic-ref", "--delete", "refs/remotes/origin/HEAD")
	refs, err = s.ListRefs(ctx, root)
	// Assert main takes precedence over master.
	require.NoError(t, err)
	require.Equal(t, "refs/remotes/origin/main", refs.DefaultRef.OrEmpty())
	fixtureGit(t, root, "update-ref", "-d", "refs/remotes/origin/main")
	refs, err = s.ListRefs(ctx, root)
	// Assert only known conventional fallbacks qualify.
	require.NoError(t, err)
	require.Equal(t, "refs/remotes/origin/master", refs.DefaultRef.OrEmpty())
	fixtureGit(t, root, "update-ref", "-d", "refs/remotes/origin/master")
	refs, err = s.ListRefs(ctx, root)
	require.NoError(t, err)
	require.True(t, refs.DefaultRef.IsNone())

	// Act without an observed remote default.
	observed, err = s.ObserveRefs(ctx, root)
	// Assert local fallback remains available only for comparison.
	require.NoError(t, err)
	require.True(t, observed.RemoteDefaultRef.IsNone())
	require.Equal(t, "refs/heads/main", observed.LocalDefaultRef.OrEmpty())

	// Arrange an offline remote and act on it.
	fixtureGit(t, root, "remote", "set-url", "origin", origin+"-missing")
	err = s.FetchRemote(ctx, root, "origin")
	// Assert Git's two separated diagnostics survive the adapter.
	require.ErrorContains(t, err, origin+"-missing")
	require.ErrorContains(t, err, "Could not read from remote repository")

	// Act when no origin is configured but more than one remote remains.
	fixtureGit(t, root, "remote", "remove", "origin")
	fixtureGit(t, root, "remote", "add", "zeta", origin)
	refs, err = s.ListRefs(ctx, root)
	// Assert the first sorted remote supplies the authoritative default.
	require.NoError(t, err)
	require.Equal(t, "alpha", refs.DefaultRemote.OrEmpty())
	require.Equal(t, "refs/remotes/alpha/main", refs.DefaultRef.OrEmpty())
}

// TestLocalRefs verifies the main checkout branch is only a picker fallback.
func TestLocalRefs(t *testing.T) {
	t.Parallel()
	// Arrange a local-only repo, then rename main to a non-default branch.
	root := repo(t)
	s := New(hostfile.New(), 0)
	ctx := t.Context()
	// Act before and after the rename.
	conventional, err := s.ListRefs(ctx, root)
	require.NoError(t, err)
	fixtureGit(t, root, "branch", "-m", "topic")
	refs, err := s.ListRefs(ctx, root)
	// Assert only a conventional name is authoritative, and the picker still has a useful default.
	require.NoError(t, err)
	require.Equal(t, "refs/heads/main", conventional.DefaultRef.OrEmpty())
	require.True(t, refs.DefaultRemote.IsNone())
	require.True(t, refs.DefaultRef.IsNone())
	require.Equal(t, "refs/heads/topic", refs.PickerDefault.OrEmpty())
}

// TestAddWorktreeModes verifies creation starts at the right commit and never detaches a local branch.
func TestAddWorktreeModes(t *testing.T) {
	t.Parallel()
	// Arrange a stale local main checkout, an ahead remote and an unoccupied local branch.
	root := repo(t)
	remote := remoteFixture(t, root)
	fixtureGit(t, root, "push", "-q", remote, "main:refs/heads/master", "main:refs/heads/remote-only")
	fixtureGit(t, root, "remote", "add", "origin", remote)
	fixtureGit(t, root, "checkout", "-qb", "ahead")
	fixtureGit(t, root, "commit", "-qm", "ahead", "--allow-empty")
	fixtureGit(t, root, "push", "-q", remote, "ahead:refs/heads/master")
	fixtureGit(t, root, "checkout", "-q", "main")
	fixtureGit(t, root, "fetch", "-q", "origin")
	fixtureGit(t, root, "branch", "local-only")
	s := New(hostfile.New(), 0)
	ctx := t.Context()
	paths := t.TempDir()
	first, second, third := filepath.Join(paths, "new"), filepath.Join(paths, "remote"), filepath.Join(paths, "local")

	// Arrange a config lock held by another writer while creating a fresh non-tracking branch.
	lock := filepath.Join(root, ".git", "config.lock")
	require.NoError(t, os.WriteFile(lock, []byte("other writer"), 0o600))

	// Act by creating the fresh non-tracking branch.
	oid, err := s.ResolveCommitOID(ctx, root, "refs/remotes/origin/master")
	require.NoError(t, err)
	require.NoError(t, s.CheckRefFormat(ctx, "new-branch"))
	require.ErrorIs(t, s.CheckRefFormat(ctx, "--help"), workspace.ErrInvalidRequest)
	require.ErrorIs(t, s.CheckRefFormat(ctx, "bad..branch"), workspace.ErrInvalidRequest)
	_, emptyErr := s.ResolveCommitOID(ctx, root, "")
	require.Error(t, emptyErr)
	require.NoError(t, s.AddWorktree(ctx, wsuc.AddWorktreeParams{
		RepoRoot:   root,
		TargetPath: first,
		Branch:     "new-branch",
		BaseRef:    oid,
		Mode:       wsuc.AddNewBranch,
	}))
	// Assert the non-tracking branch was created without touching the foreign lock.
	lockContents, err := os.ReadFile(lock)
	require.NoError(t, err)
	require.Equal(t, "other writer", string(lockContents))
	require.NoError(t, os.Remove(lock))

	// Act through the remaining creation modes, which may write tracking configuration.
	require.NoError(t, s.AddWorktree(ctx, wsuc.AddWorktreeParams{
		RepoRoot:   root,
		TargetPath: second,
		Branch:     "remote-only",
		BaseRef:    "refs/remotes/origin/remote-only",
		Mode:       wsuc.AddRemoteBranch,
	}))
	require.NoError(t, s.AddWorktree(ctx, wsuc.AddWorktreeParams{
		RepoRoot:   root,
		TargetPath: third,
		Branch:     "local-only",
		BaseRef:    "",
		Mode:       wsuc.AddLocalBranch,
	}))
	// Assert the exact new tip, tracking configuration and all three attached HEADs.
	require.Equal(t, fixtureGit(t, root, "rev-parse", "origin/master"), fixtureGit(t, first, "rev-parse", "HEAD"))
	require.Equal(t, "new-branch", fixtureGit(t, first, "symbolic-ref", "--short", "HEAD"))
	require.Empty(t, fixtureGit(t, first, "for-each-ref", "--format=%(upstream)", "refs/heads/new-branch"))
	require.Equal(
		t,
		"refs/remotes/origin/remote-only",
		fixtureGit(t, second, "rev-parse", "--symbolic-full-name", "@{upstream}"),
	)
	require.Equal(t, "local-only", fixtureGit(t, third, "symbolic-ref", "--short", "HEAD"))

	// Act by removing the tracked checkout and CAS-deleting its branch.
	require.NoError(t, s.RemoveWorktree(ctx, root, second, false))
	require.NoError(t, s.DeleteBranchCAS(ctx, root, "remote-only", fixtureGit(t, root, "rev-parse", "remote-only")))
	// Assert successful deletion drops tracking but keeps unrelated branch settings.
	require.NotContains(t, fixtureGit(t, root, "config", "--list"), "branch.remote-only.remote=")

	// Arrange stale upstream configuration left by an external ref deletion.
	fixtureGit(t, root, "config", "branch.remote-only.remote", "origin")
	fixtureGit(t, root, "config", "branch.remote-only.merge", "refs/heads/remote-only")
	fixtureGit(t, root, "config", "branch.remote-only.description", "keep this")
	// Act by reusing the absent branch name in no-track mode.
	require.NoError(t, s.AddWorktree(ctx, wsuc.AddWorktreeParams{
		RepoRoot:   root,
		TargetPath: second,
		Branch:     "remote-only",
		BaseRef:    oid,
		Mode:       wsuc.AddNewBranch,
	}))
	// Assert stale tracking is not inherited and unrelated configuration is unchanged.
	require.Empty(t, fixtureGit(t, root, "for-each-ref", "--format=%(upstream)", "refs/heads/remote-only"))
	require.Equal(t, "keep this", fixtureGit(t, root, "config", "branch.remote-only.description"))

	// Act on a revision that is not a local branch and on an unrecognized creation mode.
	invalid := filepath.Join(paths, "invalid")
	notLocal := s.AddWorktree(ctx, wsuc.AddWorktreeParams{
		RepoRoot:   root,
		TargetPath: invalid,
		Branch:     "HEAD",
		BaseRef:    "",
		Mode:       wsuc.AddLocalBranch,
	})
	badMode := s.AddWorktree(ctx, wsuc.AddWorktreeParams{
		RepoRoot:   root,
		TargetPath: invalid,
		Branch:     "local-only",
		BaseRef:    "",
		Mode:       255,
	})
	fullLocalRef := s.AddWorktree(ctx, wsuc.AddWorktreeParams{
		RepoRoot:   root,
		TargetPath: invalid,
		Branch:     "refs/heads/local-only",
		BaseRef:    "",
		Mode:       wsuc.AddLocalBranch,
	})
	badTrackingRef := s.AddWorktree(ctx, wsuc.AddWorktreeParams{
		RepoRoot:   root,
		TargetPath: invalid,
		Branch:     "remote",
		BaseRef:    "refs/heads/local-only",
		Mode:       wsuc.AddRemoteBranch,
	})
	// Assert none of the requests registers a worktree or creates a detached checkout.
	require.Error(t, notLocal)
	require.Error(t, badMode)
	require.Error(t, fullLocalRef)
	require.Error(t, badTrackingRef)
	require.NoDirExists(t, invalid)

	// Arrange a failing post-checkout hook and act through another creation.
	hook := filepath.Join(root, ".git", "hooks", "post-checkout")
	require.NoError(t, os.WriteFile(hook, []byte("#!/bin/sh\necho checkout-hook-failed >&2\nexit 1\n"), 0o700))
	broken := filepath.Join(paths, "failed")
	err = s.AddWorktree(ctx, wsuc.AddWorktreeParams{
		RepoRoot:   root,
		TargetPath: broken,
		Branch:     "failed-hook",
		BaseRef:    oid,
		Mode:       wsuc.AddNewBranch,
	})
	// Assert the error is preserved and live Git still reports the checkout for later rollback.
	require.ErrorContains(t, err, "checkout-hook-failed")
	inventory, err := s.ListLinkedWorktrees(ctx, root)
	require.NoError(t, err)
	require.Len(t, inventory, 5)
	found := false
	for _, entry := range inventory {
		found = found || entry.Branch.OrEmpty() == "failed-hook"
	}
	require.True(t, found)
}
