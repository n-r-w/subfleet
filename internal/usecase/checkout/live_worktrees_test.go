//go:build !integration

package checkout

import (
	"context"
	"errors"
	"io/fs"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/review"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/usecase/liveworkspace"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
)

// TestRosterRootObservation shares the launch lookup between display and inventory.
func TestRosterRootObservation(t *testing.T) {
	t.Parallel()
	// Arrange a linked launch with no other eligible checkouts. Each Git expectation permits one call.
	m, p := mockCheckout(t), projectFixture()
	source := NewMockReviewOrigins(gomock.NewController(t))
	m.svc.origins = source
	reviewer := workbench.NewReviewer(nil, nil, m.svc, nil, mo.None[string]())
	info := checkoutFixture(p, "/linked", true, false)
	source.EXPECT().ReviewDirectories(gomock.Any(), "task").Return([]ReviewOrigin{
		{
			PhysicalCWD:     info.Root,
			GitCommonDir:    p.GitCommonDir,
			SessionID:       mo.None[string](),
			InitialGitError: mo.None[string](),
		},
	}, nil)
	m.roots.EXPECT().Worktree(gomock.Any(), info.Root).Return(info.Root, nil)
	m.git.EXPECT().InspectCheckout(gomock.Any(), info.Root).Return(info, nil)
	m.git.EXPECT().ListLinkedWorktrees(gomock.Any(), info.Root).Return([]workspace.LinkedWorktreeEntry{
		{
			Path:     info.Root,
			Branch:   info.Branch,
			HeadOID:  info.HeadOID,
			Detached: false,
			Bare:     false,
			IsMain:   false,
			Prunable: false,
			Locked:   false,
		},
	}, nil)
	m.dirs.EXPECT().ResolveWorkingDirectory(info.Root).Return(info.Root, nil).AnyTimes()
	// Act on one navigation request.
	roster, err := reviewer.Checkouts(t.Context(), "task")
	// Assert the sole row uses the observed branch.
	require.NoError(t, err)
	require.Len(t, roster.Workspaces, 1)
	require.Equal(t, info.Branch, roster.Workspaces[0].Branch)
}

// TestLiveWorktrees isolates inaccessible siblings and rejects mutation of redirected checkouts.
func TestLiveWorktrees(t *testing.T) {
	t.Parallel()
	// Arrange inventory containing scratch, guarded, inaccessible and live paths.
	ctx, m, p := t.Context(), mockCheckout(t), projectFixture()
	anchor := workbench.TaskRepoAnchor{
		Root:         p.RootPath,
		GitCommonDir: p.GitCommonDir.OrEmpty(),
		AllowMain:    false,
	}
	var entries []workspace.LinkedWorktreeEntry
	for _, path := range []string{"/scratch/x", "/guard", "/private", "/detached", "/other", "/z"} {
		entries = append(entries, workspace.LinkedWorktreeEntry{
			Path:     path,
			Branch:   mo.Some("topic"),
			HeadOID:  mo.None[string](),
			Detached: false,
			Bare:     false,
			IsMain:   false,
			Prunable: false,
			Locked:   true,
		})
	}
	m.git.EXPECT().ListLinkedWorktrees(ctx, p.RootPath).Return(entries, nil).AnyTimes()
	m.dirs.EXPECT().ResolveWorkingDirectory("/guard").Return("/guard", nil).AnyTimes()
	m.dirs.EXPECT().ResolveWorkingDirectory("/private").Return("", workspace.ErrWorkingDirectoryProtected).AnyTimes()
	m.dirs.EXPECT().ResolveWorkingDirectory("/other").Return("/other", nil).AnyTimes()
	m.repo.EXPECT().CheckoutGuarded(ctx, "/guard").Return(true, nil).AnyTimes()
	m.repo.EXPECT().CheckoutGuarded(ctx, "/other").Return(false, nil).AnyTimes()
	info := checkoutFixture(p, "/other", true, false)
	m.git.EXPECT().InspectCheckout(ctx, "/other").Return(info, nil).AnyTimes()
	alpha, detached := info, info
	alpha.Root, alpha.Branch = "/z", mo.Some("alpha")
	detached.Root, detached.Branch, detached.Detached = "/detached", mo.None[string](), true
	for _, row := range []workspace.CheckoutInfo{alpha, detached} {
		m.dirs.EXPECT().ResolveWorkingDirectory(row.Root).Return(row.Root, nil).AnyTimes()
		m.repo.EXPECT().CheckoutGuarded(ctx, row.Root).Return(false, nil).AnyTimes()
		m.git.EXPECT().InspectCheckout(ctx, row.Root).Return(row, nil).AnyTimes()
	}
	// Act on lightweight discovery.
	rows, err := m.svc.ListTaskLiveWorktrees(ctx, anchor, mo.None[string]())
	// Assert only accessible rows remain, ordered by branch before detached HEAD.
	require.NoError(t, err)
	require.Equal(
		t,
		[]workbench.LiveWorktree{
			{PhysicalPath: alpha.Root, Info: alpha},
			{PhysicalPath: "/other", Info: info},
			{PhysicalPath: detached.Root, Info: detached},
		},
		rows,
	)
	// Arrange direct selection of the same checkout after a redirect.
	m.repo.EXPECT().GetProject(ctx, p.Key).Return(p, nil).AnyTimes()
	m.dirs.EXPECT().ResolveWorkingDirectory(p.RootPath).Return(p.RootPath, nil).AnyTimes()
	m.git.EXPECT().InspectCheckout(ctx, p.RootPath).Return(checkoutFixture(p, p.RootPath, false, false), nil).AnyTimes()
	m.roots.EXPECT().Worktree(ctx, p.RootPath).Return(p.RootPath, nil).AnyTimes()
	m.roots.EXPECT().Worktree(ctx, "/other").Return("/redirect", nil)
	// Act and assert top-level equality and lifecycle exclusions are unconditional.
	_, err = m.svc.VerifyProjectWorktreePath(ctx, p.Key, "/other")
	require.ErrorIs(t, err, workspace.ErrStaleCheckout)
	_, err = m.svc.ResolveProjectCheckoutDirectory(ctx, p.Key, mo.None[string](), mo.Some("/guard"))
	require.ErrorIs(t, err, workspace.ErrStaleCheckout)
	// Arrange an alias and a changed import branch.
	m.dirs.EXPECT().ResolveWorkingDirectory("/alias").Return("/other", nil)
	entries[4].Branch = mo.Some("changed")
	// Act and assert a canonical path is required and stale branch observations cannot authorize import.
	_, err = m.svc.VerifyProjectWorktreePath(ctx, p.Key, "/alias")
	require.ErrorIs(t, err, workspace.ErrStaleCheckout)
	_, err = m.svc.VerifyImportCandidate(ctx, p.RootPath, anchor.GitCommonDir, "/other")
	require.ErrorIs(t, err, workspace.ErrImportNotEligible)
	// Arrange a path-based review with a stale pin.
	m.roots.EXPECT().Worktree(ctx, "/other").Return("/other", nil)
	// Act and assert the live path is not a substitute for the caller's expected root.
	_, err = m.svc.ResolveReviewRoot(ctx, workbench.ReviewSelection{
		TaskID:       "",
		SessionID:    mo.None[string](),
		ProjectKey:   mo.Some(p.Key),
		WorktreeID:   mo.None[string](),
		WorktreePath: mo.Some("/other"),
	}, mo.Some("/old"))
	require.ErrorIs(t, err, review.ErrStale)
}

// TestMissingTaskFallback selects a registered main or the first surviving member with the recorded identity.
func TestMissingTaskFallback(t *testing.T) {
	t.Parallel()
	// Arrange a missing linked chat and a still-registered repository.
	ctx, m, p := t.Context(), mockCheckout(t), projectFixture()
	launch := workbench.ReviewOrigin{
		PhysicalCWD:     "/gone",
		GitCommonDir:    p.GitCommonDir,
		SessionID:       mo.None[string](),
		InitialGitError: mo.None[string](),
	}
	member := launch
	member.PhysicalCWD = "/linked/src"
	member.SessionID = mo.Some("member")
	origins := []workbench.ReviewOrigin{launch, member}
	m.roots.EXPECT().Worktree(ctx, launch.PhysicalCWD).Return("", review.ErrMissingDirectory).Times(4)
	m.repo.EXPECT().GetProject(ctx, p.Key).Return(p, nil)
	m.dirs.EXPECT().ResolveWorkingDirectory(p.RootPath).Return(p.RootPath, nil)
	m.git.EXPECT().InspectCheckout(ctx, p.RootPath).Return(checkoutFixture(p, p.RootPath, false, false), nil)
	m.roots.EXPECT().Worktree(ctx, p.RootPath).Return(p.RootPath, nil)
	// Act on the missing launch with a verified main fallback.
	anchor, observed, err := m.svc.ResolveTaskAnchor(ctx, origins)
	// Assert the selectable fallback does not replace the missing launch.
	require.ErrorIs(t, observed.Err, review.ErrMissingDirectory)
	require.Empty(t, observed.Root)
	require.NoError(t, err)
	require.Equal(t, p.RootPath, anchor.Root)
	require.True(t, anchor.AllowMain)
	// Arrange a stale earlier member after registration is lost.
	stale := member
	stale.PhysicalCWD = "/stale"
	stale.SessionID = mo.Some("stale")
	m.roots.EXPECT().Worktree(ctx, stale.PhysicalCWD).Return("", review.ErrStale).Times(2)
	m.repo.EXPECT().GetProject(ctx, p.Key).Return(workspace.Project{}, workspace.ErrProjectNotFound).Times(3)
	m.roots.EXPECT().Worktree(ctx, member.PhysicalCWD).Return("/linked", nil).Times(2)
	info := checkoutFixture(p, "/linked", true, false)
	m.git.EXPECT().InspectCheckout(ctx, "/linked").Return(info, nil)
	info.GitCommonDir = mo.Some("/foreign/.git")
	m.git.EXPECT().InspectCheckout(ctx, "/linked").Return(info, nil)
	// Arrange the same snapshot for inventory monitoring.
	source := NewMockReviewOrigins(gomock.NewController(t))
	m.svc.origins = source
	source.EXPECT().
		ReviewDirectories(ctx, "task").
		Return([]ReviewOrigin{ReviewOrigin(launch), ReviewOrigin(stale), ReviewOrigin(member)}, nil)
	owner := liveworkspace.ReviewOwner{
		TaskID:       "task",
		SessionID:    mo.None[string](),
		ProjectKey:   mo.None[string](),
		WorktreeID:   mo.None[string](),
		WorktreePath: mo.None[string](),
	}
	// Act by resolving the watch anchor.
	root, watchErr := m.svc.ResolveWorktreeInventoryRoot(ctx, owner)
	// Assert the surviving member anchors the watch.
	require.NoError(t, watchErr)
	require.Equal(t, "/linked", root)
	// Act after the surviving checkout changes repository.
	_, _, err = m.svc.ResolveTaskAnchor(ctx, origins)
	// Assert a foreign repository cannot anchor the task.
	require.ErrorIs(t, err, review.ErrMissingDirectory)
	// Act with only the stale member.
	_, _, err = m.svc.ResolveTaskAnchor(ctx, []workbench.ReviewOrigin{launch, stale})
	// Assert the stale diagnostic survives.
	require.ErrorIs(t, err, review.ErrStale)
}

// TestLiveInventoryFailures distinguishes broken siblings from unavailable inventory and guard state.
func TestLiveInventoryFailures(t *testing.T) {
	t.Parallel()
	// Arrange one separate metadata directory and a foreign linked sibling.
	ctx, m, p := t.Context(), mockCheckout(t), projectFixture()
	anchor := workbench.TaskRepoAnchor{
		Root:         "/linked",
		GitCommonDir: p.GitCommonDir.OrEmpty(),
		AllowMain:    true,
	}
	entry := workspace.LinkedWorktreeEntry{
		Path:     "/other",
		IsMain:   false,
		Branch:   mo.Some("other"),
		HeadOID:  mo.None[string](),
		Bare:     false,
		Detached: false,
		Locked:   false,
		Prunable: false,
	}
	metadata := entry
	metadata.Path, metadata.IsMain = anchor.GitCommonDir, true
	entries := []workspace.LinkedWorktreeEntry{metadata, entry}
	m.git.EXPECT().ListLinkedWorktrees(ctx, anchor.Root).Return(entries, nil).Times(2)
	m.dirs.EXPECT().ResolveWorkingDirectory(entry.Path).Return(entry.Path, nil).Times(2)
	m.repo.EXPECT().CheckoutGuarded(ctx, entry.Path).Return(false, nil)
	info := checkoutFixture(p, entry.Path, true, false)
	info.GitCommonDir = mo.Some("/other/.git")
	m.git.EXPECT().InspectCheckout(ctx, entry.Path).Return(info, nil)
	// Act and assert invalid entries cannot supply an alternate.
	rows, err := m.svc.ListTaskLiveWorktrees(ctx, anchor, mo.None[string]())
	require.NoError(t, err)
	require.Empty(t, rows)
	// Arrange lifecycle storage and inventory failures.
	failure := errors.New("guard unavailable")
	m.repo.EXPECT().CheckoutGuarded(ctx, entry.Path).Return(false, failure)
	m.git.EXPECT().ListLinkedWorktrees(ctx, anchor.Root).Return(nil, review.ErrGitUnavailable)
	// Act and assert infrastructure failures remain visible.
	_, err = m.svc.ListTaskLiveWorktrees(ctx, anchor, mo.None[string]())
	require.ErrorIs(t, err, failure)
	_, err = m.svc.ListTaskLiveWorktrees(ctx, anchor, mo.None[string]())
	require.ErrorIs(t, err, review.ErrGitUnavailable)
}

// TestReviewPathBinding resolves the managed base from verified path evidence and preserves path errors.
func TestReviewPathBinding(t *testing.T) {
	t.Parallel()
	// Arrange a registered main and ready managed worktree selected without its registry ID.
	ctx, m, p := t.Context(), mockCheckout(t), projectFixture()
	tree := treeFixture(p)
	target := workbench.ReviewSelection{
		TaskID:       "",
		SessionID:    mo.None[string](),
		ProjectKey:   mo.Some(p.Key),
		WorktreeID:   mo.None[string](),
		WorktreePath: mo.Some(tree.Path),
	}
	m.repo.EXPECT().GetProject(ctx, p.Key).Return(p, nil).AnyTimes()
	m.dirs.EXPECT().ResolveWorkingDirectory(p.RootPath).Return(p.RootPath, nil).AnyTimes()
	m.git.EXPECT().InspectCheckout(ctx, p.RootPath).Return(checkoutFixture(p, p.RootPath, false, false), nil).AnyTimes()
	m.roots.EXPECT().Worktree(ctx, p.RootPath).Return(p.RootPath, nil).AnyTimes()
	m.dirs.EXPECT().ResolveWorkingDirectory(tree.Path).Return(tree.Path, nil).Times(2)
	m.repo.EXPECT().CheckoutGuarded(ctx, tree.Path).Return(false, nil)
	entry := workspace.LinkedWorktreeEntry{
		Path:     tree.Path,
		Branch:   tree.LastKnownBranch,
		HeadOID:  mo.None[string](),
		Detached: false,
		IsMain:   false,
		Bare:     false,
		Prunable: false,
		Locked:   false,
	}
	m.git.EXPECT().ListLinkedWorktrees(ctx, p.RootPath).Return([]workspace.LinkedWorktreeEntry{entry}, nil)
	info := checkoutFixture(p, tree.Path, true, false)
	m.git.EXPECT().InspectCheckout(ctx, tree.Path).Return(info, nil)
	m.roots.EXPECT().Worktree(ctx, tree.Path).Return(tree.Path, nil)
	m.repo.EXPECT().ListProjectWorktrees(ctx, p.Key).Return([]workspace.Worktree{tree}, nil)
	// Act on the pinned root.
	selected, err := m.svc.ResolveReviewRoot(ctx, target, mo.Some(tree.Path))
	// Assert a single inspection supplies both identity and base.
	require.NoError(t, err)
	require.Equal(t, mo.Some(info), selected.Checkout)
	require.Equal(t, tree.BaseRef, selected.BaseRef)

	// Arrange both watch projections for the live selector.
	owner := liveworkspace.ReviewOwner{
		TaskID:       "",
		SessionID:    mo.None[string](),
		ProjectKey:   target.ProjectKey,
		WorktreeID:   mo.None[string](),
		WorktreePath: target.WorktreePath,
	}
	for _, resolve := range []func(context.Context, liveworkspace.ReviewOwner) (string, error){
		m.svc.ResolveReviewWatch, m.svc.ResolveCheckoutIdentityDir,
	} {
		m.dirs.EXPECT().ResolveWorkingDirectory(tree.Path).Return(tree.Path, nil).Times(2)
		m.repo.EXPECT().CheckoutGuarded(ctx, tree.Path).Return(false, nil)
		m.git.EXPECT().ListLinkedWorktrees(ctx, p.RootPath).Return([]workspace.LinkedWorktreeEntry{entry}, nil)
		m.git.EXPECT().InspectCheckout(ctx, tree.Path).Return(info, nil)
		m.roots.EXPECT().Worktree(ctx, tree.Path).Return(tree.Path, nil)
		// Act by resolving the watch.
		watched, watchErr := resolve(ctx, owner)
		// Assert the linked checkout is watched independently of main.
		require.NoError(t, watchErr)
		require.Equal(t, tree.Path, watched)
	}
	// Arrange a host denial and then a missing directory on subsequent requests.
	m.dirs.EXPECT().ResolveWorkingDirectory(tree.Path).Return("", workspace.ErrWorkingDirectoryProtected)
	m.dirs.EXPECT().ResolveWorkingDirectory(tree.Path).Return("", fs.ErrNotExist)
	// Act and assert neither failure is reduced to stale inventory.
	require.ErrorIs(t, m.svc.VerifyDiffRoot(ctx, target, tree.Path), review.ErrProtected)
	require.ErrorIs(t, m.svc.VerifyDiffRoot(ctx, target, tree.Path), review.ErrMissingDirectory)
}
