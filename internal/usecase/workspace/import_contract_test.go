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

// TestImportDoesNotMutateAnUnverifiedCheckout covers stale discovery and current store failures.
func TestImportDoesNotMutateAnUnverifiedCheckout(t *testing.T) {
	t.Parallel()
	// Arrange a known project and an external path whose checkout cannot be verified.
	ctx := t.Context()
	m := mockWorkspace(t)
	p := projectFixture()
	originErr := errors.New("fixture project unavailable")
	gitErr := errors.New("fixture Git inventory unavailable")
	registryErr := errors.New("fixture registered paths unavailable")
	pathErr := errors.New("fixture path inaccessible")
	e := workspace.LinkedWorktreeEntry{
		Path:     "/external",
		HeadOID:  mo.None[string](),
		Branch:   mo.Some("topic"),
		Detached: false,
		Bare:     false,
		Prunable: false,
		Locked:   false,
		IsMain:   false,
	}
	m.repo.EXPECT().GetProject(ctx, "missing").Return(workspace.Project{}, originErr).Times(2)

	// Act and assert neither discovery nor import retries as an unregistered folder after a storage fault.
	_, err := m.svc.DiscoverExternalWorktrees(ctx, "missing")
	require.ErrorIs(t, err, originErr)
	_, err = m.svc.ImportExternalWorktree(ctx, "missing", e.Path)
	require.ErrorIs(t, err, originErr)

	// Arrange a real project but a bad authored import path.
	m.repo.EXPECT().GetProject(ctx, p.Key).Return(p, nil)
	m.dirs.EXPECT().ResolveWorkingDirectory(e.Path).Return("", pathErr)
	// Act and assert import refuses to write without canonical path resolution.
	_, err = m.svc.ImportExternalWorktree(ctx, p.Key, e.Path)
	require.ErrorIs(t, err, pathErr)

	// Arrange failing Git and registry evidence on independent requests.
	m.repo.EXPECT().GetProject(ctx, p.Key).Return(p, nil).Times(4)
	m.git.EXPECT().ListLinkedWorktrees(ctx, p.RootPath).Return(nil, gitErr)
	m.git.EXPECT().ListLinkedWorktrees(ctx, p.RootPath).Return([]workspace.LinkedWorktreeEntry{e}, nil).Times(3)
	m.repo.EXPECT().ListActiveWorktreePaths(ctx).Return(nil, registryErr)
	m.repo.EXPECT().ListActiveWorktreePaths(ctx).Return(nil, nil)
	m.repo.EXPECT().ListActiveWorktreePaths(ctx).Return([]string{e.Path}, nil)
	m.git.EXPECT().InspectCheckout(ctx, e.Path).Return(workspace.CheckoutInfo{}, pathErr)
	m.dirs.EXPECT().ResolveWorkingDirectory(e.Path).Return(e.Path, nil).Times(2)

	// Act and assert each failure is surfaced, and a now-registered candidate cannot be imported from stale results.
	_, err = m.svc.DiscoverExternalWorktrees(ctx, p.Key)
	require.ErrorIs(t, err, gitErr)
	_, err = m.svc.ImportExternalWorktree(ctx, p.Key, e.Path)
	require.ErrorIs(t, err, registryErr)
	_, err = m.svc.DiscoverExternalWorktrees(ctx, p.Key)
	require.ErrorIs(t, err, pathErr)
	_, err = m.svc.ImportExternalWorktree(ctx, p.Key, e.Path)
	require.ErrorIs(t, err, workspace.ErrImportNotEligible)
}

// TestForgetAndImportDoNotNotifyOnWriteFailure leaves workspace snapshots intact on rejected mutations.
func TestForgetAndImportDoNotNotifyOnWriteFailure(t *testing.T) {
	t.Parallel()
	// Arrange a valid external checkout, with a concurrent guarded project mutation rejecting its write.
	ctx := t.Context()
	m := mockWorkspace(t)
	p := projectFixture()
	const path = "/external"
	e := workspace.LinkedWorktreeEntry{
		Path:     path,
		HeadOID:  mo.None[string](),
		Branch:   mo.Some("topic"),
		Detached: false,
		Bare:     false,
		Prunable: false,
		Locked:   false,
		IsMain:   false,
	}
	m.repo.EXPECT().GetProject(ctx, p.Key).Return(p, nil)
	m.dirs.EXPECT().ResolveWorkingDirectory(path).Return(path, nil)
	m.git.EXPECT().ListLinkedWorktrees(ctx, p.RootPath).Return([]workspace.LinkedWorktreeEntry{e}, nil)
	m.repo.EXPECT().ListActiveWorktreePaths(ctx).Return(nil, nil)
	m.git.EXPECT().InspectCheckout(ctx, path).Return(checkoutFixture(p, path, true, false), nil)
	m.repo.EXPECT().ListProjectChats(ctx, p.Key).Return(nil, nil)
	m.repo.EXPECT().InsertExternalWorktree(ctx, p, gomock.Any()).Return(workspace.ErrProjectDeleting)
	m.repo.EXPECT().
		DeleteExternalWorktree(ctx, p.Key, "missing").
		Return(nil, mo.None[string](), workspace.ErrWorktreeNotFound)

	// Act and assert the committed-mutation notification is not emitted after either rejection.
	_, err := m.svc.ImportExternalWorktree(ctx, p.Key, path)
	require.ErrorIs(t, err, workspace.ErrProjectDeleting)
	require.ErrorIs(t, m.svc.ForgetExternalWorktree(ctx, p.Key, "missing"), workspace.ErrWorktreeNotFound)
}
