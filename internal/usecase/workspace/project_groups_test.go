//go:build !integration

package workspace

import (
	"context"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// TestAddProjectNormalizesGroupsAndRejectsBlank verifies AddProject normalizes group IDs and rejects blank entries.
func TestAddProjectNormalizesGroupsAndRejectsBlank(t *testing.T) {
	t.Parallel()
	// Arrange a workspace service with mocked adapters.
	ctx := t.Context()
	m := mockWorkspace(t)
	p := projectFixture()

	// Act and assert blank group ID fails before filesystem or repository calls.
	_, err := m.svc.AddProject(ctx, p.RootPath, "Demo", []string{"grp_a", "   "})
	require.ErrorIs(t, err, projectgroup.ErrInvalidGroupID)

	// Arrange explicit registration with unsorted duplicate group IDs.
	m.dirs.EXPECT().ResolveWorkingDirectory(p.RootPath).Return(p.RootPath, nil)
	m.dirs.EXPECT().ResolveGitCommonDir(ctx, p.RootPath).Return(p.GitCommonDir, nil)
	m.git.EXPECT().ResolveMainCheckout(ctx, p.RootPath).Return(MainCheckoutInfo{
		RootPath:     p.RootPath,
		GitCommonDir: p.GitCommonDir.OrEmpty(),
		Name:         p.Name,
	}, nil)
	m.repo.EXPECT().ListProjectWorktrees(ctx, p.Key).Return(nil, nil)
	m.repo.EXPECT().ListProjectChats(ctx, p.Key).Return(nil, nil)
	expectedProject := p
	expectedProject.DisplayName = mo.Some("Demo")
	saved := expectedProject
	saved.Explicit = true
	m.repo.EXPECT().
		UpsertExplicitProject(ctx, expectedProject, []string{"grp_a", "grp_b"}, false).
		Return(saved, []string{"grp_a", "grp_b"}, nil)
	m.live.EXPECT().NotifyWorkspaceChanged()

	// Act by registering with unsorted duplicate group IDs.
	got, err := m.svc.AddProject(ctx, p.RootPath, "Demo", []string{" grp_b ", "grp_a", "grp_b"})

	// Assert normalized group IDs are returned in the summary.
	require.NoError(t, err)
	require.Equal(t, []string{"grp_a", "grp_b"}, got.GroupIDs)
	require.Equal(t, saved, got.Project)
}

// TestUpdateProjectGeneral verifies validation, normalization, atomic commit, and error handling.
func TestUpdateProjectGeneral(t *testing.T) {
	t.Parallel()
	// Arrange a workspace service with an explicitly registered project.
	ctx := t.Context()
	m := mockWorkspace(t)
	p := projectFixture()
	p.Explicit = true

	// Act and assert an empty patch fails before reading storage.
	_, err := m.svc.UpdateProjectGeneral(ctx, p.Key, web.UpdateProjectGeneralRequest{
		DisplayName: mo.None[string](),
		GroupIDs:    mo.None[[]string](),
	})
	require.ErrorIs(t, err, workspace.ErrInvalidRequest)

	// Act and assert a blank group ID fails before reading storage.
	_, err = m.svc.UpdateProjectGeneral(ctx, p.Key, web.UpdateProjectGeneralRequest{
		DisplayName: mo.Some("Label"),
		GroupIDs:    mo.Some([]string{"grp_1", " "}),
	})
	require.ErrorIs(t, err, projectgroup.ErrInvalidGroupID)

	// Arrange an atomic name + groups update.
	m.repo.EXPECT().GetProjectWithGroups(ctx, p.Key).Return(p, []string{"grp_old"}, nil)
	m.repo.EXPECT().ListProjectWorktrees(ctx, p.Key).Return(nil, nil)
	m.repo.EXPECT().ListProjectChats(ctx, p.Key).Return(nil, nil)
	updated := p
	updated.DisplayName = mo.Some("Renamed")
	m.repo.EXPECT().
		UpdateProjectGeneral(ctx, p, mo.Some("Renamed"), mo.Some([]string{"grp_a", "grp_b"})).
		Return(updated, []string{"grp_a", "grp_b"}, nil)
	m.live.EXPECT().NotifyWorkspaceChanged()

	// Act by updating both display name and unsorted duplicate groups.
	got, err := m.svc.UpdateProjectGeneral(ctx, p.Key, web.UpdateProjectGeneralRequest{
		DisplayName: mo.Some("Renamed"),
		GroupIDs:    mo.Some([]string{"grp_b", "grp_a", "grp_b"}),
	})

	// Assert snapshot-consistent metadata and groups are returned.
	require.NoError(t, err)
	require.True(t, got.Registered)
	require.Equal(t, mo.Some("Renamed"), got.Project.DisplayName)
	require.Equal(t, []string{"grp_a", "grp_b"}, got.GroupIDs)

	// Arrange an observed project rejected by repository explicit-only guard.
	m.repo.EXPECT().GetProjectWithGroups(ctx, p.Key).Return(p, []string{}, nil)
	m.repo.EXPECT().ListProjectWorktrees(ctx, p.Key).Return(nil, nil)
	m.repo.EXPECT().ListProjectChats(ctx, p.Key).Return(nil, nil)
	m.repo.EXPECT().
		UpdateProjectGeneral(ctx, p, mo.None[string](), mo.Some([]string{"grp_a"})).
		Return(workspace.Project{}, nil, workspace.ErrProjectNotRegistered)

	// Act and assert ErrProjectNotRegistered propagates without live notification.
	_, err = m.svc.UpdateProjectGeneral(ctx, p.Key, web.UpdateProjectGeneralRequest{
		DisplayName: mo.None[string](),
		GroupIDs:    mo.Some([]string{"grp_a"}),
	})
	require.ErrorIs(t, err, workspace.ErrProjectNotRegistered)
}

// TestStartProjectGroupsAdmissionRetryAndMidCloneDeletion verifies StartProject group idempotency and survival rules.
func TestStartProjectGroupsAdmissionRetryAndMidCloneDeletion(t *testing.T) {
	t.Parallel()
	// Arrange a workspace service with mocked adapters and a gate blocking project directory creation.
	ctx := t.Context()
	m := mockWorkspace(t)

	// Act and assert blank group ID fails before admission.
	_, err := m.svc.StartProject(ctx, web.CreateProjectRequest{
		DisplayName:   "App",
		OperationID:   "op-groups",
		ParentPath:    "/dev",
		FolderName:    "app",
		InitializeGit: false,
		RepositoryURL: mo.None[string](),
		GroupIDs:      []string{"grp_a", ""},
	})
	require.ErrorIs(t, err, projectgroup.ErrInvalidGroupID)

	// Arrange a missing group at initial admission; operationID must be released afterward.
	m.repo.EXPECT().ValidateProjectGroupIDs(gomock.Any(), []string{"grp_missing"}).Return(projectgroup.ErrNotFound)
	_, err = m.svc.StartProject(ctx, web.CreateProjectRequest{
		DisplayName:   "App",
		OperationID:   "op-groups",
		ParentPath:    "/dev",
		FolderName:    "app",
		InitializeGit: false,
		RepositoryURL: mo.None[string](),
		GroupIDs:      []string{"grp_missing"},
	})
	require.ErrorIs(t, err, projectgroup.ErrNotFound)

	// Arrange a newly admitted operation with two groups whose worker pauses before registration.
	entered := make(chan struct{})
	release := make(chan struct{})
	m.repo.EXPECT().ValidateProjectGroupIDs(gomock.Any(), []string{"grp_a", "grp_b"}).Return(nil).Times(1)
	m.dirs.EXPECT().ResolveWorkingDirectory("/dev").Return("/dev", nil)
	m.dirs.EXPECT().CreateProjectDirectory(gomock.Any(), "/dev/app", gomock.Any()).DoAndReturn(
		func(_ context.Context, _ string, _ func(string) error) error {
			close(entered)
			<-release
			return nil
		},
	)
	m.dirs.EXPECT().ResolveWorkingDirectory("/dev/app").Return("/dev/app", nil)
	m.dirs.EXPECT().ResolveGitCommonDir(gomock.Any(), "/dev/app").Return(mo.None[string](), nil)
	expected := m.svc.newProject("", "/dev/app", "app")
	expected.DisplayName = mo.Some("App")
	saved := expected
	saved.Explicit = true
	m.repo.EXPECT().ListProjectWorktrees(gomock.Any(), expected.Key).Return(nil, nil)
	m.repo.EXPECT().ListProjectChats(gomock.Any(), expected.Key).Return(nil, nil)
	// Worker passes ignoreMissingGroups=true so a group deleted mid-clone is omitted without failing registration.
	m.repo.EXPECT().
		UpsertExplicitProject(gomock.Any(), expected, []string{"grp_a", "grp_b"}, true).
		Return(saved, []string{"grp_a"}, nil)
	m.live.EXPECT().NotifyWorkspaceChanged()

	// Act by admitting with the previously released operation ID.
	op, err := m.svc.StartProject(ctx, web.CreateProjectRequest{
		DisplayName:   "App",
		OperationID:   "op-groups",
		ParentPath:    "/dev",
		FolderName:    "app",
		InitializeGit: false,
		RepositoryURL: mo.None[string](),
		GroupIDs:      []string{"grp_b", "grp_a", "grp_b"},
	})
	require.NoError(t, err)
	<-entered

	// Act by retrying with the same normalized group set in a different order; ValidateProjectGroupIDs is NOT re-called.
	retry, err := m.svc.StartProject(ctx, web.CreateProjectRequest{
		DisplayName:   "App",
		OperationID:   "op-groups",
		ParentPath:    "/dev",
		FolderName:    "app",
		InitializeGit: false,
		RepositoryURL: mo.None[string](),
		GroupIDs:      []string{"grp_a", "grp_b"},
	})
	require.NoError(t, err)
	require.Equal(t, op.ID, retry.ID)

	// Act by retrying with a different group set under the same operation ID.
	_, err = m.svc.StartProject(ctx, web.CreateProjectRequest{
		DisplayName:   "App",
		OperationID:   "op-groups",
		ParentPath:    "/dev",
		FolderName:    "app",
		InitializeGit: false,
		RepositoryURL: mo.None[string](),
		GroupIDs:      []string{"grp_a"},
	})
	require.ErrorIs(t, err, workspace.ErrOperationConflict)

	// Act by letting the worker complete and reading the retained terminal state.
	close(release)
	require.NoError(t, m.svc.Close(ctx))
	done, err := m.svc.GetOperation(ctx, op.ID)

	// Assert registration succeeded with the surviving group ID.
	require.NoError(t, err)
	require.Equal(t, workspace.ProvisionPhaseReady, done.Phase)
	project, ok := done.Project.Get()
	require.True(t, ok)
	require.Equal(t, []string{"grp_a"}, project.GroupIDs)
}
