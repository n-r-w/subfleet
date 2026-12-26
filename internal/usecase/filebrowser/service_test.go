//go:build !integration

package filebrowser

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/usecase/webfile"
)

// TestBrowserUsesTaskOrigin distinguishes verified project browsing from host attribution.
func TestBrowserUsesTaskOrigin(t *testing.T) {
	t.Parallel()
	// Arrange a verified subdirectory and an observed-only task without a project path.
	ctrl := gomock.NewController(t)
	tasks, files := NewMockTaskWorkspaces(ctrl), NewMockBrowserFS(ctrl)
	svc := New(tasks, files)
	ctx := t.Context()
	gomock.InOrder(tasks.EXPECT().ResolveTaskDirectory(ctx, "project").Return("/checkout/sub", nil),
		files.EXPECT().ListProjectTree(ctx, "/checkout/sub", "", false).Return(TreeListing{
			RootPath:  "/checkout/sub",
			Path:      "",
			Entries:   nil,
			Truncated: false,
		}, nil))
	tasks.EXPECT().ResolveTaskDirectory(ctx, "host").Return("", web.ErrBrowserNoWorkingDirectory)
	gomock.InOrder(tasks.EXPECT().TaskExists(ctx, "host").Return(true, nil),
		files.EXPECT().ResolveHostPath("~/notes.txt").Return("/home/notes.txt", nil))
	tasks.EXPECT().TaskExists(ctx, "missing").Return(false, nil)

	// Act on the task's Project tree.
	tree, err := svc.TaskFileTree(ctx, "project", "", false)
	// Assert the project is anchored to the registered subdirectory.
	require.NoError(t, err)
	require.Equal(t, "/checkout/sub", tree.RootPath)
	// Act on Project and Host selections for a task with no registered directory.
	_, projectErr := svc.ResolveProjectFile(ctx, "host", "notes.txt")
	path, hostErr := svc.ResolveHostFile(ctx, "host", "~/notes.txt")
	// Assert only Project admission needs a registered base.
	require.ErrorIs(t, projectErr, web.ErrBrowserNoWorkingDirectory)
	require.NoError(t, hostErr)
	require.Equal(t, "/home/notes.txt", path)

	// Act on a Host selection for an unknown task.
	_, err = svc.ResolveHostFile(ctx, "missing", "/notes.txt")
	// Assert admission stops before probing the path.
	require.ErrorIs(t, err, web.ErrUnknownTask)
}

// TestProtectedProjectPath stays protected when used to request a grant.
func TestProtectedProjectPath(t *testing.T) {
	t.Parallel()
	// Arrange a visible task with a denied project file.
	ctrl := gomock.NewController(t)
	tasks, files := NewMockTaskWorkspaces(ctrl), NewMockBrowserFS(ctrl)
	svc := New(tasks, files)
	ctx := t.Context()
	tasks.EXPECT().ResolveTaskDirectory(ctx, "project").Return("/checkout", nil)
	files.EXPECT().ValidateProjectFile(ctx, "/checkout", "private").Return("", ErrProtected)
	// Act on a browser file selection.
	_, err := svc.ResolveProjectFile(ctx, "project", "private")
	// Assert the grant boundary reports denial, not an ordinary filesystem error.
	require.ErrorIs(t, err, webfile.ErrDenied)
}
