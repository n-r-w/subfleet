//go:build !integration

package workspace

import (
	"context"
	"errors"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// TestResolveTaskDirectory checks policy before durable and live worktree checks.
func TestResolveTaskDirectory(t *testing.T) {
	t.Parallel()
	// Arrange unavailable roots including a denied path bound to a removed worktree.
	m := mockWorkspace(t)
	ctx := t.Context()
	checkout := TaskCheckout{
		PhysicalCWD: "/registered/sub",
		WorktreeID:  mo.Some("worktree"),
		ProjectKey:  "project",
		Removed:     true,
	}
	m.repo.EXPECT().RegisteredTaskCheckout(ctx, "protected").Return(checkout, nil)
	m.dirs.EXPECT().ResolveWorkingDirectory(checkout.PhysicalCWD).Return("", ErrWorkingDirectoryProtected)
	m.repo.EXPECT().RegisteredTaskCheckout(ctx, "removed").Return(checkout, nil)
	m.dirs.EXPECT().ResolveWorkingDirectory(checkout.PhysicalCWD).Return(checkout.PhysicalCWD, nil)
	checkout.Removed = false
	m.repo.EXPECT().RegisteredTaskCheckout(ctx, "stale").Return(checkout, nil)
	m.dirs.EXPECT().ResolveWorkingDirectory(checkout.PhysicalCWD).Return("/registered/elsewhere", nil)
	m.repo.EXPECT().RegisteredTaskCheckout(ctx, "observed-only").Return(TaskCheckout{}, nil)
	m.repo.EXPECT().RegisteredTaskCheckout(ctx, "invisible").Return(TaskCheckout{}, chat.ErrUnknown).Times(2)
	m.repo.EXPECT().RegisteredTaskCheckout(ctx, "observed-only").Return(TaskCheckout{}, nil)

	// Act on each unavailable registered origin.
	_, protected := m.svc.ResolveTaskDirectory(ctx, "protected")
	_, removed := m.svc.ResolveTaskDirectory(ctx, "removed")
	_, stale := m.svc.ResolveTaskDirectory(ctx, "stale")
	_, absent := m.svc.ResolveTaskDirectory(ctx, "observed-only")
	_, unknown := m.svc.ResolveTaskDirectory(ctx, "invisible")
	// Assert the distinct outcomes without querying Git for an unfit checkout.
	require.ErrorIs(t, protected, web.ErrBrowserProtectedPath)
	require.ErrorIs(t, removed, web.ErrBrowserMissingDirectory)
	require.ErrorIs(t, stale, web.ErrBrowserStaleCheckout)
	require.ErrorIs(t, absent, web.ErrBrowserNoWorkingDirectory)
	require.ErrorIs(t, unknown, web.ErrUnknownTask)

	// Act on existence independently of the registered origin.
	visible, err := m.svc.TaskExists(ctx, "observed-only")
	// Assert a visible task is eligible for host browsing even with no directory.
	require.NoError(t, err)
	require.True(t, visible)
	visible, err = m.svc.TaskExists(ctx, "invisible")
	require.NoError(t, err)
	require.False(t, visible)
}

// TestResolveTaskDirectoryPreservesBoundSubdirectory verifies the original path inside a live linked worktree.
func TestResolveTaskDirectoryPreservesBoundSubdirectory(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"file browser", "matching member", "stale member"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			// Arrange a task registered below a linked worktree's root.
			ctx := t.Context()
			m := mockWorkspace(t)
			project := projectFixture()
			worktree := treeFixture(project)
			subdir := worktree.Path + "/docs"
			checkout := TaskCheckout{
				PhysicalCWD: subdir,
				WorktreeID:  mo.Some(worktree.ID),
				ProjectKey:  project.Key,
				Removed:     false,
			}
			gomock.InOrder(
				m.repo.EXPECT().RegisteredTaskCheckout(ctx, "task").Return(checkout, nil),
				m.dirs.EXPECT().ResolveWorkingDirectory(subdir).Return(subdir, nil),
				m.repo.EXPECT().GetWorktree(ctx, worktree.ID).Return(worktree, nil),
				m.repo.EXPECT().GetProject(ctx, project.Key).Return(project, nil),
				m.git.EXPECT().InspectCheckout(ctx, subdir).Return(workspace.CheckoutInfo{
					Root:          worktree.Path,
					GitCommonDir:  project.GitCommonDir,
					Branch:        worktree.LastKnownBranch,
					HeadOID:       mo.None[string](),
					IsLinked:      true,
					Detached:      false,
					Bare:          false,
					MissingOnDisk: false,
				}, nil),
			)

			// Act by verifying the root for the file browser or a shared-root member.
			verify := m.svc.ResolveTaskDirectory
			if kind != "file browser" {
				verify = func(ctx context.Context, id string) (string, error) {
					common := project.GitCommonDir
					if kind == "stale member" {
						common = mo.Some("/other/.git")
					}
					return m.svc.VerifyTaskTerminalDirectory(ctx, id, common)
				}
			}
			root, err := verify(ctx, "task")

			// Assert one observation checks both policies and preserves the subdirectory.
			if kind == "stale member" {
				require.ErrorIs(t, err, web.ErrBrowserStaleCheckout)
				return
			}
			require.NoError(t, err)
			require.Equal(t, subdir, root)
		})
	}
}

// TestVerifySessionDirectory preserves protection, canonical-path, and Git verification for selected members.
func TestVerifySessionDirectory(t *testing.T) {
	t.Parallel()
	// Arrange recorded member origins with and without Git identity.
	m := mockWorkspace(t)
	ctx := t.Context()
	common := mo.Some("/registered/.git")
	gitFailure := errors.New("checkout information unavailable")
	m.dirs.EXPECT().ResolveWorkingDirectory("/protected").Return("", ErrWorkingDirectoryProtected)
	m.dirs.EXPECT().ResolveWorkingDirectory("/redirected").Return("/replacement", nil)
	m.dirs.EXPECT().ResolveWorkingDirectory("/plain").Return("/plain", nil)
	m.dirs.EXPECT().ResolveWorkingDirectory("/git-error").Return("/git-error", nil)
	m.git.EXPECT().InspectCheckout(ctx, "/git-error").Return(workspace.CheckoutInfo{}, gitFailure)

	// Act by checking the differently recorded paths.
	_, protected := m.svc.VerifySessionDirectory(ctx, "/protected", common)
	_, replaced := m.svc.VerifySessionDirectory(ctx, "/redirected", common)
	_, unavailable := m.svc.VerifySessionDirectory(ctx, "/git-error", common)
	_, empty := m.svc.VerifySessionDirectory(ctx, "", common)
	plain, err := m.svc.VerifySessionDirectory(ctx, "/plain", mo.None[string]())

	// Assert only a verified canonical directory without a required Git identity can launch.
	require.ErrorIs(t, protected, web.ErrBrowserProtectedPath)
	require.ErrorIs(t, replaced, web.ErrBrowserStaleCheckout)
	require.ErrorIs(t, unavailable, gitFailure)
	require.ErrorIs(t, empty, web.ErrBrowserNoWorkingDirectory)
	require.NoError(t, err)
	require.Equal(t, "/plain", plain)
}
