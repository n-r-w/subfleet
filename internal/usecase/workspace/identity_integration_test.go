//go:build integration

package workspace_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/infra/gitworktree"
	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/infra/projectdir"
	"github.com/n-r-w/subfleet/internal/usecase/checkout"
	ws "github.com/n-r-w/subfleet/internal/usecase/workspace"
)

// TestProvisionRejectsReplacedMainCheckout never provisions or runs a project script in a different repository.
func TestProvisionRejectsReplacedMainCheckout(t *testing.T) {
	t.Parallel()
	// Arrange a registered main checkout whose saved path was replaced with a link to another repository.
	svc, repo, _ := newWorkspace(t)
	root, other := fixtureRepository(t), fixtureRepository(t)
	project, err := svc.AddProject(t.Context(), root, "", nil)
	require.NoError(t, err)
	p := project.Project
	marker := filepath.Join(other, "should-not-run")
	_, err = svc.UpdateSetupScript(t.Context(), p.Key, "touch '"+marker+"'")
	require.NoError(t, err)
	require.NoError(t, os.Rename(root, filepath.Join(canonicalTemp(t), "original")))
	runGit(t, other, "branch", "-m", "foreign")
	require.NoError(t, os.Symlink(other, root))

	// Act by provisioning with the original project key.
	_, err = svc.StartProvision(t.Context(), ws.ProvisionRequest{
		OperationID:       "wrong-project",
		ProjectKey:        p.Key,
		ProjectPath:       "",
		BaseRef:           "refs/heads/main",
		BranchName:        "unexpected",
		CheckoutDirectly:  false,
		RunSetupScript:    mo.None[bool](),
		FetchBeforeCreate: false,
	})

	// Assert no ref, worktree registration, or setup effect can reach the replacement repo.
	require.ErrorIs(t, err, workspace.ErrProjectNotFound)
	require.Empty(t, runGit(t, other, "branch", "--list", "unexpected"))
	require.NoFileExists(t, marker)
	trees, err := repo.ListProjectWorktrees(t.Context(), p.Key)
	require.NoError(t, err)
	require.Empty(t, trees)

	// Act by refreshing the replaced project by key and assert it cannot fetch through the stale main path.
	_, err = svc.FetchProjectRefs(t.Context(), p.Key, mo.None[string]())
	require.ErrorIs(t, err, workspace.ErrProjectNotFound)

	// Act on the keyed refs and inventory reads.
	refs, refsErr := svc.ProjectRefs(t.Context(), p.Key)
	views, viewsErr := svc.ListProjectWorktrees(t.Context(), p.Key, true, false)

	// Assert neither read represents the replacement repository as the registered main checkout.
	require.ErrorIs(t, refsErr, workspace.ErrProjectNotFound)
	require.True(t, refs.MainBranch.IsNone())
	require.NoError(t, viewsErr)
	require.True(t, views.Main.Checkout.MissingOnDisk)
	require.True(t, views.Main.Checkout.Branch.IsNone())
	require.True(t, views.Main.GitStatus.IsNone())

	// Arrange the checkout verifier against the same registry and real host paths.
	files := hostfile.New()
	checkouts := checkout.New(repo, projectdir.New(files), gitworktree.New(files, 0), nil, nil, nil)
	// Act on both recorded discovery and live verification for the replaced path.
	scope, scopeErr := checkouts.ProjectCheckoutScope(t.Context(), p.Key, mo.None[string]())
	_, verificationErr := checkouts.ResolveProjectCheckoutDirectory(
		t.Context(),
		p.Key,
		mo.None[string](),
		mo.None[string](),
	)
	// Assert the terminal scope remains reachable but a new shell cannot launch through the symlink.
	require.NoError(t, scopeErr)
	require.Equal(t, root, scope)
	require.ErrorIs(t, verificationErr, workspace.ErrStaleCheckout)
}

// TestRegisteredSeparateGitDirLaunch checks main status and linked launch against separate Git metadata.
func TestRegisteredSeparateGitDirLaunch(t *testing.T) {
	t.Parallel()
	// Arrange an explicitly registered main checkout whose metadata is stored outside it.
	svc, _, signals := newWorkspace(t)
	root, metadata := canonicalTemp(t), filepath.Join(canonicalTemp(t), "metadata")
	runGit(t, root, "init", "-qb", "main", "--separate-git-dir", metadata)
	tracked := filepath.Join(root, "tracked.txt")
	require.NoError(t, os.WriteFile(tracked, []byte("initial\n"), 0o600))
	runGit(t, root, "add", "--", "tracked.txt")
	runGit(t, root, "commit", "-qm", "initial")
	project, err := svc.AddProject(t.Context(), root, "", nil)
	require.NoError(t, err)
	p := project.Project
	require.NoError(t, os.WriteFile(tracked, []byte("edited\n"), 0o600))

	// Act by requesting the light inventory and the inventory with Git status.
	light, lightErr := svc.ListProjectWorktrees(t.Context(), p.Key, false, false)
	detailed, detailedErr := svc.ListProjectWorktrees(t.Context(), p.Key, true, false)

	// Assert the tracked edit is counted only in the detailed inventory.
	require.NoError(t, lightErr)
	require.True(t, light.Main.GitStatus.IsNone())
	require.NoError(t, detailedErr)
	status, ok := detailed.Main.GitStatus.Get()
	require.True(t, ok, "detailed inventory should include main checkout status")
	require.Equal(t, 1, status.ModifiedCount)

	// Arrange to observe completion of the linked worktree operation.
	_, wake := signals.WorkspaceState()

	// Act by provisioning a worktree and resolving the project for a new task using that worktree.
	started, err := svc.StartProvision(t.Context(), ws.ProvisionRequest{
		OperationID:       "separate-git-dir",
		ProjectKey:        p.Key,
		ProjectPath:       "",
		BaseRef:           "refs/heads/main",
		BranchName:        "topic",
		CheckoutDirectly:  false,
		RunSetupScript:    mo.None[bool](),
		FetchBeforeCreate: false,
	})
	require.NoError(t, err)
	waitWorkspace(t, wake)
	ready, err := svc.GetOperation(t.Context(), started.ID)
	require.NoError(t, err)
	require.NoError(t, ready.Err)
	linked := ready.Worktree.MustGet()
	_, err = svc.ValidateWorktreeForLaunch(t.Context(), p.Key, linked.ID, linked.Path)
	require.NoError(t, err)
	launched, err := svc.LaunchProject(t.Context(), linked.Path)

	// Assert the launch uses the existing main root and repository identity.
	require.NoError(t, err)
	require.Equal(t, p.Key, launched.Key)
	require.Equal(t, root, launched.RootPath)
}
