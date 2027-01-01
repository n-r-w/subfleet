//go:build !integration

package filebrowser

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/usecase/webfile"
)

// TestBrowserUsesTaskOrigin distinguishes verified project browsing from host attribution.
func TestBrowserUsesTaskOrigin(t *testing.T) {
	t.Parallel()
	// Arrange a verified subdirectory and an observed-only task without a project path.
	ctrl := gomock.NewController(t)
	tasks, files := NewMockWorkspaces(ctrl), NewMockBrowserFS(ctrl)
	svc := New(tasks, files)
	ctx := t.Context()
	gomock.InOrder(
		tasks.EXPECT().
			ResolveTaskCheckoutDirectory(ctx, "project", mo.Some("member"), mo.None[string]()).
			Return("/checkout/sub", nil),
		files.EXPECT().ListProjectTree(ctx, "/checkout/sub", "", false, false).Return(TreeListing{
			RootPath:  "/checkout/sub",
			Path:      "",
			Entries:   nil,
			Truncated: false,
		}, nil),
	)
	tasks.EXPECT().
		ResolveTaskCheckoutDirectory(ctx, "host", mo.None[string](), mo.None[string]()).
		Return("", workspace.ErrNoWorkingDirectory)
	gomock.InOrder(tasks.EXPECT().TaskExists(ctx, "host").Return(true, nil),
		files.EXPECT().ResolveHostPath("~/notes.txt").Return("/home/notes.txt", nil))
	tasks.EXPECT().TaskExists(ctx, "missing").Return(false, nil)

	// Act on the task's Project tree.
	tree, err := svc.FileTree(ctx, web.FileBrowserTarget{
		WorktreePath: mo.None[string](),
		Kind:         web.TargetKindTask,
		TaskID:       "project",
		SessionID:    mo.Some("member"),
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
	}, "", false, false)
	// Assert the project is anchored to the registered subdirectory.
	require.NoError(t, err)
	require.Equal(t, "/checkout/sub", tree.RootPath)
	// Act on Project and Host selections for a task with no registered directory.
	_, projectErr := svc.ResolveProjectFile(ctx, taskOpenOwner("host"), "notes.txt")
	path, hostErr := svc.ResolveHostFile(ctx, taskOpenOwner("host"), "~/notes.txt")
	// Assert only Project admission needs a registered base.
	require.ErrorIs(t, projectErr, workspace.ErrNoWorkingDirectory)
	require.NoError(t, hostErr)
	require.Equal(t, "/home/notes.txt", path)

	// Act on a Host selection for an unknown task.
	_, err = svc.ResolveHostFile(ctx, taskOpenOwner("missing"), "/notes.txt")
	// Assert admission stops before probing the path.
	require.ErrorIs(t, err, web.ErrUnknownTask)
}

// TestProtectedProjectPath stays protected when used to request a grant.
func TestProtectedProjectPath(t *testing.T) {
	t.Parallel()
	// Arrange a visible task with a denied project file.
	ctrl := gomock.NewController(t)
	tasks, files := NewMockWorkspaces(ctrl), NewMockBrowserFS(ctrl)
	svc := New(tasks, files)
	ctx := t.Context()
	tasks.EXPECT().
		ResolveTaskCheckoutDirectory(ctx, "project", mo.None[string](), mo.None[string]()).
		Return("/checkout", nil)
	files.EXPECT().ValidateProjectFile(ctx, "/checkout", "private").Return("", ErrProtected)
	// Act on a browser file selection.
	_, err := svc.ResolveProjectFile(ctx, taskOpenOwner("project"), "private")
	// Assert the grant boundary reports denial, not an ordinary filesystem error.
	require.ErrorIs(t, err, webfile.ErrDenied)
}

// taskOpenOwner identifies a task for the file-admission tests.
func taskOpenOwner(id string) webfile.BrowserOpenOwner {
	return webfile.BrowserOpenOwner{
		WorktreePath: mo.None[string](),
		SessionID:    mo.None[string](),
		Kind:         webfile.BrowserOwnerTask,
		OwnerID:      id,
		WorktreeID:   mo.None[string](),
	}
}

// TestPathSearchWatch binds recursive search to the selected task worktree.
func TestPathSearchWatch(t *testing.T) {
	t.Parallel()
	// Arrange a task search scoped to the linked checkout.
	ctrl := gomock.NewController(t)
	tasks, files := NewMockWorkspaces(ctrl), NewMockBrowserFS(ctrl)
	ctx := t.Context()
	tasks.EXPECT().ResolveTaskCheckoutDirectory(ctx, "t", mo.None[string](), mo.Some("/linked")).Return("/linked", nil)
	files.EXPECT().ResolveProjectDirectory(ctx, "/linked", "").Return("/linked", nil, nil)
	interest := web.MonitorInterest{
		Key:          "",
		Kind:         web.MonitorSearch,
		ProjectKey:   "",
		WorktreePath: "/linked",
		WorktreeID:   "",
		TaskID:       "t",
		SessionID:    "",
		Scope:        "",
		Path:         "",
		Token:        "",
	}
	// Act by resolving the browser watch.
	binding, err := New(tasks, files).ResolveBrowserWatch(ctx, interest)
	// Assert the watch follows the selected directory.
	require.NoError(t, err)
	require.Equal(t, "/linked", binding.Path)
}
