//go:build integration

package workspace_test

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/infra/gitworktree"
	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/infra/operationoutput"
	"github.com/n-r-w/subfleet/internal/infra/projectdir"
	"github.com/n-r-w/subfleet/internal/infra/ptyterm"
	"github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	store "github.com/n-r-w/subfleet/internal/repository/workspace"
	"github.com/n-r-w/subfleet/internal/usecase/catalog"
	"github.com/n-r-w/subfleet/internal/usecase/checkout"
	"github.com/n-r-w/subfleet/internal/usecase/live"
	"github.com/n-r-w/subfleet/internal/usecase/terminal"
	ws "github.com/n-r-w/subfleet/internal/usecase/workspace"
)

// runGit executes fixture commands with isolated Git configuration.
func runGit(t *testing.T, dir string, args ...string) string {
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
	require.NoError(t, err, "%v: %s", args, out)
	return strings.TrimSpace(string(out))
}

// canonicalTemp resolves a fixture directory exactly as daemon startup does.
func canonicalTemp(t *testing.T) string {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	return path
}

// fixtureRepository creates an initialized self-contained Git repository.
func fixtureRepository(t *testing.T) string {
	t.Helper()
	root := canonicalTemp(t)
	runGit(t, root, "init", "-qb", "main")
	runGit(t, root, "commit", "-qm", "initial", "--allow-empty")
	return root
}

// newWorkspace combines real SQLite, Git and filesystem components without the HTTP layer.
func newWorkspace(t *testing.T) (*ws.Service, *store.Service, *live.Service) {
	t.Helper()
	return newWorkspaceWithOptions(t, ws.Options{
		StorageRoot:  canonicalTemp(t),
		Now:          nil,
		OperationTTL: 0,
	}, canonicalTemp(t))
}

// newWorkspaceWithOptions lets real Git tests own the daemon paths and provision clock.
func newWorkspaceWithOptions(
	t *testing.T,
	options ws.Options,
	output string,
) (*ws.Service, *store.Service, *live.Service) {
	t.Helper()
	db, err := sqlite.New(t.Context(), t.TempDir())
	require.NoError(t, err)
	repo := store.New(db, execution.New(db, nil))
	signals := live.New()
	files := hostfile.New()
	git, dirs := gitworktree.New(files, 0), projectdir.New(files)
	checkouts := checkout.New(repo, dirs, git, nil, projectdir.NewReview(files, ""), []string{"/agent-scratch/"})
	terminals := terminal.New(checkouts, inspection.New(db.Reader), ptyterm.New())
	svc := ws.New(
		options,
		repo,
		git,
		dirs,
		operationoutput.New(output),
		&catalog.Service{},
		nil,
		signals, nil, terminals, checkouts,
	)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 5*time.Second)
		defer cancel()
		require.NoError(t, svc.Close(ctx))
		require.NoError(t, terminals.Close(ctx))
		require.NoError(t, db.Close())
	})
	return svc, repo, signals
}

// waitWorkspace waits for a commit signal instead of delaying provisioning tests with a fixed sleep.
func waitWorkspace(t *testing.T, wake <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	select {
	case <-wake:
	case <-ctx.Done():
		require.NoError(t, ctx.Err())
	}
}

// TestProvisionAndRemove provisions a real checkout and prevents removal with an ignored foreign worktree inside it.
func TestProvisionAndRemove(t *testing.T) {
	t.Parallel()
	// Arrange a repository and save setup with output substantially larger than its preview.
	ctx := t.Context()
	s, repo, signals := newWorkspace(t)
	root := fixtureRepository(t)
	const tracked = "tracked"
	require.NoError(t, os.WriteFile(filepath.Join(root, tracked), []byte("committed\n"), 0o600))
	runGit(t, root, "add", tracked)
	runGit(t, root, "commit", "-qm", "track removal fixture")
	project, err := s.AddProject(ctx, root, "", nil)
	require.NoError(t, err)
	p := project.Project
	_, err = s.UpdateSetupScript(ctx, p.Key, "printf 'start\\n'; yes content | head -n 10000; printf 'end\\n'")
	require.NoError(t, err)
	_, wake := signals.WorkspaceState()

	// Act by provisioning and retrying an identical client request.
	request := ws.ProvisionRequest{
		OperationID:       "test-op",
		ProjectKey:        p.Key,
		ProjectPath:       "",
		BaseRef:           "refs/heads/main",
		BranchName:        "topic",
		CheckoutDirectly:  false,
		RunSetupScript:    mo.None[bool](),
		FetchBeforeCreate: false,
	}
	started, err := s.StartProvision(ctx, request)
	require.NoError(t, err)
	retry, err := s.StartProvision(ctx, request)
	require.NoError(t, err)
	require.Equal(t, started.ID, retry.ID)
	request.BranchName = "another"
	_, err = s.StartProvision(ctx, request)
	require.ErrorIs(t, err, workspace.ErrOperationConflict)
	waitWorkspace(t, wake)
	// Assert readiness is committed and setup output is complete.
	completed, err := s.GetOperation(t.Context(), started.ID)
	require.NoError(t, err)
	require.NoError(t, completed.Err)
	require.Equal(t, workspace.ProvisionPhaseReady, completed.Phase)
	w := completed.Worktree.MustGet()
	f, err := s.OpenOperationOutput(started.ID)
	require.NoError(t, err)
	output, err := io.ReadAll(f)
	require.NoError(t, err)
	require.NoError(t, f.Close())
	require.Greater(t, len(output), 65536)
	require.True(t, strings.HasPrefix(string(output), "start\n"))
	require.True(t, strings.HasSuffix(string(output), "end\n"))

	// Arrange a foreign checkout that Git does not report in the parent's inventory.
	other := fixtureRepository(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, ".git", "info", "exclude"), []byte("/ignored/\n"), 0o600))
	ignored := filepath.Join(w.Path, "ignored")
	require.NoError(t, os.Mkdir(ignored, 0o700))
	nested := filepath.Join(ignored, "nested")
	runGit(t, other, "worktree", "add", "-qb", "nested", nested)
	remove := ws.RemoveRequest{
		ProjectKey:              p.Key,
		WorktreeID:              w.ID,
		ForceDiscardUncommitted: true,
		DeleteBranchName:        "",
		ExpectedBranchOID:       "",
	}

	// Act and assert preflight neither removes nor unbinds the managed worktree.
	_, err = s.RemoveManagedWorktree(ctx, remove)
	require.ErrorIs(t, err, workspace.ErrWorktreeContainsNestedCheckout)
	require.FileExists(t, filepath.Join(nested, ".git"))
	current, err := repo.GetWorktree(ctx, w.ID)
	require.NoError(t, err)
	require.Equal(t, workspace.WorktreeStatusReady, current.Status)

	// Act on the lightweight and full status views before checkout teardown.
	projects, err := s.ListProjects(ctx)
	require.NoError(t, err)
	full, err := s.ListProjectWorktrees(ctx, p.Key, true, false)
	require.NoError(t, err)
	light, err := s.ListProjectWorktrees(ctx, p.Key, false, false)
	// Assert both report the same checkout, with Git status only in the full view.
	require.NoError(t, err)
	require.True(t, full.Main.GitStatus.IsSome())
	require.True(t, light.Main.GitStatus.IsNone())
	require.Len(t, projects, 1)
	require.Equal(t, 1, projects[0].ReadyWorktrees)
	inspected, err := s.InspectPath(ctx, w.Path)
	require.NoError(t, err)
	require.True(t, inspected.Registered)
	require.Equal(t, p.Key, inspected.Project.Key)
	require.Equal(t, 1, inspected.ReadyWorktrees)
	require.Len(t, full.Worktrees, 1)
	require.Equal(t, w.ID, full.Worktrees[0].ID)
	require.True(t, full.Worktrees[0].GitStatus.IsSome())
	require.True(t, light.Worktrees[0].GitStatus.IsNone())
	_, err = s.ValidateWorktreeForLaunch(ctx, p.Key, w.ID, "")
	require.NoError(t, err)

	// Arrange ordinary dirt after the nested checkout is removed by its owner.
	runGit(t, other, "worktree", "remove", nested)
	dirty := filepath.Join(w.Path, "untracked")
	require.NoError(t, os.WriteFile(dirty, []byte("not committed"), 0o600))
	remove.ForceDiscardUncommitted = false
	// Act and assert dirty preflight fails without touching the file.
	_, err = s.RemoveManagedWorktree(ctx, remove)
	var dirtyErr *workspace.DirtyWorktreeError
	require.ErrorAs(t, err, &dirtyErr)
	require.ErrorIs(t, err, workspace.ErrWorktreeDirty)
	require.Equal(t, 1, dirtyErr.Status.UntrackedCount)
	require.FileExists(t, dirty)
	require.NoError(t, os.Remove(dirty))

	// Arrange a tracked edit that Git ordinarily hides from status.
	runGit(t, w.Path, "update-index", "--skip-worktree", tracked)
	trackedFile := filepath.Join(w.Path, tracked)
	require.NoError(t, os.WriteFile(trackedFile, []byte("local edit\n"), 0o600))

	// Act without discard consent and assert the dirty file and the checkout survive.
	_, err = s.RemoveManagedWorktree(ctx, remove)
	require.ErrorAs(t, err, &dirtyErr)
	require.Equal(t, 1, dirtyErr.Status.ModifiedCount)
	saved, err := os.ReadFile(trackedFile)
	require.NoError(t, err)
	require.Equal(t, "local edit\n", string(saved))
	require.NoError(t, os.WriteFile(trackedFile, []byte("committed\n"), 0o600))

	// Arrange a Git lock and exercise the reversible refusal.
	runGit(t, root, "worktree", "lock", w.Path)
	_, err = s.RemoveManagedWorktree(ctx, remove)
	require.ErrorIs(t, err, workspace.ErrWorktreeLocked)
	runGit(t, root, "worktree", "unlock", w.Path)

	// Act with a stale reviewed branch tip and assert checkout state is left intact.
	remove.DeleteBranchName, remove.ExpectedBranchOID = "topic", "stale"
	_, err = s.RemoveManagedWorktree(ctx, remove)
	require.ErrorIs(t, err, workspace.ErrWorktreeBranchChanged)
	require.DirExists(t, w.Path)

	// Act using the reviewed live branch tip.
	remove.ExpectedBranchOID = runGit(t, w.Path, "rev-parse", "HEAD")
	result, err := s.RemoveManagedWorktree(ctx, remove)
	// Assert the reversible guard was released, removal is committed, and the branch is gone.
	require.NoError(t, err)
	require.True(t, result.Removed)
	require.NoError(t, result.BranchDeleteError)
	require.True(t, result.BranchDeleted)
	require.NoDirExists(t, w.Path)
	require.Empty(t, runGit(t, root, "branch", "--list", "topic"))
	current, err = repo.GetWorktree(ctx, w.ID)
	require.NoError(t, err)
	require.Equal(t, workspace.WorktreeStatusRemoved, current.Status)
	_, err = s.ValidateWorktreeForLaunch(ctx, p.Key, w.ID, "")
	require.ErrorIs(t, err, workspace.ErrWorktreeRemoved)
}

// TestForgetAndReimport keeps checkout management independent from the files on disk.
func TestForgetAndReimport(t *testing.T) {
	t.Parallel()
	// Arrange a project and an unregistered external checkout.
	ctx := t.Context()
	s, repo, _ := newWorkspace(t)
	root := fixtureRepository(t)
	project, err := s.AddProject(ctx, root, "", nil)
	require.NoError(t, err)
	p := project.Project
	path := filepath.Join(canonicalTemp(t), "external")
	runGit(t, root, "worktree", "add", "-qb", "external", path)

	detached := filepath.Join(canonicalTemp(t), "detached")
	runGit(t, root, "worktree", "add", "--detach", detached)
	runGit(t, root, "worktree", "lock", detached)
	scratch := filepath.Join(canonicalTemp(t), "agent-scratch", "hidden")
	runGit(t, root, "worktree", "add", "-qb", "hidden", scratch)
	// Act on inspection-only and foreign paths; none can be imported.
	for _, candidate := range []string{root, scratch, detached, fixtureRepository(t)} {
		_, importErr := s.ImportExternalWorktree(ctx, p.Key, candidate)
		require.ErrorIs(t, importErr, workspace.ErrImportNotEligible)
	}
	// Act on the named and detached inventory.
	choices, err := s.ListProjectWorktrees(ctx, p.Key, true, true)
	require.NoError(t, err)
	require.Len(t, choices.Unregistered, 2)
	require.Equal(t, detached, choices.Unregistered[1].Path)
	require.False(t, choices.Unregistered[1].Importable)
	require.True(t, choices.Unregistered[1].GitStatus.MustGet().Locked)
	require.True(t, choices.Unregistered[0].Importable)
	require.True(t, choices.Unregistered[0].GitStatus.IsSome())
	// Act on the unregistered status and assert the live checkout identity.
	status, err := s.CheckoutStatus(ctx, p.Key, mo.None[string](), mo.Some(path))
	require.NoError(t, err)
	require.Equal(t, path, status.Path)
	require.True(t, status.GitStatus.IsSome())
	// Act on the import and forget cycle.
	alias := filepath.Join(canonicalTemp(t), "alias")
	require.NoError(t, os.Symlink(path, alias))
	_, err = s.CheckoutStatus(ctx, p.Key, mo.None[string](), mo.Some(alias))
	require.ErrorIs(t, err, workspace.ErrStaleCheckout)
	tree, err := s.ImportExternalWorktree(ctx, p.Key, alias)
	require.NoError(t, err)
	require.Equal(t, path, tree.Path)
	// Assert registered paths move out of unregistered navigation.
	registered, err := s.ListProjectWorktrees(ctx, p.Key, false, true)
	require.NoError(t, err)
	require.Len(t, registered.Unregistered, 1)
	require.Equal(t, detached, registered.Unregistered[0].Path)
	require.NoError(t, s.ForgetExternalWorktree(ctx, p.Key, tree.ID))
	// Assert no disk or Git mutation occurred, and the old registry identity is gone.
	require.FileExists(t, filepath.Join(path, ".git"))
	_, err = repo.GetWorktree(ctx, tree.ID)
	require.ErrorIs(t, err, workspace.ErrWorktreeNotFound)

	// Act by importing the same checkout again and assert a fresh durable identity.
	fresh, err := s.ImportExternalWorktree(ctx, p.Key, path)
	require.NoError(t, err)
	require.NotEqual(t, tree.ID, fresh.ID)
}
