//go:build !integration

package workspace

import (
	"context"
	"errors"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// TestRemovalRejectsUnsafeRegistryPath releases reversible admission without checking or changing Git.
func TestRemovalRejectsUnsafeRegistryPath(t *testing.T) {
	t.Parallel()
	// Arrange a registry path outside the configured canonical storage directory.
	ctx := t.Context()
	m := mockWorkspace(t)
	p := projectFixture()
	w := treeFixture(p)
	w.Path = "/foreign/checkout"
	approval := RemovalAdmission{
		Project:    p,
		Worktree:   w,
		NeedsDrain: false,
	}
	m.repo.EXPECT().AdmitWorktreeRemoval(ctx, p.Key, w.ID).Return(approval, nil)
	m.repo.EXPECT().ReleaseWorktreeRemovalGuard(context.WithoutCancel(ctx), w.ID).Return(nil)
	request := RemoveRequest{
		ProjectKey:              p.Key,
		WorktreeID:              w.ID,
		ForceDiscardUncommitted: true,
		DeleteBranchName:        "",
		ExpectedBranchOID:       "",
	}

	// Act and assert even explicit dirty discard cannot exempt the canonical storage boundary.
	_, err := m.svc.RemoveManagedWorktree(ctx, request)
	require.ErrorIs(t, err, workspace.ErrWorktreeOutsideStorageRoot)
}

// TestRemovalStopsBeforeGitAfterAdmissionFailures preserves failure boundaries between each removal phase.
func TestRemovalStopsBeforeGitAfterAdmissionFailures(t *testing.T) {
	t.Parallel()
	// Arrange a guarded checkout; failures at each admission boundary must prevent later side effects.
	ctx := t.Context()
	m := mockWorkspace(t)
	p := projectFixture()
	w := treeFixture(p)
	admission := RemovalAdmission{
		Project:    p,
		Worktree:   w,
		NeedsDrain: true,
	}
	evidence := removalEvidence{
		Entry:  mo.Some(workspace.LinkedWorktreeEntry{}),
		Exists: true,
		Branch: "topic",
		Dirty:  false,
	}
	r := RemoveRequest{
		ProjectKey:              p.Key,
		WorktreeID:              w.ID,
		ForceDiscardUncommitted: false,
		DeleteBranchName:        "",
		ExpectedBranchOID:       "",
	}
	m.repo.EXPECT().AdmitWorktreeRemoval(ctx, p.Key, w.ID).Return(RemovalAdmission{}, workspace.ErrWorktreeBusy)

	// Act and assert failed Phase 1 never enters preflight.
	_, err := m.svc.RemoveManagedWorktree(ctx, r)
	require.ErrorIs(t, err, workspace.ErrWorktreeBusy)

	// Act on Phase 3 with a new writer conflict, and assert no handle or disk mutation follows.
	m.repo.EXPECT().AdmitCheckoutDrain(ctx, w.ID, w.Path).Return(CheckoutDrain{}, workspace.ErrWorktreeBusy)
	_, err = m.svc.teardownCheckout(ctx, admission, evidence)
	require.ErrorIs(t, err, workspace.ErrWorktreeBusy)

	// Act on Phase 3 with a failed close and assert no checkout removal can follow the failure.
	cause := errors.New("fixture handle could not close")
	targets := CheckoutDrain{
		TaskIDs:  []string{"idle"},
		Sessions: nil,
	}
	m.repo.EXPECT().AdmitCheckoutDrain(ctx, w.ID, w.Path).Return(targets, nil)
	m.execution.EXPECT().ReleaseCheckout(ctx, targets).Return(cause)
	_, err = m.svc.teardownCheckout(ctx, admission, evidence)
	require.ErrorIs(t, err, cause)

	// Act and assert PTY drain failure stops removal even when there are no active chats.
	admission.NeedsDrain = false
	m.repo.EXPECT().VerifyCheckoutIdle(ctx, w.ID, w.Path).Return(nil)
	terminalFailure := errors.New("fixture terminal did not stop")
	m.terminals.EXPECT().CloseDirectoryTree(ctx, w.Path).Return(terminalFailure)
	_, err = m.svc.teardownCheckout(ctx, admission, evidence)
	require.ErrorIs(t, err, terminalFailure)

	// Act on a now-idle checkout but fail the Git teardown. Assert SQLite does not finalize it.
	admission.NeedsDrain = false
	m.repo.EXPECT().VerifyCheckoutIdle(ctx, w.ID, w.Path).Return(nil)
	m.terminals.EXPECT().CloseDirectoryTree(ctx, w.Path).Return(nil)
	m.git.EXPECT().RemoveWorktree(ctx, p.RootPath, w.Path, false).Return(cause)
	_, err = m.svc.teardownCheckout(ctx, admission, evidence)
	require.ErrorIs(t, err, cause)
}

// TestCheckoutPathGuardRejectsNestedInventories protects stale Git and registered paths even when outside Git status.
func TestCheckoutPathGuardRejectsNestedInventories(t *testing.T) {
	t.Parallel()
	// Arrange a registered real nested checkout and a sibling path with a common string prefix.
	const target, sibling, nested = "/storage/wt", "/storage/wt-2", "/storage/wt/ignored/child"
	// Act and assert a sibling prefix never triggers the actual nested condition.
	require.NoError(t, checkNestedPaths(target, nil, []string{sibling}))
	err := checkNestedPaths(target, nil, []string{sibling, nested})
	var conflict *workspace.NestedCheckoutError
	require.ErrorAs(t, err, &conflict)
	require.Equal(t, nested, conflict.Path)

	// Act and assert the Git inventory independently protects an unregistered nested checkout.
	entry := workspace.LinkedWorktreeEntry{
		Path:     nested,
		HeadOID:  mo.None[string](),
		Branch:   mo.None[string](),
		Detached: true,
		Bare:     false,
		Prunable: true,
		Locked:   false,
		IsMain:   false,
	}
	require.ErrorIs(
		t,
		checkNestedPaths(target, []workspace.LinkedWorktreeEntry{entry}, nil),
		workspace.ErrWorktreeContainsNestedCheckout,
	)
}

// TestPostCommitBranchPolicyDoesNotCASWhenUnavailable preserves refs when their new occupancy cannot be disproved.
func TestPostCommitBranchPolicyDoesNotCASWhenUnavailable(t *testing.T) {
	t.Parallel()
	// Arrange a newly occupied branch and an alternative lookup failure after committed worktree removal.
	ctx := t.Context()
	m := mockWorkspace(t)
	p := projectFixture()
	r := RemoveRequest{
		ProjectKey:              p.Key,
		WorktreeID:              "wt_test",
		ForceDiscardUncommitted: false,
		DeleteBranchName:        "topic",
		ExpectedBranchOID:       "validated",
	}
	m.git.EXPECT().InspectCheckout(ctx, p.RootPath).
		Return(checkoutFixture(p, p.RootPath, false, false), nil).Times(2)
	lookupErr := errors.New("fixture Git inventory not readable")
	m.git.EXPECT().BranchAvailability(ctx, p.GitCommonDir.OrEmpty(), r.DeleteBranchName).
		Return(workspace.BranchAvailability{}, lookupErr)
	m.git.EXPECT().BranchAvailability(ctx, p.GitCommonDir.OrEmpty(), r.DeleteBranchName).
		Return(workspace.BranchAvailability{
			Exists:   true,
			Occupied: true,
		}, nil)

	// Act and assert no CAS is attempted without proof that the ref is unoccupied.
	require.ErrorIs(t, m.svc.deleteRemovedBranch(ctx, p, r), lookupErr)
	require.ErrorIs(t, m.svc.deleteRemovedBranch(ctx, p, r), workspace.ErrWorktreeBranchProtected)
}
