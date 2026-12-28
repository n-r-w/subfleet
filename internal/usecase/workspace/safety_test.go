//go:build !integration

package workspace

import (
	"errors"
	"io/fs"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// treeFixture supplies a persisted worktree with a stable project and original path.
func treeFixture(p workspace.Project) workspace.Worktree {
	return workspace.Worktree{
		ID:                "wt_test",
		ProjectKey:        p.Key,
		Path:              "/storage/checkout",
		Ownership:         workspace.OwnershipManaged,
		BaseRef:           mo.Some("refs/heads/main"),
		LastKnownBranch:   mo.Some("topic"),
		Status:            workspace.WorktreeStatusReady,
		CreatedBranch:     mo.None[string](),
		CreatedBranchOID:  mo.None[string](),
		CleanupDiagnostic: mo.None[string](),
		CreatedAtMs:       1,
		UpdatedAtMs:       1,
		RemovedAtMs:       mo.None[int64](),
	}
}

// TestTeardownDrainFailureNeverTouchesDisk verifies the transition gate after reversible admission.
func TestTeardownDrainFailureNeverTouchesDisk(t *testing.T) {
	t.Parallel()
	// Arrange writer admission and a checkout-local target, with no permission to invoke Git in this test.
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
	targets := CheckoutDrain{
		TaskIDs:  []string{"idle"},
		Sessions: nil,
	}
	m.repo.EXPECT().AdmitCheckoutDrain(ctx, w.ID, w.Path).Return(targets, nil)
	m.execution.EXPECT().ReleaseCheckout(ctx, targets).Return(nil)
	m.repo.EXPECT().VerifyCheckoutIdle(ctx, w.ID, w.Path).Return(workspace.ErrWorktreeBusy)

	// Act and assert failed writer reverification prevents any Git removal or registry finalization.
	_, err := m.svc.teardownCheckout(ctx, admission, evidence)
	require.ErrorIs(t, err, workspace.ErrWorktreeBusy)
}

// TestTeardownReconcilesMissingUnregisteredPath handles Git-side deletion with a database-only commit.
func TestTeardownReconcilesMissingUnregisteredPath(t *testing.T) {
	t.Parallel()
	// Arrange an admitted checkout already removed from Git and disk.
	ctx := t.Context()
	m := mockWorkspace(t)
	p := projectFixture()
	w := treeFixture(p)
	admission := RemovalAdmission{
		Project:    p,
		Worktree:   w,
		NeedsDrain: false,
	}
	m.repo.EXPECT().VerifyCheckoutIdle(ctx, w.ID, w.Path).Return(nil)
	m.repo.EXPECT().FinalizeWorktreeRemoval(ctx, w.ID, "").Return([]string{"historical"}, nil)

	// Act and assert registry finalization returns historical targets without executing Git or deleting a ref.
	m.terminals.EXPECT().CloseDirectoryTree(ctx, w.Path).Return(nil)
	affected, err := m.svc.teardownCheckout(ctx, admission, removalEvidence{})
	require.NoError(t, err)
	require.Equal(t, []string{"historical"}, affected)
}

// TestImportEligibilityRechecksLiveCheckout discards scratch and registered paths before live inspection.
func TestImportEligibilityRechecksLiveCheckout(t *testing.T) {
	t.Parallel()
	// Arrange a possible external checkout and exclusions supplied by the app and registry.
	ctx := t.Context()
	m := mockWorkspace(t)
	p := projectFixture()
	e := workspace.LinkedWorktreeEntry{
		Path:     "/agent-scratch/worktree",
		Branch:   mo.Some("topic"),
		HeadOID:  mo.None[string](),
		Detached: false,
		Bare:     false,
		Prunable: false,
		Locked:   false,
		IsMain:   false,
	}

	// Act and assert app-configured scratch directories are rejected even if Git lists them.
	eligible, err := m.svc.inspectImportCandidate(ctx, p, e, nil)
	require.NoError(t, err)
	require.True(t, eligible.IsNone())

	// Act and assert registered paths are not eligible for duplicate import.
	e.Path = "/already-registered"
	eligible, err = m.svc.inspectImportCandidate(ctx, p, e, map[string]struct{}{e.Path: {}})
	require.NoError(t, err)
	require.True(t, eligible.IsNone())

	// Arrange a live candidate whose branch switches between the listing and the import check.
	e.Path = "/external"
	m.git.EXPECT().InspectCheckout(ctx, e.Path).Return(workspace.CheckoutInfo{
		Root:          e.Path,
		GitCommonDir:  p.GitCommonDir,
		Branch:        mo.Some("switched"),
		HeadOID:       mo.None[string](),
		IsLinked:      true,
		Detached:      false,
		Bare:          false,
		MissingOnDisk: false,
	}, nil)
	// Act and assert stale listing evidence cannot authorize import.
	eligible, err = m.svc.inspectImportCandidate(ctx, p, e, nil)
	require.NoError(t, err)
	require.True(t, eligible.IsNone())
}

// TestWorktreeRemovedForTask checks durable state before liveness and keeps filesystem errors visible.
func TestWorktreeRemovedForTask(t *testing.T) {
	t.Parallel()
	// Arrange a durable removal and a legacy task whose checkout has disappeared.
	ctx := t.Context()
	m := mockWorkspace(t)
	m.repo.EXPECT().TaskCheckout(ctx, "removed").Return(TaskCheckout{
		PhysicalCWD: "/removed",
		WorktreeID:  mo.None[string](),
		ProjectKey:  "",
		Removed:     true,
	}, nil)
	m.repo.EXPECT().TaskCheckout(ctx, "missing").Return(TaskCheckout{
		PhysicalCWD: "/missing",
		WorktreeID:  mo.None[string](),
		ProjectKey:  "",
		Removed:     false,
	}, nil)
	m.dirs.EXPECT().ResolveWorkingDirectory("/missing").Return("", fs.ErrNotExist)
	m.repo.EXPECT().TaskCheckout(ctx, "inaccessible").Return(TaskCheckout{
		PhysicalCWD: "/denied",
		WorktreeID:  mo.None[string](),
		ProjectKey:  "",
		Removed:     false,
	}, nil)
	m.dirs.EXPECT().ResolveWorkingDirectory("/denied").Return("", fs.ErrPermission)

	// Act and assert both kinds of confirmed removal mark history readonly.
	for _, id := range []string{"removed", "missing"} {
		removed, err := m.svc.WorktreeRemovedForTask(ctx, id)
		require.NoError(t, err)
		require.True(t, removed)
	}

	// Act and assert loss of access is surfaced, not silently reported as disk removal.
	removed, err := m.svc.WorktreeRemovedForTask(ctx, "inaccessible")
	require.ErrorIs(t, err, fs.ErrPermission)
	require.False(t, removed)
}

// TestProvisionIntentMustCommitBeforeGit prevents orphaned branch creation after a writer error.
func TestProvisionIntentMustCommitBeforeGit(t *testing.T) {
	t.Parallel()
	// Arrange a provisioning plan without fetch and fail the durable branch-intent write.
	ctx := t.Context()
	m := mockWorkspace(t)
	p := projectFixture()
	w := treeFixture(p)
	w.Status = workspace.WorktreeStatusCreating
	plan := provisionPlan{
		Project:  p,
		Worktree: w,
		Remote:   mo.None[string](),
		Add: AddWorktreeParams{
			RepoRoot:   p.RootPath,
			TargetPath: w.Path,
			Branch:     "topic",
			BaseRef:    "refs/heads/main",
			Mode:       AddNewBranch,
		},
	}
	var op provision
	writerErr := errors.New("writer unavailable")
	m.git.EXPECT().
		InspectCheckout(ctx, p.RootPath).
		Return(checkoutFixture(p, p.RootPath, false, false), nil)
	m.git.EXPECT().ResolveCommitOID(ctx, p.RootPath, "refs/heads/main").Return("oid", nil)
	m.repo.EXPECT().UpdateCreatingBranchIntent(ctx, w.ID, "topic", "oid").Return(writerErr)

	// Act and assert Git receives no worktree mutation while the original persistence error is returned.
	result, _, err := m.svc.executeProvision(ctx, &op, &plan)
	require.ErrorIs(t, err, writerErr)
	require.True(t, result.IsNone())
	require.True(t, plan.Worktree.CreatedBranchOID.IsNone())
}
