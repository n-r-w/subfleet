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
	for _, path := range []string{"/scratch/x", "/guard", "/private", "/other"} {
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
	// Act on lightweight discovery.
	rows, err := m.svc.ListTaskLiveWorktrees(ctx, anchor)
	// Assert siblings cannot hide a valid checkout.
	require.NoError(t, err)
	require.Equal(t, []workbench.LiveWorktree{{PhysicalPath: "/other", Info: info}}, rows)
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
	entries[3].Branch = mo.Some("changed")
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
	// Act and assert registered main takes precedence and remains selectable.
	anchor, err := m.svc.ResolveTaskAnchor(ctx, origins)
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
	// Act and assert the live member must still belong to the recorded repository.
	source := NewMockReviewOrigins(gomock.NewController(t))
	m.svc.origins = source
	source.EXPECT().
		ReviewDirectories(ctx, "task").
		Return([]ReviewOrigin{ReviewOrigin(launch), ReviewOrigin(stale), ReviewOrigin(member)}, nil)
	var owner liveworkspace.ReviewOwner
	owner.TaskID = "task"
	root, watchErr := m.svc.ResolveWorktreeInventoryRoot(ctx, owner)
	require.NoError(t, watchErr)
	require.Equal(t, "/linked", root)
	// Act after the surviving checkout changes repository.
	_, err = m.svc.ResolveTaskAnchor(ctx, origins)
	// Assert a foreign repository cannot anchor the task.
	require.ErrorIs(t, err, review.ErrMissingDirectory)
	// Act with only the stale member.
	_, err = m.svc.ResolveTaskAnchor(ctx, []workbench.ReviewOrigin{launch, stale})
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
	rows, err := m.svc.ListTaskLiveWorktrees(ctx, anchor)
	require.NoError(t, err)
	require.Empty(t, rows)
	// Arrange lifecycle storage and inventory failures.
	failure := errors.New("guard unavailable")
	m.repo.EXPECT().CheckoutGuarded(ctx, entry.Path).Return(false, failure)
	m.git.EXPECT().ListLinkedWorktrees(ctx, anchor.Root).Return(nil, review.ErrGitUnavailable)
	// Act and assert infrastructure failures remain visible.
	_, err = m.svc.ListTaskLiveWorktrees(ctx, anchor)
	require.ErrorIs(t, err, failure)
	_, err = m.svc.ListTaskLiveWorktrees(ctx, anchor)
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

	// Act and assert: both watch projections verify the live selector independently of main.
	var owner liveworkspace.ReviewOwner
	owner.ProjectKey, owner.WorktreePath = target.ProjectKey, target.WorktreePath
	for _, resolve := range []func(context.Context, liveworkspace.ReviewOwner) (string, error){
		m.svc.ResolveReviewWatch, m.svc.ResolveCheckoutIdentityDir,
	} {
		m.dirs.EXPECT().ResolveWorkingDirectory(tree.Path).Return(tree.Path, nil).Times(2)
		m.repo.EXPECT().CheckoutGuarded(ctx, tree.Path).Return(false, nil)
		m.git.EXPECT().ListLinkedWorktrees(ctx, p.RootPath).Return([]workspace.LinkedWorktreeEntry{entry}, nil)
		m.git.EXPECT().InspectCheckout(ctx, tree.Path).Return(info, nil)
		m.roots.EXPECT().Worktree(ctx, tree.Path).Return(tree.Path, nil)
		watched, watchErr := resolve(ctx, owner)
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
