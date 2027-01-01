//go:build !integration

package workspace

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
)

// workspaceMocks groups generated ports used by unit tests without touching the host filesystem.
type workspaceMocks struct {
	trees     *MockLiveWorktrees
	svc       *Service
	repo      *MockRepository
	git       *MockGitAdapter
	dirs      *MockDirResolver
	live      *MockLiveNotifier
	cfg       *MockCatalogConfig
	execution *MockExecutionReleaser
	terminals *MockTerminalReleaser
}

// mockWorkspace provides a workspace service and its mock collaborators.
func mockWorkspace(t *testing.T) workspaceMocks {
	t.Helper()
	ctrl := gomock.NewController(t)
	repo, git, dirs := NewMockRepository(ctrl), NewMockGitAdapter(ctrl), NewMockDirResolver(ctrl)
	live, cfg, execution := NewMockLiveNotifier(ctrl), NewMockCatalogConfig(ctrl), NewMockExecutionReleaser(ctrl)
	options := Options{
		StorageRoot:  "/storage",
		Now:          func() time.Time { return time.UnixMilli(90) },
		OperationTTL: 0,
	}
	terminals := NewMockTerminalReleaser(ctrl)
	trees := NewMockLiveWorktrees(ctrl)
	return workspaceMocks{
		trees: trees,
		svc: New(
			options,
			repo,
			git,
			dirs,
			NewMockOperationOutputs(ctrl),
			cfg,
			execution,
			live,
			nil,
			terminals,
			trees,
		),
		repo:      repo,
		git:       git,
		dirs:      dirs,
		live:      live,
		cfg:       cfg,
		execution: execution,
		terminals: terminals,
	}
}

// projectFixture describes the canonical identity returned by Git inspection.
func projectFixture() workspace.Project {
	return workspace.Project{
		MemoryExcluded: false,
		Key:            projectid.Key("/repo/.git", "/repo"),
		Name:           "repo",
		RootPath:       "/repo",
		GitCommonDir:   mo.Some("/repo/.git"),
		Explicit:       false,
		DisplayName:    mo.None[string](),
		SetupScript:    mo.None[string](),
		CreatedAtMs:    90,
		UpdatedAtMs:    90,
	}
}

// TestInspectAndAddProject uses one canonical resolution without registering during inspection.
func TestInspectAndAddProject(t *testing.T) {
	t.Parallel()
	// Arrange a path in a linked checkout whose project was never registered.
	ctx := t.Context()
	m := mockWorkspace(t)
	p := projectFixture()
	m.dirs.EXPECT().ResolveWorkingDirectory("/linked/sub").Return("/linked/sub", nil).Times(2)
	m.dirs.EXPECT().ResolveGitCommonDir(ctx, "/linked/sub").Return(p.GitCommonDir, nil).Times(2)
	m.git.EXPECT().ResolveMainCheckout(ctx, "/linked/sub").Return(MainCheckoutInfo{
		RootPath:     p.RootPath,
		GitCommonDir: p.GitCommonDir.OrEmpty(),
		Name:         p.Name,
	}, nil).Times(2)
	m.repo.EXPECT().GetProject(ctx, p.Key).Return(workspace.Project{}, workspace.ErrProjectNotFound)
	m.repo.EXPECT().ListProjectWorktrees(ctx, p.Key).Return(nil, nil).Times(2)
	m.repo.EXPECT().ListProjectChats(ctx, p.Key).Return(nil, nil).Times(2)

	// Act on read-only inspection; no write or notification is expected.
	inspection, err := m.svc.InspectPath(ctx, "/linked/sub")
	// Assert the path resolves to the main checkout without pinning a project.
	require.NoError(t, err)
	require.Equal(t, p, inspection.Project)
	require.False(t, inspection.Registered)

	// Arrange expectations for explicit registration.
	saved := p
	saved.Explicit = true
	m.repo.EXPECT().UpsertExplicitProject(ctx, p, []string{}, false).Return(saved, []string{}, nil)
	m.live.EXPECT().NotifyWorkspaceChanged()
	// Act and assert explicit registration uses the same canonical project identity.
	got, err := m.svc.AddProject(ctx, "/linked/sub", "", nil)
	require.NoError(t, err)
	require.Equal(t, saved, got.Project)
}

// TestBackfillReducesProjects combines archived or managed evidence by Git common directory before writing.
func TestBackfillReducesProjects(t *testing.T) {
	t.Parallel()
	// Arrange two checkout origins for a single project, with linked history first.
	ctx := t.Context()
	m := mockWorkspace(t)
	p := projectFixture()
	origins := []NavigationOrigin{
		{GitCommonDir: p.GitCommonDir.OrEmpty(), PhysicalCWD: "/old", Managed: true, InitializedAtMs: 10},
		{GitCommonDir: p.GitCommonDir.OrEmpty(), PhysicalCWD: "/live", Managed: false, InitializedAtMs: 20},
	}
	// Arrange a live linked origin that cannot recover the main root and a later main origin that can.
	m.repo.EXPECT().ListNavigationOriginsForBackfill(ctx).Return(origins, nil)
	m.dirs.EXPECT().ResolveWorkingDirectory("/old").Return("/old", nil)
	m.git.EXPECT().ResolveMainCheckout(ctx, "/old").Return(MainCheckoutInfo{}, errors.ErrUnsupported)
	m.dirs.EXPECT().ResolveWorkingDirectory("/live").Return("/live", nil)
	m.git.EXPECT().ResolveMainCheckout(ctx, "/live").Return(MainCheckoutInfo{
		RootPath:     p.RootPath,
		GitCommonDir: p.GitCommonDir.OrEmpty(),
		Name:         p.Name,
	}, nil)
	p.Explicit = true
	p.CreatedAtMs = 10
	m.repo.EXPECT().BackfillProjects(ctx, []BackfillProject{{Project: p, ResolvedMain: true}}).Return(nil)
	// Act and assert one row preserves the earliest timestamp and the managed evidence.
	require.NoError(t, m.svc.BackfillProjects(ctx))

	// Arrange the same history with the resolvable main origin first.
	m.repo.EXPECT().ListNavigationOriginsForBackfill(ctx).Return([]NavigationOrigin{origins[1], origins[0]}, nil)
	m.dirs.EXPECT().ResolveWorkingDirectory("/live").Return("/live", nil)
	m.git.EXPECT().ResolveMainCheckout(ctx, "/live").Return(MainCheckoutInfo{
		RootPath:     p.RootPath,
		GitCommonDir: p.GitCommonDir.OrEmpty(),
		Name:         p.Name,
	}, nil)
	m.repo.EXPECT().BackfillProjects(ctx, []BackfillProject{{Project: p, ResolvedMain: true}}).Return(nil)
	// Act and assert reversing the rows produces the same result.
	require.NoError(t, m.svc.BackfillProjects(ctx))
}

// TestRefFetchPreservesCachedChoices returns occupancy and original Git diagnostics on remote failure.
func TestRefFetchPreservesCachedChoices(t *testing.T) {
	t.Parallel()
	// Arrange an offline remote and a prunable checkout that Git still reports as occupied.
	ctx := t.Context()
	m := mockWorkspace(t)
	p := projectFixture()
	cause := errors.New("remote refused connection\ncomplete original stderr")
	m.repo.EXPECT().GetProject(ctx, p.Key).Return(p, nil)
	refs := RawGitRefs{
		Remotes:       []string{"origin"},
		DefaultRemote: mo.Some("origin"),
		DefaultBranch: mo.None[string](),
		DefaultRef:    mo.None[string](),
		PickerDefault: mo.None[string](),
		Local:         nil,
		Remote:        nil,
		Worktrees: []workspace.LinkedWorktreeEntry{
			{
				Path: "/stale", HeadOID: mo.None[string](), Branch: mo.Some("topic"), Detached: false, Bare: false,
				Prunable: true, Locked: false, IsMain: false,
			},
		},
	}
	m.git.EXPECT().ListRefs(ctx, p.RootPath).Return(refs, nil)
	m.repo.EXPECT().ListProjectWorktrees(ctx, p.Key).Return(nil, nil)
	m.git.EXPECT().
		InspectCheckout(ctx, p.RootPath).
		Return(checkoutFixture(p, p.RootPath, false, false), nil)
	m.git.EXPECT().FetchRemote(gomock.Any(), p.RootPath, "origin").Return(cause)

	// Act by refreshing the default remote.
	_, err := m.svc.FetchProjectRefs(ctx, p.Key, mo.None[string]())
	// Assert the advertised occupancy remains selectable for recovery and the cause is untruncated.
	var fetchErr *web.GitFetchError
	require.ErrorAs(t, err, &fetchErr)
	require.ErrorIs(t, err, cause)
	require.Equal(t, cause.Error(), fetchErr.Error())
	require.True(t, fetchErr.Cached.Occupancy["topic"].Prunable)
}

// TestFetchCoalescesSameRemote executes only one fetch for simultaneous requests to one remote.
func TestFetchCoalescesSameRemote(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange one blocked Git fetch.
		ctx := t.Context()
		m := mockWorkspace(t)
		started, unblock := make(chan struct{}), make(chan struct{}, 1)
		defer close(unblock)
		m.git.EXPECT().
			FetchRemote(gomock.Any(), "/repo", "origin").
			DoAndReturn(func(fetchCtx context.Context, _, _ string) error {
				close(started)
				select {
				case <-unblock:
					return nil
				case <-fetchCtx.Done():
					return fetchCtx.Err()
				}
			})
		results := make(chan error, 2)

		// Act with overlapping requests, then cancel the caller that started Git.
		leader, cancel := context.WithCancel(ctx)
		defer cancel()
		go func() { results <- m.svc.fetchRemote(leader, "/repo", "origin") }()
		<-started
		go func() { results <- m.svc.fetchRemote(ctx, "/repo", "origin") }()
		synctest.Wait()
		cancel()
		synctest.Wait()

		// Assert only the canceled waiter has returned before the single fetch completes.
		require.Len(t, results, 1)
		require.ErrorIs(t, <-results, context.Canceled)
		unblock <- struct{}{}
		require.NoError(t, <-results)
	})
}

// TestSharedFetchFollowerCancellation lets a follower stop waiting without interrupting the shared Git process.
func TestSharedFetchFollowerCancellation(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange an active shared fetch that exits only when the daemon shuts down.
		ctx := t.Context()
		m := mockWorkspace(t)
		started := make(chan struct{})
		m.git.EXPECT().FetchRemote(gomock.Any(), "/repo", "origin").
			DoAndReturn(func(fetchCtx context.Context, _, _ string) error {
				close(started)
				<-fetchCtx.Done()
				return fetchCtx.Err()
			})
		leader, follower := make(chan error, 1), make(chan error, 1)
		followerCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		defer m.svc.BeginShutdown()
		go func() { leader <- m.svc.fetchRemote(ctx, "/repo", "origin") }()
		<-started
		go func() { follower <- m.svc.fetchRemote(followerCtx, "/repo", "origin") }()
		synctest.Wait()

		// Act by canceling the follower, then assert the leader remains pending.
		cancel()
		synctest.Wait()
		require.Empty(t, leader)
		require.Len(t, follower, 1)
		require.ErrorIs(t, <-follower, context.Canceled)

		// Act by shutting down the daemon, then assert it cancels the shared Git command.
		require.NoError(t, m.svc.Close(ctx))
		require.ErrorIs(t, <-leader, context.Canceled)
		require.ErrorIs(t, m.svc.fetchRemote(ctx, "/repo", "origin"), workspace.ErrDaemonShuttingDown)
	})
}

// TestShutdownWaitsForDetachedRemoval rejects new admission while waiting for admitted teardown.
func TestShutdownWaitsForDetachedRemoval(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange a removal already admitted into irreversible teardown.
		m := mockWorkspace(t)
		require.NoError(t, m.svc.admitTeardown())
		completed := make(chan error, 1)

		// Act by starting daemon shutdown with that removal still in flight.
		go func() { completed <- m.svc.Close(t.Context()) }()
		synctest.Wait()
		// Assert shutdown blocks while the admitted teardown is outstanding.
		require.Empty(t, completed)
		require.ErrorIs(t, m.svc.admitTeardown(), workspace.ErrDaemonShuttingDown)
		caller, cancel := context.WithCancel(t.Context())
		cancel()
		require.ErrorIs(t, m.svc.Close(caller), context.Canceled)

		// Act by settling the tracked teardown and assert shutdown returns.
		m.svc.wg.Done()
		require.NoError(t, <-completed)
	})
}
