//go:build !integration

package workspace

import (
	"errors"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// provisionRequestFixture targets a known project and local base ref.
func provisionRequestFixture(key string) ProvisionRequest {
	return ProvisionRequest{
		OperationID:       "valid",
		ProjectKey:        key,
		ProjectPath:       "",
		BaseRef:           "refs/heads/main",
		BranchName:        "topic",
		CheckoutDirectly:  false,
		RunSetupScript:    mo.None[bool](),
		FetchBeforeCreate: false,
	}
}

// branchChoices provides the ref facts needed for synchronous provision admission.
func branchChoices() RawGitRefs {
	return RawGitRefs{
		Remotes:       nil,
		DefaultRemote: mo.None[string](),
		DefaultBranch: mo.Some("main"),
		DefaultRef:    mo.Some("refs/heads/main"),
		PickerDefault: mo.Some("refs/heads/main"),
		Local: []workspace.GitRef{
			branchFixture("main", mo.None[string]()),
			branchFixture("topic", mo.None[string]()),
		},
		Remote:    nil,
		Worktrees: nil,
	}
}

// TestProvisionRejectsUnsafeAdmission rejects invalid IDs and project selectors before effects.
func TestProvisionRejectsUnsafeAdmission(t *testing.T) {
	t.Parallel()
	// Arrange no Git or storage access, because the request does not yet identify a safe project operation.
	ctx := t.Context()
	m := mockWorkspace(t)
	r := provisionRequestFixture("project")
	r.OperationID = "../foreign"

	// Act and assert traversal cannot reserve an operation or write a log.
	_, err := m.svc.StartProvision(ctx, r)
	require.Error(t, err)
	_, err = m.svc.GetOperation(ctx, r.OperationID)
	require.ErrorIs(t, err, workspace.ErrOperationNotFound)

	// Act on an ambiguous project selector and assert the failed admission can release its idempotency key.
	r.OperationID, r.ProjectPath = "valid", "/another"
	_, err = m.svc.StartProvision(ctx, r)
	require.Error(t, err)
	_, err = m.svc.GetOperation(ctx, r.OperationID)
	require.ErrorIs(t, err, workspace.ErrOperationNotFound)

	// Act after shutdown and assert requests cannot reserve storage.
	require.NoError(t, m.svc.Close(ctx))
	_, err = m.svc.StartProvision(ctx, r)
	require.ErrorIs(t, err, workspace.ErrDaemonShuttingDown)
	_, err = m.svc.RemoveManagedWorktree(ctx, RemoveRequest{})
	require.ErrorIs(t, err, workspace.ErrDaemonShuttingDown)
}

// TestProvisionValidationDoesNotWriteRegistry stops before creating state for invalid Git choices.
func TestProvisionValidationDoesNotWriteRegistry(t *testing.T) {
	t.Parallel()
	// Arrange one project with an existing local branch and authoritative direct default.
	ctx := t.Context()
	m := mockWorkspace(t)
	p := projectFixture()
	r := provisionRequestFixture(p.Key)
	m.repo.EXPECT().GetProject(gomock.Any(), p.Key).Return(p, nil).Times(3)
	m.repo.EXPECT().ListProjectWorktrees(gomock.Any(), p.Key).Return(nil, nil).Times(3)
	m.git.EXPECT().InspectCheckout(gomock.Any(), p.RootPath, p.GitCommonDir).
		Return(checkoutFixture(p, p.RootPath, false, false), nil).Times(3)
	m.git.EXPECT().ListRefs(gomock.Any(), p.RootPath).Return(branchChoices(), nil).Times(3)

	// Act and assert an existing local branch cannot be recreated.
	_, err := m.svc.StartProvision(ctx, r)
	require.ErrorIs(t, err, workspace.ErrBranchAlreadyExists)

	// Act with the same operation ID after failed admission and verify direct default cannot bypass policy.
	r.CheckoutDirectly = true
	_, err = m.svc.StartProvision(ctx, r)
	require.ErrorIs(t, err, workspace.ErrWorktreeBranchProtected)

	// Act on an unknown ref and assert it cannot be submitted to a mutating Git command.
	r.BaseRef = "refs/heads/unknown"
	_, err = m.svc.StartProvision(ctx, r)
	require.Error(t, err)
}

// TestProvisionStorageSeparationAndResolutionFailure refuses repository overlap and unknown projects.
func TestProvisionStorageSeparationAndResolutionFailure(t *testing.T) {
	t.Parallel()
	// Arrange a known Git repository whose root contains configured managed storage.
	ctx := t.Context()
	m := mockWorkspace(t)
	p := projectFixture()
	m.svc.options.StorageRoot = "/repo/storage"
	r := provisionRequestFixture(p.Key)
	m.repo.EXPECT().GetProject(gomock.Any(), p.Key).Return(p, nil)

	// Act and assert provisioning fails before asking Git for refs.
	_, err := m.svc.StartProvision(ctx, r)
	require.ErrorIs(t, err, workspace.ErrWorktreeOutsideStorageRoot)

	// Arrange a project key whose registry read fails.
	storageErr := errors.New("reader failed")
	m.repo.EXPECT().GetProject(gomock.Any(), p.Key).Return(workspace.Project{}, storageErr)
	// Act and assert failure is surfaced before reserving a checkout.
	_, err = m.svc.StartProvision(ctx, r)
	require.ErrorIs(t, err, storageErr)
}

// TestChooseGeneratedBranchUsesLivePrefix validates the next branch with the current catalog prefix.
func TestChooseGeneratedBranchUsesLivePrefix(t *testing.T) {
	t.Parallel()
	// Arrange a project, a generated branch request, and the active branch prefix.
	ctx := t.Context()
	m := mockWorkspace(t)
	refs := branchChoices()
	r := provisionRequestFixture("project")
	r.BranchName = ""
	ref := refs.Local[0]
	projectRefs := classifyRefs(refs, nil)
	m.cfg.EXPECT().WorktreeBranchPrefix().Return("team/")
	m.git.EXPECT().CheckRefFormat(ctx, "team/abcdef").Return(nil)

	// Act and assert autogenerated names are validated and created as new branches.
	name, mode, err := m.svc.chooseBranch(ctx, r, projectRefs, ref, "abcdef")
	require.NoError(t, err)
	require.Equal(t, "team/abcdef", name)
	require.Equal(t, AddNewBranch, mode)

	// Act with a bad prefix and assert Git receives no invalid branch.
	m.cfg.EXPECT().WorktreeBranchPrefix().Return("../../")
	_, _, err = m.svc.chooseBranch(ctx, r, projectRefs, ref, "abcdef")
	require.Error(t, err)

	// Act with direct checkout of an unoccupied local branch and assert Git receives its short name.
	r.CheckoutDirectly = true
	m.git.EXPECT().CheckRefFormat(ctx, "topic").Return(nil)
	name, mode, err = m.svc.chooseBranch(ctx, r, projectRefs, refs.Local[1], "abcdef")
	require.NoError(t, err)
	require.Equal(t, "topic", name)
	require.Equal(t, AddLocalBranch, mode)
}
