//go:build !integration

package workspace

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
)

// TestUpdateProjectMemory uses a historical project and only syncs after the policy commits.
func TestUpdateProjectMemory(t *testing.T) {
	t.Parallel()
	// Arrange an unregistered project backed by history, without resolving the live filesystem.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	m := mockWorkspace(t)
	memory := NewMockMemoryProjectSync(gomock.NewController(t))
	m.svc.memory = memory
	project := projectFixture()
	saved := project
	saved.MemoryExcluded = true
	gomock.InOrder(
		m.repo.EXPECT().GetProject(ctx, project.Key).Return(workspace.Project{}, workspace.ErrProjectNotFound),
		m.repo.EXPECT().FindHistoricalProjectOrigin(ctx, project.Key).Return(NavigationOrigin{
			GitCommonDir:    project.GitCommonDir.OrEmpty(),
			PhysicalCWD:     project.RootPath,
			Managed:         true,
			InitializedAtMs: 1,
		}, nil),
		m.repo.EXPECT().UpdateMemoryExclusion(ctx, project, true).DoAndReturn(
			func(_ context.Context, _ workspace.Project, _ bool) (workspace.Project, error) {
				cancel()
				return saved, nil
			},
		),
		memory.EXPECT().PurgeProject(context.WithoutCancel(ctx), project.Key),
		m.live.EXPECT().NotifyWorkspaceChanged(),
	)
	// Act and assert cancellation after commit cannot suppress the purge or the workspace invalidation.
	receipt, err := m.svc.UpdateProjectMemory(ctx, project.Key, true)
	require.NoError(t, err)
	require.True(t, receipt.Excluded)
	require.False(t, receipt.IndexingQueued)

	// Arrange inclusion while indexing is disabled, then act and assert the committed receipt reports no queue.
	gomock.InOrder(
		m.repo.EXPECT().GetProject(t.Context(), project.Key).Return(saved, nil),
		m.repo.EXPECT().UpdateMemoryExclusion(t.Context(), saved, false).Return(project, nil),
		memory.EXPECT().EnqueueProject(context.WithoutCancel(t.Context()), project.Key).Return(false),
		m.live.EXPECT().NotifyWorkspaceChanged(),
	)
	receipt, err = m.svc.UpdateProjectMemory(t.Context(), project.Key, false)
	require.NoError(t, err)
	require.False(t, receipt.Excluded)
	require.False(t, receipt.IndexingQueued)
}

// TestResolveMemoryProject uses persisted registry settings before trying a historical checkout.
func TestResolveMemoryProject(t *testing.T) {
	t.Parallel()
	// Arrange the same historical Git project before and after registration becomes available.
	ctx := t.Context()
	m := mockWorkspace(t)
	const metadata, checkout = "/separate/metadata", "/checkout"
	key := projectid.Key(metadata, checkout)
	m.repo.EXPECT().GetProject(ctx, key).Return(workspace.Project{}, workspace.ErrProjectNotFound)
	m.repo.EXPECT().FindHistoricalProjectOrigin(ctx, key).Return(NavigationOrigin{
		GitCommonDir:    metadata,
		PhysicalCWD:     checkout,
		Managed:         true,
		InitializedAtMs: 1,
	}, nil)

	// Act and assert that separate Git metadata never replaces the recorded checkout path.
	project, err := m.svc.ResolveMemoryProject(ctx, key)
	require.NoError(t, err)
	require.Equal(t, checkout, project.RootPath)
	require.Equal(t, key, project.Key)
	require.Equal(t, metadata, project.GitCommonDir.OrEmpty())
	require.False(t, project.Explicit)

	// Arrange a saved exclusion, followed by a failed registry read.
	project.MemoryExcluded, project.Explicit = true, true
	m.repo.EXPECT().GetProject(ctx, key).Return(project, nil)
	cause := errors.New("registry unavailable")
	m.repo.EXPECT().GetProject(ctx, key).Return(workspace.Project{}, cause)

	// Act and assert saved settings win and registry failures do not fall back to history.
	resolved, err := m.svc.ResolveMemoryProject(ctx, key)
	require.NoError(t, err)
	require.Equal(t, project, resolved)
	_, err = m.svc.ResolveMemoryProject(ctx, key)
	require.ErrorIs(t, err, cause)

	// Arrange an unknown project missing from both durable sources.
	m.repo.EXPECT().GetProject(ctx, "missing").Return(workspace.Project{}, workspace.ErrProjectNotFound)
	m.repo.EXPECT().FindHistoricalProjectOrigin(ctx, "missing").Return(NavigationOrigin{}, workspace.ErrProjectNotFound)
	// Act and assert missing history does not create an inferred project.
	_, err = m.svc.ResolveMemoryProject(ctx, "missing")
	require.ErrorIs(t, err, workspace.ErrProjectNotFound)
}
