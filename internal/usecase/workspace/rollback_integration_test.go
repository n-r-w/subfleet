//go:build integration

package workspace_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/usecase/live"
	ws "github.com/n-r-w/subfleet/internal/usecase/workspace"
)

// startFixture provisions a named branch from the fixture repository's main ref.
func startFixture(t *testing.T, s *ws.Service, key, branch string) ws.ProvisionOperation {
	t.Helper()
	op, err := s.StartProvision(t.Context(), ws.ProvisionRequest{
		OperationID:       branch,
		ProjectKey:        key,
		ProjectPath:       "",
		BaseRef:           "refs/heads/main",
		BranchName:        branch,
		CheckoutDirectly:  false,
		RunSetupScript:    mo.None[bool](),
		FetchBeforeCreate: false,
	})
	require.NoError(t, err)
	return op
}

// waitProvision waits for the workspace change signal and returns the terminal operation.
func waitProvision(t *testing.T, signals *live.Service, s *ws.Service, key, branch string) ws.ProvisionOperation {
	t.Helper()
	_, wake := signals.WorkspaceState()
	started := startFixture(t, s, key, branch)
	waitWorkspace(t, wake)
	finished, err := s.GetOperation(t.Context(), started.ID)
	require.NoError(t, err)
	return finished
}

// TestProvisionRollbackObservesFailedHook removes Git state left behind by a failing worktree-add hook.
func TestProvisionRollbackObservesFailedHook(t *testing.T) {
	t.Parallel()
	// Arrange a repository where worktree add creates Git state before the post-checkout hook fails.
	ctx := t.Context()
	s, repo, signals := newWorkspace(t)
	root := fixtureRepository(t)
	project, err := s.AddProject(ctx, root, "", nil)
	require.NoError(t, err)
	p := project.Project
	hook := filepath.Join(root, ".git", "hooks", "post-checkout")
	require.NoError(t, os.WriteFile(hook, []byte("#!/bin/sh\necho fixture hook failed >&2\nexit 1\n"), 0o700))

	// Act by provisioning a new branch and triggering the hook failure.
	finished := waitProvision(t, signals, s, p.Key, "interrupted")
	// Assert observed rollback removed both the linked worktree and its unchanged branch tip.
	require.Equal(t, workspace.ProvisionPhaseFailed, finished.Phase)
	require.ErrorContains(t, finished.Err, "fixture hook failed")
	require.Empty(t, runGit(t, root, "branch", "--list", "interrupted"))
	require.NotContains(t, runGit(t, root, "worktree", "list", "--porcelain"), "refs/heads/interrupted")
	creating, err := repo.ListCreatingWorktrees(ctx)
	require.NoError(t, err)
	require.Empty(t, creating)
}

// TestRemoveReportsCASFailureAfterCommit preserves successful removal if Git rejects branch deletion.
func TestRemoveReportsCASFailureAfterCommit(t *testing.T) {
	t.Parallel()
	// Arrange a clean managed checkout and install a hook that rejects ref deletion.
	ctx := t.Context()
	s, repo, signals := newWorkspace(t)
	root := fixtureRepository(t)
	project, err := s.AddProject(ctx, root, "", nil)
	require.NoError(t, err)
	p := project.Project
	finished := waitProvision(t, signals, s, p.Key, "refused")
	require.NoError(t, finished.Err)
	w := finished.Worktree.MustGet()
	hook := filepath.Join(root, ".git", "hooks", "reference-transaction")
	const script = `#!/bin/sh
if [ "$1" = prepared ]; then
  while read -r old new ref; do
    if [ "$ref" = refs/heads/refused ]; then
      echo 'fixture refused branch update' >&2
      exit 1
    fi
  done
fi
`
	require.NoError(t, os.WriteFile(hook, []byte(script), 0o700))

	// Act by requesting branch deletion together with clean checkout removal.
	result, err := s.RemoveManagedWorktree(ctx, ws.RemoveRequest{
		ProjectKey:              p.Key,
		WorktreeID:              w.ID,
		ForceDiscardUncommitted: false,
		DeleteBranchName:        "refused",
		ExpectedBranchOID:       runGit(t, w.Path, "rev-parse", "HEAD"),
	})
	// Assert registry and disk are already committed and full Git diagnostics are returned separately.
	require.NoError(t, err)
	require.True(t, result.Removed)
	require.False(t, result.BranchDeleted)
	require.ErrorContains(t, result.BranchDeleteError, "fixture refused branch update")
	require.NoDirExists(t, w.Path)
	latest, err := repo.GetWorktree(ctx, w.ID)
	require.NoError(t, err)
	require.Equal(t, workspace.WorktreeStatusRemoved, latest.Status)
	require.Contains(t, runGit(t, root, "branch", "--list", "refused"), "refused")
}

// TestCancelProvisionAndShutdown joins rollback even when a caller disconnects during provisioning.
func TestCancelProvisionAndShutdown(t *testing.T) {
	t.Parallel()
	// Arrange a setup script that can only terminate via cancellation or timeout.
	ctx := t.Context()
	s, repo, _ := newWorkspace(t)
	root := fixtureRepository(t)
	project, err := s.AddProject(ctx, root, "", nil)
	require.NoError(t, err)
	p := project.Project
	_, err = s.UpdateSetupScript(ctx, p.Key, "sleep 3600")
	require.NoError(t, err)
	started := startFixture(t, s, p.Key, "cancel-test")

	// Act by canceling and draining all admitted provisions at shutdown.
	_, err = s.CancelOperation(t.Context(), started.ID)
	require.NoError(t, err)
	require.NoError(t, s.Close(ctx))
	// Assert cancellation completed reconciliation before shutdown returned.
	terminal, err := s.GetOperation(t.Context(), started.ID)
	require.NoError(t, err)
	require.Equal(t, workspace.ProvisionPhaseCanceled, terminal.Phase)
	creating, err := repo.ListCreatingWorktrees(ctx)
	require.NoError(t, err)
	require.Empty(t, creating)
	require.Empty(t, runGit(t, root, "branch", "--list", "cancel-test"))
}

// TestRemovalReconcilesExternallyDeletedWorktree keeps history and rejects stale branch consent.
func TestRemovalReconcilesExternallyDeletedWorktree(t *testing.T) {
	t.Parallel()
	// Arrange a provision succeeded without setup output and Git later unregistered it externally.
	ctx := t.Context()
	s, repo, signals := newWorkspace(t)
	root := fixtureRepository(t)
	project, err := s.AddProject(ctx, root, "", nil)
	require.NoError(t, err)
	p := project.Project
	finished := waitProvision(t, signals, s, p.Key, "external-removal")
	require.NoError(t, finished.Err)
	w := finished.Worktree.MustGet()
	_, err = s.OpenOperationOutput(finished.ID)
	require.ErrorIs(t, err, workspace.ErrOperationNotFound)
	tip := runGit(t, w.Path, "rev-parse", "HEAD")
	runGit(t, root, "worktree", "remove", w.Path)

	// Act and assert stale branch consent cannot authorize branch deletion when live HEAD no longer exists.
	request := ws.RemoveRequest{
		ProjectKey:              p.Key,
		WorktreeID:              w.ID,
		ForceDiscardUncommitted: false,
		DeleteBranchName:        "external-removal",
		ExpectedBranchOID:       tip,
	}
	_, err = s.RemoveManagedWorktree(ctx, request)
	require.ErrorIs(t, err, workspace.ErrWorktreeBranchChanged)

	// Arrange a replacement directory not owned by Git and assert reconciliation will not erase it.
	request.DeleteBranchName, request.ExpectedBranchOID = "", ""
	require.NoError(t, os.Mkdir(w.Path, 0o700))
	marker := filepath.Join(w.Path, "foreign-file")
	require.NoError(t, os.WriteFile(marker, []byte("not a checkout"), 0o600))
	_, err = s.RemoveManagedWorktree(ctx, request)
	require.ErrorIs(t, err, workspace.ErrWorktreeNotFound)
	require.FileExists(t, marker)
	require.NoError(t, os.Remove(marker))
	require.NoError(t, os.Remove(w.Path))

	// Act again without branch consent and assert database-only removal preserves the old local branch.
	result, err := s.RemoveManagedWorktree(ctx, request)
	require.NoError(t, err)
	require.True(t, result.Removed)
	require.False(t, result.BranchDeleted)
	row, err := repo.GetWorktree(ctx, w.ID)
	require.NoError(t, err)
	require.Equal(t, workspace.WorktreeStatusRemoved, row.Status)
	require.Contains(t, runGit(t, root, "branch", "--list", "external-removal"), "external-removal")
}

// TestRollbackPreservesBranchAdvancedBySetup verifies CAS cannot erase commits created by a failing script.
func TestRollbackPreservesBranchAdvancedBySetup(t *testing.T) {
	t.Parallel()
	// Arrange a setup script that advances the new branch, then fails.
	ctx := t.Context()
	s, repo, signals := newWorkspace(t)
	root := fixtureRepository(t)
	runGit(t, root, "config", "user.name", "Fixture")
	runGit(t, root, "config", "user.email", "fixture@example.invalid")
	project, err := s.AddProject(ctx, root, "", nil)
	require.NoError(t, err)
	p := project.Project
	base := runGit(t, root, "rev-parse", "HEAD")
	_, err = s.UpdateSetupScript(ctx, p.Key, "git commit -qm setup-progress --allow-empty; exit 7")
	require.NoError(t, err)

	// Act and assert rollback removed the checkout but retained the new branch tip.
	finished := waitProvision(t, signals, s, p.Key, "advanced")
	require.Equal(t, workspace.ProvisionPhaseFailed, finished.Phase)
	require.Error(t, finished.Err)
	require.NotEqual(t, base, runGit(t, root, "rev-parse", "refs/heads/advanced"))
	require.NotContains(t, runGit(t, root, "worktree", "list", "--porcelain"), "refs/heads/advanced")
	creating, err := repo.ListCreatingWorktrees(ctx)
	require.NoError(t, err)
	require.Empty(t, creating)
}
