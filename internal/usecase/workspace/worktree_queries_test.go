//go:build !integration

package workspace

import (
	"errors"
	"io/fs"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
)

// checkoutFixture supplies an observation for a canonical checkout path.
func checkoutFixture(p workspace.Project, path string, linked, absent bool) workspace.CheckoutInfo {
	return workspace.CheckoutInfo{
		Root:          path,
		GitCommonDir:  p.GitCommonDir,
		Branch:        mo.Some("topic"),
		HeadOID:       mo.None[string](),
		IsLinked:      linked,
		Detached:      false,
		Bare:          false,
		MissingOnDisk: absent,
	}
}

// TestProjectCheckoutCountsRespectDurableBinding never rebinds removed IDs to a new checkout at the old path.
func TestProjectCheckoutCountsRespectDurableBinding(t *testing.T) {
	t.Parallel()
	// Arrange a replacement checkout, a legacy chat in a shared subdirectory, and a missing main subdirectory.
	ctx := t.Context()
	m := mockWorkspace(t)
	p := projectFixture()
	ready := treeFixture(p)
	removed := ready
	removed.ID, removed.Status = "wt_removed", workspace.WorktreeStatusRemoved
	m.repo.EXPECT().GetProject(ctx, p.Key).Return(p, nil)
	m.repo.EXPECT().ListProjectWorktrees(ctx, p.Key).Return([]workspace.Worktree{removed, ready}, nil)
	m.git.EXPECT().
		InspectCheckout(ctx, p.RootPath).
		Return(checkoutFixture(p, p.RootPath, false, false), nil)
	m.git.EXPECT().
		InspectCheckout(ctx, ready.Path).
		Return(checkoutFixture(p, ready.Path, true, false), nil)
	m.git.EXPECT().
		InspectCheckout(ctx, ready.Path+"/sub").
		Return(checkoutFixture(p, ready.Path, true, false), nil)
	m.git.EXPECT().
		InspectCheckout(ctx, p.RootPath+"/missing").
		Return(checkoutFixture(p, "", false, true), nil)
	m.repo.EXPECT().ListProjectChats(ctx, p.Key).Return([]ProjectChat{
		{
			ID:          "bound",
			ProjectKey:  p.Key,
			PhysicalCWD: ready.Path,
			WorktreeID:  mo.Some(ready.ID),
			Archived:    false,
			Running:     true,
		},
		{
			ID:          "historical",
			ProjectKey:  p.Key,
			PhysicalCWD: ready.Path,
			WorktreeID:  mo.Some(removed.ID),
			Archived:    true,
			Running:     false,
		},
		{
			ID:          "legacy-one",
			ProjectKey:  p.Key,
			PhysicalCWD: ready.Path + "/sub",
			WorktreeID:  mo.None[string](),
			Archived:    false,
			Running:     false,
		},
		{
			ID:          "legacy-two",
			ProjectKey:  p.Key,
			PhysicalCWD: ready.Path + "/sub",
			WorktreeID:  mo.None[string](),
			Archived:    true,
			Running:     false,
		},
		{
			ID:          "missing-main",
			ProjectKey:  p.Key,
			PhysicalCWD: p.RootPath + "/missing",
			WorktreeID:  mo.None[string](),
			Archived:    true,
			Running:     false,
		},
	}, nil)

	// Act and assert checkout counts respect durable binding without unnecessary Git status probes.
	results, err := m.svc.ListProjectWorktrees(ctx, p.Key, false)
	require.NoError(t, err)
	require.Equal(t, 1, results.Main.ChatCount)
	require.Len(t, results.Worktrees, 1)
	require.Equal(t, 3, results.Worktrees[0].ChatCount)
	require.Equal(t, 1, results.Worktrees[0].RunningCount)
}

// TestProjectWorktreeStatusIsolatesBrokenCheckouts keeps sibling previews usable.
func TestProjectWorktreeStatusIsolatesBrokenCheckouts(t *testing.T) {
	t.Parallel()
	// Arrange a broken gitfile, a live checkout whose status fails, and a healthy checkout.
	ctx := t.Context()
	m := mockWorkspace(t)
	p := projectFixture()
	broken := treeFixture(p)
	unreadable, healthy := broken, broken
	unreadable.ID, unreadable.Path = "status-failed", "/storage/status-failed"
	healthy.ID, healthy.Path = "healthy", "/storage/healthy"
	failure := errors.New("fixture checkout failure")
	m.repo.EXPECT().GetProject(ctx, p.Key).Return(p, nil)
	m.git.EXPECT().InspectCheckout(ctx, p.RootPath).
		Return(checkoutFixture(p, p.RootPath, false, false), nil)
	m.repo.EXPECT().ListProjectWorktrees(ctx, p.Key).Return([]workspace.Worktree{broken, unreadable, healthy}, nil)
	m.repo.EXPECT().ListProjectChats(ctx, p.Key).Return(nil, nil)
	m.git.EXPECT().InspectCheckout(gomock.Any(), broken.Path).Return(workspace.CheckoutInfo{}, failure)
	for _, tree := range []workspace.Worktree{unreadable, healthy} {
		m.git.EXPECT().InspectCheckout(gomock.Any(), tree.Path).
			Return(checkoutFixture(p, tree.Path, true, false), nil)
		statusErr := error(nil)
		if tree.ID == unreadable.ID {
			statusErr = failure
		}
		m.git.EXPECT().InspectWorktreeStatus(gomock.Any(), StatusParams{
			RepoRoot:     p.RootPath,
			WorktreePath: tree.Path,
			BaseRef:      tree.BaseRef,
		}).Return(workspace.WorktreeGitStatus{}, statusErr)
	}

	// Act by requesting worktree status previews.
	views, err := m.svc.ListProjectWorktrees(ctx, p.Key, true)

	// Assert the broken checkout is unavailable, the unreadable preview is omitted, and the healthy preview remains.
	require.NoError(t, err)
	require.Len(t, views.Worktrees, 3)
	require.True(t, views.Worktrees[0].Checkout.MissingOnDisk)
	require.True(t, views.Worktrees[1].GitStatus.IsNone())
	require.True(t, views.Worktrees[2].GitStatus.IsSome())
}

// TestValidateLaunchRechecksLiveCheckout rejects unknown, busy, absent and replaced targets.
func TestValidateLaunchRechecksLiveCheckout(t *testing.T) {
	t.Parallel()
	// Arrange several distinct ways a registry selection may stop being a live checkout.
	ctx := t.Context()
	m := mockWorkspace(t)
	p := projectFixture()
	tree := treeFixture(p)
	otherProject, creating := tree, tree
	otherProject.ProjectKey = "another-project"
	creating.Status = workspace.WorktreeStatusCreating
	storageErr := errors.New("writer is closed")
	m.repo.EXPECT().GetWorktree(ctx, "missing").Return(workspace.Worktree{}, storageErr)
	m.repo.EXPECT().GetWorktree(ctx, "wrong-project").Return(otherProject, nil)
	m.repo.EXPECT().GetWorktree(ctx, "creating").Return(creating, nil)
	for _, id := range []string{"deleted-directory", "denied-directory", "nested", "replacement"} {
		m.repo.EXPECT().GetWorktree(ctx, id).Return(tree, nil)
	}
	m.dirs.EXPECT().ResolveWorkingDirectory("/gone").Return("", fs.ErrNotExist)
	m.dirs.EXPECT().ResolveWorkingDirectory("/denied").Return("", fs.ErrPermission)
	m.dirs.EXPECT().ResolveWorkingDirectory("/sub").Return("/outside", nil)
	m.dirs.EXPECT().ResolveWorkingDirectory(tree.Path).Return(tree.Path, nil)
	m.repo.EXPECT().GetProject(ctx, p.Key).Return(p, nil)
	m.git.EXPECT().
		InspectCheckout(ctx, tree.Path).
		Return(checkoutFixture(p, tree.Path, false, false), nil)

	// Act and assert each failure retains the corresponding launch contract.
	cases := []struct {
		id, path string
		cause    error
	}{
		{id: "missing", path: "", cause: storageErr},
		{id: "wrong-project", path: "", cause: workspace.ErrWorktreeNotFound},
		{id: "creating", path: "", cause: workspace.ErrWorktreeBusy},
		{id: "deleted-directory", path: "/gone", cause: workspace.ErrWorktreeRemoved},
		{id: "denied-directory", path: "/denied", cause: fs.ErrPermission},
		{id: "nested", path: "/sub", cause: workspace.ErrWorktreeNotFound},
		{id: "replacement", path: "", cause: workspace.ErrWorktreeRemoved},
	}
	for _, tc := range cases {
		_, err := m.svc.ValidateWorktreeForLaunch(ctx, p.Key, tc.id, tc.path)
		require.ErrorIs(t, err, tc.cause, "%s", tc.id)
	}
}

// TestActivePlainProjectCanBeReadButNotSetUp preserves the read-only path for external CLI directories.
func TestActivePlainProjectCanBeReadButNotSetUp(t *testing.T) {
	t.Parallel()
	// Arrange a plain external project recognized solely through its navigation origin.
	ctx := t.Context()
	m := mockWorkspace(t)
	root := "/plain"
	key := projectid.Key("", root)
	m.repo.EXPECT().GetProject(ctx, key).Return(workspace.Project{}, workspace.ErrProjectNotFound).Times(2)
	m.repo.EXPECT().FindProjectOrigin(ctx, key).Return(NavigationOrigin{
		GitCommonDir:    "",
		PhysicalCWD:     root,
		Managed:         false,
		InitializedAtMs: 1,
	}, nil).Times(2)
	m.dirs.EXPECT().ResolveWorkingDirectory(root).Return(root, nil).Times(2)
	m.dirs.EXPECT().ResolveGitCommonDir(ctx, root).Return(mo.None[string](), nil).Times(2)
	m.repo.EXPECT().ListProjectWorktrees(ctx, key).Return(nil, nil)
	m.repo.EXPECT().ListProjectChats(ctx, key).Return([]ProjectChat{
		{
			ID:          "active",
			ProjectKey:  key,
			PhysicalCWD: root,
			WorktreeID:  mo.None[string](),
			Archived:    false,
			Running:     false,
		},
		{ID: "old", ProjectKey: key, PhysicalCWD: root, WorktreeID: mo.None[string](), Archived: true, Running: false},
	}, nil)

	// Act on project detail and assert counts without registering the external folder.
	p, err := m.svc.GetProject(ctx, key)
	require.NoError(t, err)
	require.False(t, p.Registered)
	require.False(t, p.Project.IsGit())
	require.Equal(t, 1, p.ActiveChats)
	require.Equal(t, 1, p.ArchivedChats)

	// Act on the Git-only setup mutation and assert it is rejected before any writes.
	_, err = m.svc.UpdateSetupScript(ctx, key, "echo no")
	require.ErrorIs(t, err, workspace.ErrNotGitProject)

	// Arrange the plain project now known by an explicit registration.
	m.repo.EXPECT().GetProject(gomock.Any(), key).Return(p.Project, nil).Times(3)
	// Act and assert Git-only discovery, refs, and provisioning cannot treat a plain folder as a checkout.
	_, err = m.svc.DiscoverExternalWorktrees(ctx, key)
	require.ErrorIs(t, err, workspace.ErrNotGitProject)
	_, err = m.svc.ProjectRefs(ctx, key)
	require.ErrorIs(t, err, workspace.ErrNotGitProject)
	_, err = m.svc.StartProvision(ctx, provisionRequestFixture(key))
	require.ErrorIs(t, err, workspace.ErrNotGitProject)
}

// TestResolveCheckoutBinding matches the live root, ignoring removed registrations at the same path.
func TestResolveCheckoutBinding(t *testing.T) {
	t.Parallel()
	// Arrange ready and removed rows for the same checkout path with different bases.
	ctx := t.Context()
	m := mockWorkspace(t)
	project := projectFixture()
	project.Key = projectid.Key(project.GitCommonDir.OrEmpty(), project.RootPath)
	ready := treeFixture(project)
	ready.BaseRef = mo.Some("origin/main")
	removed := ready
	removed.ID, removed.Status, removed.BaseRef = "wt_removed", workspace.WorktreeStatusRemoved, mo.Some("other")
	m.repo.EXPECT().GetProject(ctx, project.Key).Return(project, nil)
	m.repo.EXPECT().ListProjectWorktrees(ctx, project.Key).Return([]workspace.Worktree{ready, removed}, nil)

	// Act on the canonical linked checkout, without giving a historical worktree ID.
	key, base, err := m.svc.ResolveCheckoutBinding(ctx, checkoutFixture(project, ready.Path, true, false))

	// Assert the returned base belongs to the live checkout identity.
	require.NoError(t, err)
	require.Equal(t, mo.Some(project.Key), key)
	require.Equal(t, ready.BaseRef, base)
}
