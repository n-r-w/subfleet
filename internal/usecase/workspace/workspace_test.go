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

	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
)

// workspaceMocks groups generated ports used by unit tests without touching the host filesystem.
type workspaceMocks struct {
	svc       *Service
	repo      *MockRepository
	git       *MockGitAdapter
	dirs      *MockDirResolver
	live      *MockLiveNotifier
	cfg       *MockCatalogConfig
	execution *MockExecutionReleaser
}

// mockWorkspace provides a workspace service and its mock collaborators.
func mockWorkspace(t *testing.T) workspaceMocks {
	t.Helper()
	ctrl := gomock.NewController(t)
	repo, git, dirs := NewMockRepository(ctrl), NewMockGitAdapter(ctrl), NewMockDirResolver(ctrl)
	live, cfg, execution := NewMockLiveNotifier(ctrl), NewMockCatalogConfig(ctrl), NewMockExecutionReleaser(ctrl)
	options := Options{
		StorageRoot:          "/storage",
		TempOpsDir:           "/ops",
		AgentScratchPatterns: []string{"/agent-scratch/"},
		Now:                  func() time.Time { return time.UnixMilli(90) },
		OperationTTL:         0,
	}
	return workspaceMocks{
		svc:       New(options, repo, git, dirs, cfg, execution, live),
		repo:      repo,
		git:       git,
		dirs:      dirs,
		live:      live,
		cfg:       cfg,
		execution: execution,
	}
}

// projectFixture describes the canonical identity returned by Git inspection.
func projectFixture() workspace.Project {
	return workspace.Project{
		Key:          projectid.Key("/repo/.git", "/repo"),
		Name:         "repo",
		RootPath:     "/repo",
		GitCommonDir: mo.Some("/repo/.git"),
		Explicit:     false,
		SetupScript:  mo.None[string](),
		CreatedAtMs:  90,
		UpdatedAtMs:  90,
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
	m.repo.EXPECT().ListProjectWorktrees(ctx, p.Key).Return(nil, nil)
	m.dirs.EXPECT().FilterExistingDirectories(ctx, nil).Return(nil)
	m.repo.EXPECT().ListProjectChats(ctx, p.Key).Return(nil, nil)

	// Act on read-only inspection; no write or notification is expected.
	inspection, err := m.svc.InspectPath(ctx, "/linked/sub")
	// Assert the path resolves to the main checkout without pinning a project.
	require.NoError(t, err)
	require.Equal(t, p, inspection.Project)
	require.False(t, inspection.Registered)

	// Arrange expectations for explicit registration.
	saved := p
	saved.Explicit = true
	m.repo.EXPECT().UpsertExplicitProject(ctx, p).Return(saved, nil)
	m.live.EXPECT().NotifyWorkspaceChanged()
	// Act and assert explicit registration uses the same canonical project identity.
	got, err := m.svc.AddProject(ctx, "/linked/sub")
	require.NoError(t, err)
	require.Equal(t, saved, got)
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
	m.git.EXPECT().FetchRemote(ctx, p.RootPath, "origin").Return(cause)

	// Act by refreshing the default remote.
	cached, err := m.svc.FetchProjectGitRefs(ctx, p.Key, mo.None[string]())
	// Assert the advertised occupancy remains selectable for recovery and the cause is untruncated.
	var fetchErr *GitFetchError
	require.ErrorAs(t, err, &fetchErr)
	require.ErrorIs(t, err, cause)
	require.Equal(t, cause.Error(), fetchErr.Error())
	require.True(t, cached.Occupancy["topic"].Prunable)
	require.Equal(t, cached, fetchErr.CachedRefs)
}

// TestFetchCoalescesSameRemote executes only one fetch for simultaneous requests to one remote.
func TestFetchCoalescesSameRemote(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		// Arrange one blocked Git fetch.
		ctx := t.Context()
		m := mockWorkspace(t)
		started, unblock := make(chan struct{}), make(chan struct{})
		m.git.EXPECT().FetchRemote(ctx, "/repo", "origin").DoAndReturn(func(context.Context, string, string) error {
			close(started)
			<-unblock
			return nil
		})
		results := make(chan error, 2)

		// Act with overlapping requests for the same key.
		go func() { results <- m.svc.fetchRemote(ctx, "/repo", "origin") }()
		<-started
		go func() { results <- m.svc.fetchRemote(ctx, "/repo", "origin") }()
		synctest.Wait()
		close(unblock)
		// Assert both callers get the shared result; the mock allows exactly one fetch.
		require.NoError(t, <-results)
		require.NoError(t, <-results)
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
