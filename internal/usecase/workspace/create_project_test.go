//go:build !integration

package workspace

import (
	"context"
	"errors"
	"testing"

	"go.uber.org/mock/gomock"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// TestCloneURLs accepts repository paths used by HTTPS and SSH providers, including absolute scp paths.
func TestCloneURLs(t *testing.T) {
	t.Parallel()
	for _, remote := range []string{
		"git@code.example:/srv/repo.git", "git@code.example:org/repo.git",
		"ssh://git@code.example:2222/srv/repo", "https://code.example/org/demo",
	} {
		// Act and assert each source is eligible for cloning.
		require.True(t, validRemote(remote), remote)
	}
}

// TestInterruptedProjectCleanup reports failed cleanup instead of an ordinary cancellation.
func TestInterruptedProjectCleanup(t *testing.T) {
	t.Parallel()
	// Arrange an interruption where the directory adapter also failed to remove the partial clone.
	m := mockWorkspace(t)
	cleanup := errors.New("remove staging directory: permission denied")
	m.dirs.EXPECT().ResolveWorkingDirectory("/dev").Return("/dev", nil)
	m.dirs.EXPECT().
		CreateProjectDirectory(gomock.Any(), "/dev/demo", gomock.Any()).
		Return(errors.Join(context.Canceled, ErrProjectCleanup, cleanup))
	m.live.EXPECT().NotifyWorkspaceChanged()
	// Act and drain the worker before reading its retained outcome.
	op, err := m.svc.StartProject(t.Context(), web.CreateProjectRequest{
		OperationID:   "cleanup",
		ParentPath:    "/dev",
		DisplayName:   "",
		FolderName:    "demo",
		InitializeGit: false,
		RepositoryURL: mo.Some("git@example.org:org/demo.git"),
		GroupIDs:      nil,
	})
	require.NoError(t, err)
	require.NoError(t, m.svc.Close(t.Context()))
	result, err := m.svc.GetOperation(t.Context(), op.ID)
	// Assert the failure is actionable and neither cause was lost.
	require.NoError(t, err)
	require.Equal(t, workspace.ProvisionPhaseFailed, result.Phase)
	require.ErrorIs(t, result.Err, context.Canceled)
	require.ErrorIs(t, result.Err, cleanup)
}

// TestInvalidProjectCreation rejects traversal, ambiguous Git actions and non-remote sources before admission.
func TestInvalidProjectCreation(t *testing.T) {
	t.Parallel()
	// Arrange input that must never trigger filesystem or Git access.
	s := mockWorkspace(t).svc
	for _, tc := range []struct {
		parent, name, remote string
		init                 bool
	}{
		{"relative", "dir", "", false},
		{"/tmp", "", "", false},
		{"/tmp", "..", "", false},
		{"/tmp", "a/b", "", false},
		{"/tmp", "a", "https://example.org/a.git", true},
		{"/tmp", "a", "file:///tmp/a", false},
		{"/tmp", "a", "ext::command", false},
		{"/tmp", "a", "-oProxyCommand=x:path", false},
		{"/tmp", "a", "/local/repo", false},
		{"/tmp", "a", "ssh://example.org", false},
	} {
		// Act with a reusable ID to verify invalid submissions do not claim it.
		_, err := s.StartProject(t.Context(), web.CreateProjectRequest{
			OperationID:   "project",
			ParentPath:    tc.parent,
			DisplayName:   "",
			FolderName:    tc.name,
			InitializeGit: tc.init,
			RepositoryURL: mo.EmptyableToOption(tc.remote),
			GroupIDs:      nil,
		})
		// Assert a typed error is available at the boundary.
		require.ErrorIs(t, err, workspace.ErrInvalidRequest, "%+v", tc)
	}
}
