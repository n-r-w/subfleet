//go:build integration

package gitworktree

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	wsuc "github.com/n-r-w/subfleet/internal/usecase/workspace"
)

// fixtureGit runs Git with isolated configuration and fixed commit identity.
func fixtureGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	cmd.Env = append(
		slices.DeleteFunc(cmd.Environ(), func(v string) bool { return strings.HasPrefix(v, "GIT_") }),
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Fixture",
		"GIT_AUTHOR_EMAIL=fixture@example.invalid",
		"GIT_COMMITTER_NAME=Fixture",
		"GIT_COMMITTER_EMAIL=fixture@example.invalid",
	)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "git %v: %s", args, out)
	return strings.TrimSuffix(string(out), "\n")
}

// repo creates an initialized main checkout with one committed file.
func repo(t *testing.T, options ...string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	fixtureGit(t, root, append([]string{"init", "-q", "-b", "main"}, options...)...)
	put(t, root, "tracked", "original\n")
	fixtureGit(t, root, "add", "tracked")
	fixtureGit(t, root, "commit", "-qm", "initial")
	return root
}

// put writes a fixture file without changing working directory.
func put(t *testing.T, root, name, content string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte(content), 0o600))
}

// TestCheckouts verifies canonical roots and live HEAD across real Git layouts.
func TestCheckouts(t *testing.T) {
	t.Parallel()
	// Arrange one main checkout and a linked worktree with a child folder.
	s := New(hostfile.New(), 0)
	root := repo(t)
	linked := filepath.Join(t.TempDir(), "linked")
	fixtureGit(t, root, "worktree", "add", "-qb", "feature", linked)
	linked, err := filepath.EvalSymlinks(linked)
	require.NoError(t, err)
	child := filepath.Join(linked, "child")
	require.NoError(t, os.Mkdir(child, 0o700))
	ctx := t.Context()
	common := filepath.Join(root, ".git")

	// Act from the linked child and the main checkout.
	main, err := s.ResolveMainCheckout(ctx, child)
	require.NoError(t, err)
	info, err := s.InspectCheckout(ctx, child)
	require.NoError(t, err)
	local, err := s.InspectCheckout(ctx, root)
	require.NoError(t, err)
	// Assert the linked child resolves to its checkout, and registration to the main checkout.
	require.Equal(t, wsuc.MainCheckoutInfo{
		RootPath:     root,
		GitCommonDir: common,
		Name:         filepath.Base(root),
	}, main)
	require.True(t, info.IsLinked)
	require.Equal(t, linked, info.Root)
	require.Equal(t, "feature", info.Branch.OrEmpty())
	require.False(t, local.IsLinked)
	require.Equal(t, "main", local.Branch.OrEmpty())

	// Act after an external rename, then detach the same checkout.
	fixtureGit(t, linked, "branch", "-m", "renamed")
	info, err = s.InspectCheckout(ctx, child)
	// Assert fresh branch state without rebuilding the adapter.
	require.NoError(t, err)
	require.Equal(t, "renamed", info.Branch.OrEmpty())
	fixtureGit(t, linked, "checkout", "-q", "--detach")
	info, err = s.InspectCheckout(ctx, child)
	// Assert the detached object is reported without a branch.
	require.NoError(t, err)
	require.True(t, info.Detached)
	require.True(t, info.Branch.IsNone())
	require.Equal(t, fixtureGit(t, linked, "rev-parse", "HEAD"), info.HeadOID.OrEmpty())

	// Act on a missing working directory.
	missing, err := s.InspectCheckout(ctx, filepath.Join(child, "missing"))
	// Assert the distinct missing-on-disk result.
	require.NoError(t, err)
	require.True(t, missing.MissingOnDisk)
}

// TestResolveMainCheckoutProtectedPaths verifies policy applies to the input and every source of main roots.
func TestResolveMainCheckoutProtectedPaths(t *testing.T) {
	t.Parallel()
	// Arrange a main checkout with an allowed child and a linked worktree.
	root := repo(t)
	sub := filepath.Join(root, "sub")
	require.NoError(t, os.Mkdir(sub, 0o700))
	storage, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	linked := filepath.Join(storage, "linked")
	fixtureGit(t, root, "worktree", "add", "--detach", linked)

	// Arrange a separate metadata layout whose configured main checkout does not exist.
	metadata := filepath.Join(storage, "metadata")
	separate := repo(t, "--separate-git-dir", metadata)
	separateLinked := filepath.Join(storage, "separate-linked")
	fixtureGit(t, separate, "worktree", "add", "--detach", separateLinked)
	missing := filepath.Join(storage, "missing")
	relativeMissing, err := filepath.Rel(metadata, missing)
	require.NoError(t, err)
	fixtureGit(t, separate, "config", "core.worktree", relativeMissing)

	for name, paths := range map[string]struct{ input, denied string }{
		"direct input":         {input: missing, denied: missing},
		"top level from child": {input: sub, denied: root},
		"main worktree entry":  {input: linked, denied: root},
		"configured worktree":  {input: separateLinked, denied: missing},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Arrange an exact-match policy that leaves the other paths available.
			s := New(hostfile.New(func(path string) bool { return path == paths.denied }), 0)

			// Act on the selected input path.
			_, err := s.ResolveMainCheckout(t.Context(), paths.input)

			// Assert policy refusal takes precedence over Git discovery and missing-path errors.
			require.ErrorIs(t, err, workspace.ErrWorkingDirectoryProtected)
			require.True(t, hostfile.IsProtected(err))
			require.NotErrorIs(t, err, os.ErrNotExist)
			require.NotErrorIs(t, err, workspace.ErrNotGitProject)
		})
	}
}

// TestInspectCheckouts keeps nested repositories and missing subdirectories distinct within a batch.
func TestInspectCheckouts(t *testing.T) {
	t.Parallel()
	// Arrange two working directories in one checkout and a nested repository.
	s := New(hostfile.New(), 0)
	root := repo(t)
	child := filepath.Join(root, "child")
	nested := filepath.Join(root, "nested")
	missing := filepath.Join(root, "missing")
	require.NoError(t, os.Mkdir(child, 0o700))
	require.NoError(t, os.Mkdir(nested, 0o700))
	fixtureGit(t, nested, "init", "-q", "-b", "nested")

	// Act on the batch in working-directory order.
	observed, err := s.InspectCheckouts(
		t.Context(),
		[]string{root, child, nested, missing},
	)

	// Assert shared checkout identity, nested identity, and per-directory liveness.
	require.NoError(t, err)
	require.Len(t, observed, 4)
	require.Equal(t, observed[0], observed[1])
	require.Equal(t, root, observed[0].Root)
	require.Equal(t, nested, observed[2].Root)
	require.Equal(t, "nested", observed[2].Branch.OrEmpty())
	require.True(t, observed[3].MissingOnDisk)

	// Arrange a linked checkout without providing the inspector a project identity.
	linked := filepath.Join(t.TempDir(), "linked")
	fixtureGit(t, root, "worktree", "add", "--detach", linked)
	// Act on the same linked path via single and batch inspection.
	single, err := s.InspectCheckout(t.Context(), linked)
	require.NoError(t, err)
	batch, err := s.InspectCheckouts(t.Context(), []string{linked})
	require.NoError(t, err)
	// Assert both report physical linkage, but association still rejects a foreign project.
	require.Equal(t, []workspace.CheckoutInfo{single}, batch)
	require.True(t, single.IsLinked)
	require.True(t, single.MatchesLinked(linked, observed[0].GitCommonDir))
	require.False(t, single.MatchesLinked(linked, observed[2].GitCommonDir))
}

// TestInspectVerifiedCheckout reports linked checkouts and preserves Git discovery failures.
func TestInspectVerifiedCheckout(t *testing.T) {
	t.Parallel()
	// Arrange a verified linked worktree and a separate invalid gitfile.
	root := repo(t)
	linked := filepath.Join(t.TempDir(), "linked")
	fixtureGit(t, root, "worktree", "add", "--detach", linked)
	broken := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(broken, ".git"), []byte("not a gitfile\n"), 0o600))
	s := New(hostfile.New(), 0)
	// Act on each physical directory.
	checkout, err := s.InspectVerifiedCheckout(t.Context(), linked)
	_, brokenErr := s.InspectVerifiedCheckout(t.Context(), broken)
	_, metadataErr := s.InspectVerifiedCheckout(t.Context(), filepath.Join(root, ".git"))
	// Assert valid linkage, the original broken-pointer diagnostic, and a distinct outside-worktree result.
	require.NoError(t, err)
	require.True(t, checkout.IsLinked)
	require.Equal(t, linked, checkout.Root)
	require.ErrorContains(t, brokenErr, "invalid gitfile format")
	require.ErrorIs(t, metadataErr, workspace.ErrWorktreeNotFound)
}

// TestInspectProtectedCheckout rejects denied metadata even when the linked checkout is accessible.
func TestInspectProtectedCheckout(t *testing.T) {
	t.Parallel()
	// Arrange a linked checkout with a HEAD symlink to a synthetic pointer file.
	root := repo(t)
	linked := filepath.Join(t.TempDir(), "linked")
	fixtureGit(t, root, "worktree", "add", "-qb", "linked", linked)
	metadata := fixtureGit(t, linked, "rev-parse", "--absolute-git-dir")
	head, target := filepath.Join(metadata, "HEAD"), filepath.Join(t.TempDir(), "pointer")
	require.NoError(t, os.Rename(head, target))
	require.NoError(t, os.Symlink(target, head))
	paths := map[string]string{
		"marker":      filepath.Join(linked, ".git"),
		"gitfile":     metadata,
		"commondir":   filepath.Join(metadata, "commondir"),
		"common root": filepath.Join(root, ".git"),
		"HEAD":        head,
		"HEAD target": target,
	}

	for name, blocked := range paths {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Arrange a denial for only the selected metadata path.
			s := New(hostfile.New(func(path string) bool { return path == blocked }), 0)
			// Act on the allowed checkout root.
			_, err := s.InspectCheckout(t.Context(), linked)
			// Assert the policy error is not hidden by discovery fallback.
			require.ErrorIs(t, err, workspace.ErrWorkingDirectoryProtected)
		})
	}
}

// TestInspectCheckoutFallbackPolicy checks both Git-reported paths after a gitfile parser fallback.
func TestInspectCheckoutFallbackPolicy(t *testing.T) {
	t.Parallel()
	// Arrange disjoint Git directories and a Git-readable marker that requires fallback.
	storage, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	common := filepath.Join(storage, "denied-checkout-common")
	root := repo(t, "--separate-git-dir", common)
	linked := filepath.Join(storage, "linked")
	fixtureGit(t, root, "worktree", "add", "-qb", "feature", linked)
	metadata := filepath.Join(storage, "denied-checkout-gitdir")
	require.NoError(t, os.Rename(fixtureGit(t, linked, "rev-parse", "--absolute-git-dir"), metadata))
	put(t, metadata, "commondir", common+"\n")
	put(t, linked, ".git", "gitdir: "+metadata+"\n\n")

	// Act on both checkouts without restrictions.
	service := New(hostfile.New(), 0)
	main, err := service.InspectCheckout(t.Context(), root)
	require.NoError(t, err)
	linkedInfo, err := service.InspectCheckout(t.Context(), linked)

	// Assert separate and linked metadata still resolve to their shared identity.
	require.NoError(t, err)
	require.False(t, main.IsLinked)
	require.True(t, linkedInfo.IsLinked)
	require.Equal(t, common, main.GitCommonDir.OrEmpty())
	require.Equal(t, main.GitCommonDir, linkedInfo.GitCommonDir)

	for _, blocked := range []string{metadata, common} {
		t.Run(filepath.Base(blocked), func(t *testing.T) {
			t.Parallel()
			// Arrange policy to refuse only the selected directory, not the physical checkout.
			service := New(hostfile.New(func(path string) bool { return path == blocked }), 0)

			// Act on the checkout whose gitfile requires fallback.
			_, err := service.InspectCheckout(t.Context(), linked)

			// Assert the fallback propagates policy refusal to workspace.
			require.ErrorIs(t, err, workspace.ErrWorkingDirectoryProtected)
		})
	}
}

// TestSpecialCheckoutLayouts verifies separate metadata, submodules, bare Git, and reftable.
func TestSpecialCheckoutLayouts(t *testing.T) {
	t.Parallel()
	// Arrange a separate Git directory, its linked checkout, and a bare repository.
	s := New(hostfile.New(), 0)
	storage, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	metadata := filepath.Join(storage, "metadata")
	root := repo(t, "--separate-git-dir", metadata)
	linked := filepath.Join(storage, "linked")
	fixtureGit(t, root, "worktree", "add", "-qb", "feature", linked)
	bare := filepath.Join(storage, "bare.git")
	fixtureGit(t, storage, "init", "--bare", "-q", bare)
	ctx := t.Context()

	// Act on both separate-git-dir checkouts and the bare repository.
	main, err := s.ResolveMainCheckout(ctx, root)
	require.NoError(t, err)
	info, err := s.InspectCheckout(ctx, root)
	require.NoError(t, err)
	_, linkedErr := s.ResolveMainCheckout(ctx, linked)
	_, bareErr := s.ResolveMainCheckout(ctx, bare)
	// Assert metadata is never mistaken for a checkout root.
	require.Equal(t, root, main.RootPath)
	require.Equal(t, metadata, main.GitCommonDir)
	require.Equal(t, root, info.Root)
	require.False(t, info.IsLinked)
	require.Error(t, linkedErr)
	require.ErrorIs(t, bareErr, workspace.ErrBareRepositoryUnsupported)

	// Act once Git has a main-checkout path in the repository configuration.
	relative, err := filepath.Rel(metadata, root)
	require.NoError(t, err)
	fixtureGit(t, root, "config", "core.worktree", relative)
	configured, err := s.ResolveMainCheckout(ctx, linked)
	// Assert the relative configuration was interpreted against the metadata directory.
	require.NoError(t, err)
	require.Equal(t, root, configured.RootPath)

	// Act when core.worktree instead points at the Git metadata itself.
	fixtureGit(t, root, "config", "core.worktree", ".")
	_, metadataErr := s.ResolveMainCheckout(ctx, linked)
	// Assert a configured path still cannot promote the metadata directory into a project checkout.
	require.Error(t, metadataErr)

	// Arrange an initialized submodule with its own separate metadata.
	parent, source := repo(t), repo(t)
	fixtureGit(t, parent, "-c", "protocol.file.allow=always", "submodule", "add", "-q", source, "sub")
	// Act inside the submodule, giving the parent project's common directory.
	sub, err := s.InspectCheckout(ctx, filepath.Join(parent, "sub"))
	// Assert that a submodule is a different repo, not a linked checkout of the parent.
	require.NoError(t, err)
	require.False(t, sub.IsLinked)
	require.Equal(t, filepath.Join(parent, "sub"), sub.Root)
	require.NotEqual(t, filepath.Join(parent, ".git"), sub.GitCommonDir.OrEmpty())

	// Arrange then inspect a reftable repo whose on-disk HEAD is a compatibility stub.
	reftable := repo(t, "--ref-format=reftable")
	reftableInfo, err := s.InspectCheckout(ctx, reftable)
	// Assert Git resolves the branch despite the stub.
	require.NoError(t, err)
	require.Equal(t, "main", reftableInfo.Branch.OrEmpty())
}

// TestWorktreeInventory verifies exact NUL-delimited paths, lock state and stale occupancy.
func TestWorktreeInventory(t *testing.T) {
	t.Parallel()
	// Arrange linked, locked, detached and prunable checkouts.
	root := repo(t)
	base := t.TempDir()
	special := filepath.Join(base, "lock \t\n checkout")
	stale := filepath.Join(base, "stale")
	detached := filepath.Join(base, "detached")
	fixtureGit(t, root, "worktree", "add", "-qb", "locked", special)
	fixtureGit(t, root, "worktree", "lock", "--reason", "multiple\nlines", special)
	fixtureGit(t, root, "worktree", "add", "-qb", "stale", stale)
	fixtureGit(t, root, "worktree", "add", "-q", "--detach", detached)
	require.NoError(t, os.RemoveAll(stale))
	s := New(hostfile.New(), 0)
	ctx := t.Context()

	// Act on worktree inventory and branch availability.
	entries, err := s.ListLinkedWorktrees(ctx, root)
	require.NoError(t, err)
	available, err := s.BranchAvailability(ctx, filepath.Join(root, ".git"), "stale")
	require.NoError(t, err)
	absent, err := s.BranchAvailability(ctx, filepath.Join(root, ".git"), "absent")
	require.NoError(t, err)
	// Assert exact paths and the stale branch's occupied state.
	require.Len(t, entries, 4)
	require.Equal(t, root, entries[0].Path)
	require.True(t, entries[0].IsMain)
	for _, entry := range entries[1:] {
		switch filepath.Base(entry.Path) {
		case filepath.Base(special):
			require.True(t, entry.Locked)
		case "stale":
			require.True(t, entry.Prunable)
		case "detached":
			require.True(t, entry.Detached)
			require.True(t, entry.HeadOID.IsSome())
		default:
			t.Fatalf("unexpected checkout %q", entry.Path)
		}
	}
	require.Equal(t, workspace.BranchAvailability{
		Exists:   true,
		Occupied: true,
	}, available)
	require.Empty(t, absent)
}
