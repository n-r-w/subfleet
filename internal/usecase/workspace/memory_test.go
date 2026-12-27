//go:build !integration

package workspace

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
)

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
