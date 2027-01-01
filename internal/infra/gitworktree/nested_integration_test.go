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

// TestFindNestedCheckout protects a linked checkout from another repository under an ignored directory.
func TestFindNestedCheckout(t *testing.T) {
	t.Parallel()
	// Arrange two repositories with independent worktree inventories.
	main, other := repo(t), repo(t)
	put(t, main, ".git/info/exclude", "/ignored/\n")
	parentDir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	parent := filepath.Join(parentDir, "managed")
	fixtureGit(t, main, "worktree", "add", "-qb", "managed", parent)
	ignored := filepath.Join(parent, "ignored")
	require.NoError(t, os.Mkdir(ignored, 0o700))
	nested := filepath.Join(ignored, "nested")
	fixtureGit(t, other, "worktree", "add", "-qb", "nested", nested)
	s := New(hostfile.New(), 0)

	// Act on a checkout whose ignored contents do not count as dirt.
	status, err := s.InspectWorktreeStatus(t.Context(), wsuc.StatusParams{
		DisplayOnly:  false,
		KnownLocked:  mo.None[bool](),
		RepoRoot:     main,
		WorktreePath: parent,
		BaseRef:      mo.None[string](),
	})
	// Assert ordinary Git status would allow removal.
	require.NoError(t, err)
	require.True(t, status.IgnoredPresent)
	require.Zero(t, status.UntrackedCount)

	// Act with the independent filesystem check.
	err = s.FindNestedCheckout(t.Context(), parent)
	// Assert it identifies the nested checkout without touching it.
	var conflict *workspace.NestedCheckoutError
	require.ErrorIs(t, err, workspace.ErrWorktreeContainsNestedCheckout)
	require.ErrorAs(t, err, &conflict)
	require.Equal(t, nested, conflict.Path)
	require.FileExists(t, filepath.Join(nested, ".git"))

	// Arrange a path policy that forbids inspecting the ignored subtree.
	restricted := New(hostfile.New(func(path string) bool { return path == ignored }), 0)
	// Act and assert inability to inspect the subtree is not treated as an empty result.
	require.ErrorIs(t, restricted.FindNestedCheckout(t.Context(), parent), workspace.ErrWorktreeStatusRestricted)
}

// TestFindNestedCheckoutSubmodulePolicy distinguishes policy refusals from nested checkout conflicts.
func TestFindNestedCheckoutSubmodulePolicy(t *testing.T) {
	t.Parallel()
	// Arrange a tracked, absorbed submodule.
	root, source := repo(t), repo(t)
	fixtureGit(t, root, "-c", "protocol.file.allow=always", "submodule", "add", "--", source, "sub")
	fixtureGit(t, root, "commit", "-qm", "add tracked submodule")

	// Act on the absorbed submodule without restrictions.
	err := New(hostfile.New(), 0).FindNestedCheckout(t.Context(), root)

	// Assert an ordinary absorbed submodule is accepted.
	require.NoError(t, err)

	t.Run("absorbed metadata", func(t *testing.T) {
		t.Parallel()
		// Arrange a denial for the absorbed metadata outside the walked working files.
		blocked := filepath.Join(root, ".git", "modules", "sub")
		s := New(hostfile.New(func(path string) bool { return path == blocked }), 0)

		// Act on the same checkout under policy.
		err := s.FindNestedCheckout(t.Context(), root)

		// Assert the policy refusal is reported.
		require.ErrorIs(t, err, workspace.ErrWorktreeStatusRestricted)
	})

	for _, name := range []string{"direct target", "symlink target"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Arrange a tracked gitfile pointing directly or indirectly to a denied missing path.
			checkout := repo(t)
			fixtureGit(t, checkout, "-c", "protocol.file.allow=always", "submodule", "add", "--", source, "sub")
			blocked := filepath.Join(checkout, "missing")
			target := blocked
			if name == "symlink target" {
				target = filepath.Join(checkout, "alias")
				require.NoError(t, os.Symlink(blocked, target))
			}
			put(t, checkout, "sub/.git", "gitdir: "+target+"\n")
			s := New(hostfile.New(func(path string) bool { return path == blocked }), 0)

			// Act on the tracked submodule with an unreachable target.
			err := s.FindNestedCheckout(t.Context(), checkout)

			// Assert policy refusal takes precedence over missing metadata and nested checkout errors.
			require.ErrorIs(t, err, workspace.ErrWorktreeStatusRestricted)
			require.NotErrorIs(t, err, os.ErrNotExist)
			require.NotErrorIs(t, err, workspace.ErrWorktreeContainsNestedCheckout)
		})
	}

	t.Run("old-form commondir", func(t *testing.T) {
		t.Parallel()
		// Arrange an old-form submodule and deny the commondir probe.
		checkout := repo(t)
		fixtureGit(t, checkout, "fetch", "--", root, "main")
		fixtureGit(t, checkout, "checkout", "--detach", "FETCH_HEAD")
		fixtureGit(t, checkout, "clone", "--", source, "sub")
		blocked := filepath.Join(checkout, "sub", ".git", "commondir")
		s := New(hostfile.New(func(path string) bool { return path == blocked }), 0)

		// Act on the tracked old-form submodule.
		err := s.FindNestedCheckout(t.Context(), checkout)

		// Assert the commondir policy refusal is reported.
		require.ErrorIs(t, err, workspace.ErrWorktreeStatusRestricted)
	})
}

// TestNestedCheckoutAtSubmodulePath does not mistake an unrelated repository for an old-form submodule.
func TestNestedCheckoutAtSubmodulePath(t *testing.T) {
	t.Parallel()
	// Arrange a tracked gitlink and two parallel checkouts of its superproject.
	ctx := t.Context()
	root, child := repo(t), repo(t)
	put(t, child, "tracked", "submodule-specific content")
	fixtureGit(t, child, "commit", "-qam", "submodule-specific content")
	fixtureGit(t, root, "-c", "protocol.file.allow=always", "submodule", "add", "--", child, "sub")
	fixtureGit(t, root, "commit", "-qm", "add tracked submodule")
	parent, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	oldForm, foreign := filepath.Join(parent, "old-form"), filepath.Join(parent, "foreign")
	fixtureGit(t, root, "worktree", "add", "-qb", "old-form", oldForm)
	fixtureGit(t, root, "worktree", "add", "-qb", "foreign", foreign)
	fixtureGit(t, oldForm, "clone", "--", child, "sub")
	foreignSub := filepath.Join(foreign, "sub")
	fixtureGit(t, foreignSub, "init", "-qb", "main")
	fixtureGit(t, foreignSub, "commit", "-qm", "unrelated", "--allow-empty")
	linked := filepath.Join(parent, "linked")
	fixtureGit(t, root, "worktree", "add", "-qb", "linked", linked)
	linkedSub := filepath.Join(linked, "sub")
	fixtureGit(t, filepath.Join(root, "sub"), "worktree", "add", "-qb", "separate-child", linkedSub)
	s := New(hostfile.New(), 0)

	// Act and assert the actual old-form submodule is accepted, but a repo without the gitlink commit is not.
	require.NoError(t, s.FindNestedCheckout(ctx, oldForm))
	err = s.FindNestedCheckout(ctx, foreign)
	var conflict *workspace.NestedCheckoutError
	require.ErrorAs(t, err, &conflict)
	require.Equal(t, foreignSub, conflict.Path)

	// Act and assert even a linked checkout of the right repository is not an absorbed submodule.
	err = s.FindNestedCheckout(ctx, linked)
	require.ErrorAs(t, err, &conflict)
	require.Equal(t, linkedSub, conflict.Path)
}
