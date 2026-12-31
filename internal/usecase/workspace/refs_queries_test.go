//go:build !integration

package workspace

import (
	"errors"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// TestRefQueriesClassifyRegisteredOccupancy shares the same registry association for paths and project keys.
func TestRefQueriesClassifyRegisteredOccupancy(t *testing.T) {
	t.Parallel()
	// Arrange both descriptions of the same Git project and a registered linked checkout.
	ctx := t.Context()
	m := mockWorkspace(t)
	p := projectFixture()
	w := treeFixture(p)
	refs := branchChoices()
	refs.Worktrees = []workspace.LinkedWorktreeEntry{
		{
			Path: p.RootPath, HeadOID: mo.None[string](), Branch: mo.Some("main"), Detached: false, Bare: false,
			Prunable: false, Locked: false, IsMain: true,
		},
		{
			Path: w.Path, HeadOID: mo.None[string](), Branch: mo.Some("topic"), Detached: false, Bare: false,
			Prunable: true, Locked: false, IsMain: false,
		},
		{
			Path: "/detached", HeadOID: mo.Some("oid"), Branch: mo.None[string](), Detached: true, Bare: false,
			Prunable: false, Locked: false, IsMain: false,
		},
	}
	m.repo.EXPECT().GetProject(ctx, p.Key).Return(p, nil)
	m.dirs.EXPECT().ResolveWorkingDirectory(w.Path).Return(w.Path, nil).Times(3)
	m.dirs.EXPECT().ResolveGitCommonDir(ctx, w.Path).Return(p.GitCommonDir, nil).Times(3)
	m.git.EXPECT().ResolveMainCheckout(ctx, w.Path).Return(MainCheckoutInfo{
		RootPath:     p.RootPath,
		GitCommonDir: p.GitCommonDir.OrEmpty(),
		Name:         p.Name,
	}, nil).Times(3)
	m.git.EXPECT().InspectCheckout(ctx, p.RootPath).
		Return(checkoutFixture(p, p.RootPath, false, false), nil).Times(3)
	m.git.EXPECT().ListRefs(ctx, p.RootPath).Return(refs, nil).Times(4)
	m.repo.EXPECT().ListProjectWorktrees(ctx, p.Key).Return([]workspace.Worktree{w}, nil).Times(4)

	// Act from both selectors without changing Git or persistence.
	byKey, err := m.svc.ProjectRefs(ctx, p.Key)
	require.NoError(t, err)
	byPath, err := m.svc.PathRefs(ctx, w.Path)
	// Assert the linked occupant exposes the registered identity even while prunable.
	require.NoError(t, err)
	require.Equal(t, byPath, byKey)
	require.Equal(t, "main", byPath.MainBranch.OrEmpty())
	require.Equal(t, w.ID, byPath.Occupancy["topic"].WorktreeID.OrEmpty())
	require.True(t, byPath.Occupancy["topic"].Prunable)
	require.Len(t, byPath.Occupancy, 2)

	// Act by refreshing a repository without a remote and assert it returns the same cached choices.
	updated, err := m.svc.FetchPathRefs(ctx, w.Path, mo.None[string]())
	require.NoError(t, err)
	require.Equal(t, byPath, updated)
	// Act and assert an explicitly requested unknown remote does not start a Git fetch.
	_, err = m.svc.FetchPathRefs(ctx, w.Path, mo.Some("unknown"))
	require.Error(t, err)
}

// TestRefQueriesPropagatePortFailures does not hide bad project paths or Git discovery errors.
func TestRefQueriesPropagatePortFailures(t *testing.T) {
	t.Parallel()
	// Arrange a known project with Git failure, a missing project, and an inaccessible path.
	ctx := t.Context()
	m := mockWorkspace(t)
	p := projectFixture()
	cause := errors.New("fixture discovery failed")
	m.repo.EXPECT().GetProjectWithGroups(ctx, "missing").Return(workspace.Project{}, nil, workspace.ErrProjectNotFound)
	m.repo.EXPECT().GetProject(ctx, "missing").Return(workspace.Project{}, workspace.ErrProjectNotFound).Times(2)
	m.repo.EXPECT().FindProjectOrigin(ctx, "missing").Return(NavigationOrigin{}, cause).Times(3)
	m.dirs.EXPECT().ResolveWorkingDirectory("/denied").Return("", cause).Times(2)
	m.repo.EXPECT().GetProject(ctx, p.Key).Return(p, nil).Times(2)
	m.git.EXPECT().ListRefs(ctx, p.RootPath).Return(RawGitRefs{}, cause)
	m.git.EXPECT().InspectCheckout(ctx, p.RootPath).
		Return(checkoutFixture(p, p.RootPath, false, false), nil).Times(2)
	m.git.EXPECT().ListRefs(ctx, p.RootPath).Return(branchChoices(), nil)
	m.repo.EXPECT().ListProjectWorktrees(ctx, p.Key).Return(nil, cause)

	// Act on project-key and path queries and assert the cause is visible before any attempted mutation.
	_, err := m.svc.GetProject(ctx, "missing")
	require.ErrorIs(t, err, cause)
	_, err = m.svc.ProjectRefs(ctx, "missing")
	require.ErrorIs(t, err, cause)
	_, err = m.svc.FetchProjectRefs(ctx, "missing", mo.None[string]())
	require.ErrorIs(t, err, cause)
	_, err = m.svc.PathRefs(ctx, "/denied")
	require.ErrorIs(t, err, cause)
	_, err = m.svc.FetchPathRefs(ctx, "/denied", mo.None[string]())
	require.ErrorIs(t, err, cause)
	_, err = m.svc.ProjectRefs(ctx, p.Key)
	require.ErrorIs(t, err, cause)
	_, err = m.svc.FetchProjectRefs(ctx, p.Key, mo.None[string]())
	require.ErrorIs(t, err, cause)
}
