//go:build !integration

package workspace

import (
	"errors"
	"io/fs"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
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
	results, err := m.svc.ListProjectWorktrees(ctx, p.Key, false, false)
	require.NoError(t, err)
	require.Equal(t, 1, results.Main.ChatCount)
	require.Len(t, results.Worktrees, 1)
	require.Equal(t, 3, results.Worktrees[0].ChatCount)
	require.Equal(t, 2, results.Worktrees[0].ActiveChatCount)
	require.Zero(t, results.Main.ActiveChatCount)
	require.Equal(t, 1, results.Worktrees[0].RunningCount)
}

// TestPathRowWatch rejects stale path selectors rather than watching main.
func TestPathRowWatch(t *testing.T) {
	t.Parallel()
	// Arrange a missing project checkout.
	ctx, m, p := t.Context(), mockWorkspace(t), projectFixture()
	m.repo.EXPECT().GetProject(ctx, p.Key).Return(p, nil)
	m.trees.EXPECT().VerifyProjectWorktreePath(ctx, p.Key, "/gone").Return(LiveWorktree{}, workspace.ErrStaleCheckout)
	interest := web.MonitorInterest{
		Key:          "",
		Kind:         web.MonitorRow,
		ProjectKey:   p.Key,
		WorktreePath: "/gone",
		WorktreeID:   "",
		TaskID:       "",
		SessionID:    "",
		Scope:        "",
		Path:         "",
		Token:        "",
	}
	// Act by resolving its row watch.
	_, err := m.svc.ResolveCheckoutWatch(ctx, interest)
	// Assert stale selection is reported.
	require.ErrorIs(t, err, workspace.ErrStaleCheckout)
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
	m.git.EXPECT().InspectWorktreeStatus(ctx, StatusParams{
		DisplayLocked: mo.None[bool](),
		RepoRoot:      p.RootPath,
		WorktreePath:  p.RootPath,
		BaseRef:       mo.None[string](),
	}).Return(workspace.WorktreeGitStatus{}, nil)
	m.git.EXPECT().InspectCheckout(gomock.Any(), broken.Path).Return(workspace.CheckoutInfo{}, failure)
	for _, tree := range []workspace.Worktree{unreadable, healthy} {
		m.git.EXPECT().InspectCheckout(gomock.Any(), tree.Path).
			Return(checkoutFixture(p, tree.Path, true, false), nil)
		statusErr := error(nil)
		if tree.ID == unreadable.ID {
			statusErr = failure
		}
		m.git.EXPECT().InspectWorktreeStatus(gomock.Any(), StatusParams{
			DisplayLocked: mo.None[bool](),
			RepoRoot:      p.RootPath,
			WorktreePath:  tree.Path,
			BaseRef:       tree.BaseRef,
		}).Return(workspace.WorktreeGitStatus{}, statusErr)
	}

	// Act by requesting worktree status previews.
	views, err := m.svc.ListProjectWorktrees(ctx, p.Key, true, false)

	// Assert the broken checkout is unavailable, the unreadable preview is omitted, and the healthy preview remains.
	require.NoError(t, err)
	require.True(t, views.Main.GitStatus.IsSome())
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
	m.repo.EXPECT().GetProjectWithGroups(ctx, key).Return(workspace.Project{}, nil, workspace.ErrProjectNotFound)
	m.repo.EXPECT().GetProject(ctx, key).Return(workspace.Project{}, workspace.ErrProjectNotFound)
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
	m.repo.EXPECT().GetProject(gomock.Any(), key).Return(p.Project, nil).Times(4)
	// Act and assert Git-only import, refs, and provisioning cannot treat a plain folder as a checkout.
	_, err = m.svc.ImportExternalWorktree(ctx, key, root)
	require.ErrorIs(t, err, workspace.ErrNotGitProject)
	_, err = m.svc.ProjectRefs(ctx, key)
	require.ErrorIs(t, err, workspace.ErrNotGitProject)
	_, err = m.svc.StartProvision(ctx, provisionRequestFixture(key))
	require.ErrorIs(t, err, workspace.ErrNotGitProject)

	// Arrange the folder's light checkout observation and request its full inventory.
	m.git.EXPECT().InspectCheckout(ctx, root).Return(workspace.CheckoutInfo{}, nil)
	m.repo.EXPECT().ListProjectWorktrees(ctx, key).Return(nil, nil)
	m.repo.EXPECT().ListProjectChats(ctx, key).Return(nil, nil)
	// Act on the full inventory.
	views, err := m.svc.ListProjectWorktrees(ctx, key, true, true)
	// Assert the non-Git project does not yield Git status.
	require.NoError(t, err)
	require.True(t, views.Main.GitStatus.IsNone())
}

// TestUnregisteredRoster isolates discovery failures and counts unbound active chats by live root.
func TestUnregisteredRoster(t *testing.T) {
	t.Parallel()
	// Arrange a registered main checkout with an unbound chat in a linked subdirectory.
	m, ctx, p := mockWorkspace(t), t.Context(), projectFixture()
	m.repo.EXPECT().GetProject(ctx, p.Key).Return(p, nil).Times(2)
	m.git.EXPECT().InspectCheckout(ctx, p.RootPath).Return(checkoutFixture(p, p.RootPath, false, false), nil).Times(2)
	m.repo.EXPECT().ListProjectWorktrees(ctx, p.Key).Return(nil, nil).Times(2)
	info := checkoutFixture(p, "/other", true, false)
	m.repo.EXPECT().
		ListProjectChats(ctx, p.Key).
		Return([]ProjectChat{{
			ID: "chat", PhysicalCWD: "/other/sub", ProjectKey: p.Key,
			WorktreeID: mo.None[string](), Running: true, Archived: false,
		}}, nil).
		Times(2)
	m.git.EXPECT().InspectCheckout(ctx, "/other/sub").Return(info, nil).Times(2)
	m.trees.EXPECT().ListProjectLiveWorktrees(ctx, p.Key).Return(nil, errors.New("inventory unavailable"))
	m.trees.EXPECT().
		ListProjectLiveWorktrees(ctx, p.Key).
		Return([]LiveWorktree{{PhysicalPath: info.Root, Info: info, Entry: workspace.LinkedWorktreeEntry{
			Path:     info.Root,
			Branch:   info.Branch,
			HeadOID:  mo.None[string](),
			Detached: false,
			Locked:   false,
			IsMain:   false,
			Bare:     false,
			Prunable: false,
		}}}, nil)
	m.repo.EXPECT().ListActiveWorktreePaths(ctx).Return(nil, nil)
	// Act and assert main survives the failed probe.
	rows, err := m.svc.ListProjectWorktrees(ctx, p.Key, false, true)
	require.NoError(t, err)
	require.Equal(t, p.RootPath, rows.Main.Path)
	require.Equal(t, mo.Some("inventory unavailable"), rows.UnregisteredError)
	// Act and assert a successful probe attributes the active chat.
	rows, err = m.svc.ListProjectWorktrees(ctx, p.Key, false, true)
	require.NoError(t, err)
	require.Len(t, rows.Unregistered, 1)
	require.Equal(t, 1, rows.Unregistered[0].ActiveChatCount)
	require.Equal(t, 1, rows.Unregistered[0].RunningCount)
}

// TestObservedGitInventory reads main without offering registry-only sibling discovery.
func TestObservedGitInventory(t *testing.T) {
	t.Parallel()
	// Arrange a visible Git project with no stored registration.
	ctx, m, p := t.Context(), mockWorkspace(t), projectFixture()
	m.repo.EXPECT().GetProject(ctx, p.Key).Return(workspace.Project{}, workspace.ErrProjectNotFound)
	m.repo.EXPECT().FindProjectOrigin(ctx, p.Key).Return(NavigationOrigin{
		GitCommonDir:    p.GitCommonDir.OrEmpty(),
		PhysicalCWD:     p.RootPath,
		Managed:         false,
		InitializedAtMs: 1,
	}, nil)
	m.dirs.EXPECT().ResolveWorkingDirectory(p.RootPath).Return(p.RootPath, nil)
	m.dirs.EXPECT().ResolveGitCommonDir(ctx, p.RootPath).Return(p.GitCommonDir, nil)
	m.git.EXPECT().ResolveMainCheckout(ctx, p.RootPath).Return(MainCheckoutInfo{
		RootPath:     p.RootPath,
		GitCommonDir: p.GitCommonDir.OrEmpty(),
		Name:         p.Name,
	}, nil)
	m.git.EXPECT().InspectCheckout(ctx, p.RootPath).Return(checkoutFixture(p, p.RootPath, false, false), nil)
	m.repo.EXPECT().ListProjectWorktrees(ctx, p.Key).Return(nil, nil)
	m.repo.EXPECT().ListProjectChats(ctx, p.Key).Return(nil, nil)
	// Act with discovery requested.
	rows, err := m.svc.ListProjectWorktrees(ctx, p.Key, false, true)
	// Assert the observed checkout remains available without a failed discovery warning.
	require.NoError(t, err)
	require.Equal(t, p.RootPath, rows.Main.Path)
	require.True(t, rows.UnregisteredError.IsNone())
	require.Nil(t, rows.Unregistered)
}
