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

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/review"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
	"github.com/n-r-w/subfleet/internal/usecase/gitops"
	"github.com/n-r-w/subfleet/internal/usecase/liveworkspace"
	"github.com/n-r-w/subfleet/internal/usecase/webfile"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
)

// TestResolveTaskDirectory checks policy before durable and live worktree checks.
func TestResolveTaskDirectory(t *testing.T) {
	t.Parallel()
	// Arrange unavailable roots including a denied path bound to a removed worktree.
	m := mockCheckout(t)
	ctx := t.Context()
	checkout := TaskCheckout{
		PhysicalCWD: "/registered/sub",
		WorktreeID:  mo.Some("worktree"),
		ProjectKey:  "project",
		Removed:     true,
	}
	m.repo.EXPECT().RegisteredTaskCheckout(ctx, "protected").Return(checkout, nil)
	m.dirs.EXPECT().ResolveWorkingDirectory(checkout.PhysicalCWD).Return("", workspace.ErrWorkingDirectoryProtected)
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
	require.ErrorIs(t, protected, workspace.ErrWorkingDirectoryProtected)
	require.ErrorIs(t, removed, workspace.ErrMissingWorkingDirectory)
	require.ErrorIs(t, stale, workspace.ErrStaleCheckout)
	require.ErrorIs(t, absent, workspace.ErrNoWorkingDirectory)
	require.ErrorIs(t, unknown, chat.ErrUnknown)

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
			m := mockCheckout(t)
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
				require.ErrorIs(t, err, workspace.ErrStaleCheckout)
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
	m := mockCheckout(t)
	ctx := t.Context()
	common := mo.Some("/registered/.git")
	gitFailure := errors.New("checkout information unavailable")
	m.dirs.EXPECT().ResolveWorkingDirectory("/protected").Return("", workspace.ErrWorkingDirectoryProtected)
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
	require.ErrorIs(t, protected, workspace.ErrWorkingDirectoryProtected)
	require.ErrorIs(t, replaced, workspace.ErrStaleCheckout)
	require.ErrorIs(t, unavailable, gitFailure)
	require.ErrorIs(t, empty, workspace.ErrNoWorkingDirectory)
	require.NoError(t, err)
	require.Equal(t, "/plain", plain)
}

// TestResolveCheckoutBinding matches the live root, ignoring removed registrations at the same path.
func TestResolveCheckoutBinding(t *testing.T) {
	t.Parallel()
	// Arrange ready and removed rows for the same checkout path with different bases.
	ctx := t.Context()
	m := mockCheckout(t)
	project := projectFixture()
	project.Key = projectid.Key(project.GitCommonDir.OrEmpty(), project.RootPath)
	ready := treeFixture(project)
	ready.BaseRef = mo.Some("origin/main")
	removed := ready
	removed.ID, removed.Status, removed.BaseRef = "wt_removed", workspace.WorktreeStatusRemoved, mo.Some("other")
	m.repo.EXPECT().GetProject(ctx, project.Key).Return(project, nil)
	m.repo.EXPECT().ListProjectWorktrees(ctx, project.Key).Return([]workspace.Worktree{ready, removed}, nil)

	// Act on the canonical linked checkout, without giving a historical worktree ID.
	key, base, err := m.svc.ResolveCheckoutBinding(ctx, checkoutFixture(project, ready.Path, true, false))

	// Assert the returned base belongs to the live checkout identity.
	require.NoError(t, err)
	require.Equal(t, mo.Some(project.Key), key)
	require.Equal(t, ready.BaseRef, base)
}

// TestProjectExistsAndLaunchGuard checks strict registration independently of a launch exclusion.
func TestProjectExistsAndLaunchGuard(t *testing.T) {
	t.Parallel()
	// Arrange a known project, an unknown project, and registry errors.
	ctx, m := t.Context(), mockCheckout(t)
	p := projectFixture()
	failure := errors.New("registry unavailable")
	m.repo.EXPECT().GetProject(ctx, p.Key).Return(p, nil)
	m.repo.EXPECT().GetProject(ctx, "unregistered").Return(workspace.Project{}, workspace.ErrProjectNotFound)
	m.repo.EXPECT().GetProject(ctx, "unavailable").Return(workspace.Project{}, failure)
	m.repo.EXPECT().CheckoutGuarded(ctx, p.RootPath).Return(true, nil)
	m.repo.EXPECT().CheckoutGuarded(ctx, "/unavailable").Return(false, failure)

	// Act on existence and the independently requested launch check.
	known, knownErr := m.svc.ProjectExists(ctx, p.Key)
	unknown, unknownErr := m.svc.ProjectExists(ctx, "unregistered")
	unavailable, unavailableErr := m.svc.ProjectExists(ctx, "unavailable")
	guarded, guardErr := m.svc.CheckLaunchGuarded(ctx, p.RootPath)
	_, failingGuardErr := m.svc.CheckLaunchGuarded(ctx, "/unavailable")

	// Assert no disk probe or fallback is needed and registry errors are preserved.
	require.NoError(t, knownErr)
	require.True(t, known)
	require.NoError(t, unknownErr)
	require.False(t, unknown)
	require.ErrorIs(t, unavailableErr, failure)
	require.False(t, unavailable)
	require.NoError(t, guardErr)
	require.True(t, guarded)
	require.ErrorIs(t, failingGuardErr, failure)
}

// TestProjectCheckoutScope admits only recorded ready checkouts without probing disk.
func TestProjectCheckoutScope(t *testing.T) {
	t.Parallel()
	// Arrange a project, its ready worktree, and other registrations.
	ctx, m := t.Context(), mockCheckout(t)
	p := projectFixture()
	w := treeFixture(p)
	foreign, creating, removed := w, w, w
	foreign.ID, foreign.ProjectKey = "foreign", "other-project"
	creating.ID, creating.Status = "creating", workspace.WorktreeStatusCreating
	removed.ID, removed.Status = "removed", workspace.WorktreeStatusRemoved
	m.repo.EXPECT().GetProject(ctx, p.Key).Return(p, nil).Times(6)
	for _, tree := range []workspace.Worktree{w, foreign, creating, removed} {
		m.repo.EXPECT().GetWorktree(ctx, tree.ID).Return(tree, nil)
	}
	m.repo.EXPECT().GetWorktree(ctx, "missing").Return(workspace.Worktree{}, workspace.ErrWorktreeNotFound)
	m.repo.EXPECT().GetProject(ctx, "unknown").Return(workspace.Project{}, workspace.ErrProjectNotFound)

	// Act on the known main path, an available binding, and inadmissible selectors.
	main, mainErr := m.svc.ProjectCheckoutScope(ctx, p.Key, mo.None[string]())
	linked, linkedErr := m.svc.ProjectCheckoutScope(ctx, p.Key, mo.Some(w.ID))
	// Assert the recorded paths are returned even when no directory can be probed.
	require.NoError(t, mainErr)
	require.Equal(t, p.RootPath, main)
	require.NoError(t, linkedErr)
	require.Equal(t, w.Path, linked)
	for _, id := range []string{foreign.ID, creating.ID, removed.ID, "missing"} {
		// Act and assert foreign, non-ready, and unknown worktrees are indistinguishable as targets.
		_, err := m.svc.ProjectCheckoutScope(ctx, p.Key, mo.Some(id))
		require.ErrorIs(t, err, workspace.ErrWorktreeNotFound)
	}
	// Act and assert an unknown project is rejected before resolving the worktree ID.
	_, err := m.svc.ProjectCheckoutScope(ctx, "unknown", mo.Some(w.ID))
	require.ErrorIs(t, err, workspace.ErrProjectNotFound)
}

// TestResolveProjectCheckout verifies bindings for a plain folder, Git main, and linked worktrees.
func TestResolveProjectCheckout(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"plain", "main", "managed", "external"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			// Arrange a canonical checkout with the registry metadata appropriate to its kind.
			ctx, m := t.Context(), mockCheckout(t)
			p := projectFixture()
			w := treeFixture(p)
			path, id, base := p.RootPath, mo.None[string](), mo.None[string]()
			switch kind {
			case "plain":
				p.GitCommonDir = mo.None[string]()
			case "managed", "external":
				if kind == "external" {
					w.Ownership, w.BaseRef = workspace.OwnershipExternal, mo.None[string]()
				}
				path, id, base = w.Path, mo.Some(w.ID), w.BaseRef
				m.repo.EXPECT().GetWorktree(ctx, w.ID).Return(w, nil).Times(2)
			}
			m.repo.EXPECT().GetProject(ctx, p.Key).Return(p, nil).Times(2)
			m.dirs.EXPECT().ResolveWorkingDirectory(path).Return(path, nil).Times(2)
			if p.IsGit() {
				m.git.EXPECT().
					InspectCheckout(ctx, path).
					Return(checkoutFixture(p, path, id.IsSome(), false), nil).
					Times(2)
			}

			// Act through the binding and shared live-directory ports.
			binding, err := m.svc.resolveProjectCheckout(ctx, p.Key, id)
			dir, dirErr := m.svc.ResolveProjectCheckoutDirectory(ctx, p.Key, id, mo.None[string]())

			// Assert no surface substitutes a different directory or invents Git metadata.
			require.NoError(t, err)
			require.Equal(t, projectCheckout{
				ProjectKey:   p.Key,
				PhysicalCWD:  path,
				GitCommonDir: p.GitCommonDir,
				BaseRef:      base,
			}, binding)
			require.NoError(t, dirErr)
			require.Equal(t, path, dir)
		})
	}
}

// TestTaskAnchor rejects redirected roots and preserves legitimate nested launch directories.
func TestTaskAnchor(t *testing.T) {
	t.Parallel()
	// Arrange a task whose Git configuration redirects to an unrelated checkout.
	ctx, m := t.Context(), mockCheckout(t)
	p := projectFixture()
	origin := workbench.ReviewOrigin{
		PhysicalCWD:     p.RootPath + "/src",
		GitCommonDir:    p.GitCommonDir,
		SessionID:       mo.None[string](),
		InitialGitError: mo.None[string](),
	}
	m.roots.EXPECT().Worktree(ctx, origin.PhysicalCWD).Return("/redirected", nil)
	// Act on the live task.
	_, _, err := m.svc.ResolveTaskAnchor(ctx, []workbench.ReviewOrigin{origin})
	// Assert another repository cannot supply inventory.
	require.ErrorIs(t, err, review.ErrStale)
	// Arrange a missing task and redirected surviving member.
	member := origin
	member.SessionID = mo.Some("member")
	member.PhysicalCWD = "/linked"
	m.roots.EXPECT().Worktree(ctx, origin.PhysicalCWD).Return("", review.ErrMissingDirectory)
	m.repo.EXPECT().
		GetProject(ctx, projectid.Key(p.GitCommonDir.OrEmpty(), origin.PhysicalCWD)).
		Return(workspace.Project{}, workspace.ErrProjectNotFound)
	m.roots.EXPECT().Worktree(ctx, member.PhysicalCWD).Return("/redirected", nil)
	// Act on the fallback.
	_, _, err = m.svc.ResolveTaskAnchor(ctx, []workbench.ReviewOrigin{origin, member})
	// Assert the same containment rule applies.
	require.ErrorIs(t, err, review.ErrStale)
	// Arrange a legitimate subdirectory.
	m.roots.EXPECT().Worktree(ctx, origin.PhysicalCWD).Return(p.RootPath, nil)
	m.git.EXPECT().InspectCheckout(ctx, p.RootPath).Return(checkoutFixture(p, p.RootPath, false, false), nil)
	// Act on the contained task.
	anchor, _, err := m.svc.ResolveTaskAnchor(ctx, []workbench.ReviewOrigin{origin})
	// Assert main is the anchor, not an alternate.
	require.NoError(t, err)
	require.Equal(t, workbench.TaskRepoAnchor{
		Root:         p.RootPath,
		GitCommonDir: p.GitCommonDir.OrEmpty(),
		AllowMain:    false,
	}, anchor)
}

// TestProjectReviewRejectsRedirectedGitRoot rejects a moved top level even when the caller supplied its new path.
func TestProjectReviewRejectsRedirectedGitRoot(t *testing.T) {
	t.Parallel()
	// Arrange a verified main checkout whose guarded top-level lookup now returns a different root.
	ctx, m := t.Context(), mockCheckout(t)
	p := projectFixture()
	m.repo.EXPECT().GetProject(ctx, p.Key).Return(p, nil)
	m.dirs.EXPECT().ResolveWorkingDirectory(p.RootPath).Return(p.RootPath, nil)
	m.git.EXPECT().InspectCheckout(ctx, p.RootPath).Return(checkoutFixture(p, p.RootPath, false, false), nil)
	m.roots.EXPECT().Worktree(ctx, p.RootPath).Return("/redirected", nil)
	// Act on the redirected root.
	_, err := m.svc.AuthorizeCheckout(ctx, gitops.CheckoutAuthTarget{
		WorktreePath: mo.None[string](),
		TaskID:       mo.None[string](),
		SessionID:    mo.None[string](),
		ProjectKey:   mo.Some(p.Key),
		WorktreeID:   mo.None[string](),
		ExpectedRoot: "/redirected",
	})
	// Assert registration pins the checkout independently of the caller's precondition.
	require.ErrorIs(t, err, review.ErrStale)
}

// TestProjectCheckoutDirectoryFailures verifies path policy before probing Git identity.
func TestProjectCheckoutDirectoryFailures(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"plain", "main", "linked"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			// Arrange missing, denied, and redirected paths for the same registered selection.
			ctx, m := t.Context(), mockCheckout(t)
			p := projectFixture()
			path, id := p.RootPath, mo.None[string]()
			if kind == "plain" {
				p.GitCommonDir = mo.None[string]()
			} else if kind == "linked" {
				w := treeFixture(p)
				path, id = w.Path, mo.Some(w.ID)
				m.repo.EXPECT().GetWorktree(ctx, w.ID).Return(w, nil).Times(3)
			}
			m.repo.EXPECT().GetProject(ctx, p.Key).Return(p, nil).Times(3)
			gomock.InOrder(
				m.dirs.EXPECT().ResolveWorkingDirectory(path).Return("", fs.ErrNotExist),
				m.dirs.EXPECT().ResolveWorkingDirectory(path).Return("", workspace.ErrWorkingDirectoryProtected),
				m.dirs.EXPECT().ResolveWorkingDirectory(path).Return("/replacement", nil),
			)
			// Act on each path failure.
			_, missing := m.svc.ResolveProjectCheckoutDirectory(ctx, p.Key, id, mo.None[string]())
			_, denied := m.svc.ResolveProjectCheckoutDirectory(ctx, p.Key, id, mo.None[string]())
			_, stale := m.svc.ResolveProjectCheckoutDirectory(ctx, p.Key, id, mo.None[string]())
			// Assert the error retains its category and any underlying cause.
			require.ErrorIs(t, missing, workspace.ErrMissingWorkingDirectory)
			require.ErrorIs(t, missing, fs.ErrNotExist)
			require.ErrorIs(t, denied, workspace.ErrWorkingDirectoryProtected)
			require.ErrorIs(t, stale, workspace.ErrStaleCheckout)
		})
	}
}

// TestProjectCheckoutGitFailures rejects stale or missing live identities despite a valid directory.
func TestProjectCheckoutGitFailures(t *testing.T) {
	t.Parallel()
	for _, linked := range []bool{false, true} {
		name := "main"
		if linked {
			name = "linked"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Arrange a canonical directory with a foreign repository or a vanished checkout.
			ctx, m := t.Context(), mockCheckout(t)
			p := projectFixture()
			path, id := p.RootPath, mo.None[string]()
			if linked {
				w := treeFixture(p)
				path, id = w.Path, mo.Some(w.ID)
				m.repo.EXPECT().GetWorktree(ctx, w.ID).Return(w, nil).Times(3)
			}
			foreign := checkoutFixture(p, path, linked, false)
			foreign.GitCommonDir = mo.Some("/foreign/.git")
			m.repo.EXPECT().GetProject(ctx, p.Key).Return(p, nil).Times(3)
			m.dirs.EXPECT().ResolveWorkingDirectory(path).Return(path, nil).Times(3)
			gomock.InOrder(
				m.git.EXPECT().InspectCheckout(ctx, path).Return(foreign, nil),
				m.git.EXPECT().InspectCheckout(ctx, path).Return(workspace.UnavailableCheckout(), nil),
				m.git.EXPECT().
					InspectCheckout(ctx, path).
					Return(workspace.CheckoutInfo{}, workspace.ErrWorkingDirectoryProtected),
			)

			// Act on each unavailable or invalid checkout observation.
			_, stale := m.svc.ResolveProjectCheckoutDirectory(ctx, p.Key, id, mo.None[string]())
			_, missing := m.svc.ResolveProjectCheckoutDirectory(ctx, p.Key, id, mo.None[string]())
			_, denied := m.svc.ResolveProjectCheckoutDirectory(ctx, p.Key, id, mo.None[string]())

			// Assert repointing and disappearance are classified independently of protection.
			require.ErrorIs(t, stale, workspace.ErrStaleCheckout)
			require.ErrorIs(t, missing, workspace.ErrMissingWorkingDirectory)
			require.ErrorIs(t, denied, workspace.ErrWorkingDirectoryProtected)
		})
	}
}

// checkoutMocks provides the read-only checkout service and its mock ports.
type checkoutMocks struct {
	roots *MockRootReader
	svc   *Service
	repo  *MockRepository
	dirs  *MockDirResolver
	git   *MockGitInspector
}

// mockCheckout constructs isolated checkout ports and a real verifier.
func mockCheckout(t *testing.T) checkoutMocks {
	t.Helper()
	ctrl := gomock.NewController(t)
	repo, dirs, git := NewMockRepository(ctrl), NewMockDirResolver(ctrl), NewMockGitInspector(ctrl)
	roots := NewMockRootReader(ctrl)
	return checkoutMocks{
		roots: roots,
		svc:   New(repo, dirs, git, nil, roots, []string{"/scratch/"}),
		repo:  repo,
		dirs:  dirs,
		git:   git,
	}
}

// checkoutFixture supplies an observation for a canonical checkout path.
func checkoutFixture(p workspace.Project, path string, linked, absent bool) workspace.CheckoutInfo {
	return workspace.CheckoutInfo{
		Root:          path,
		GitCommonDir:  p.GitCommonDir,
		Branch:        mo.Some("topic"),
		HeadOID:       mo.None[string](),
		IsLinked:      linked,
		Detached:      false,
		Bare:          false,
		MissingOnDisk: absent,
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

// TestMemberDirectory confines Files to a live, unguarded member directory.
func TestMemberDirectory(t *testing.T) {
	t.Parallel()
	// Arrange a task with one member below its repository root.
	ctx, m := t.Context(), mockCheckout(t)
	origins := NewMockReviewOrigins(gomock.NewController(t))
	m.svc.origins = origins
	member := mo.Some("member")
	const cwd = "/repo/sub"
	origins.EXPECT().ReviewDirectories(ctx, "task").Return([]ReviewOrigin{
		{
			PhysicalCWD:     "/repo",
			SessionID:       mo.None[string](),
			GitCommonDir:    mo.None[string](),
			InitialGitError: mo.None[string](),
		},
		{PhysicalCWD: cwd, SessionID: member, GitCommonDir: mo.None[string](), InitialGitError: mo.None[string]()},
	}, nil).Times(4)
	m.dirs.EXPECT().ResolveWorkingDirectory(cwd).Return(cwd, nil).Times(2)
	m.repo.EXPECT().CheckoutGuarded(ctx, cwd).Return(false, nil)
	m.repo.EXPECT().CheckoutGuarded(ctx, cwd).Return(true, nil).Times(2)
	m.roots.EXPECT().Worktree(ctx, cwd).Return("/repo", nil)
	m.git.EXPECT().InspectCheckout(ctx, "/repo").Return(checkoutFixture(projectFixture(), "/repo", false, false), nil)
	// Act on a foreign member and before and during removal.
	_, foreign := m.svc.ResolveTaskCheckoutDirectory(ctx, "task", mo.Some("foreign"), mo.None[string]())
	owner := liveworkspace.ReviewOwner{
		TaskID:       "task",
		SessionID:    member,
		ProjectKey:   mo.None[string](),
		WorktreeID:   mo.None[string](),
		WorktreePath: mo.None[string](),
	}
	dir, err := m.svc.ResolveCheckoutIdentityDir(ctx, owner)
	_, guarded := m.svc.ResolveTaskCheckoutDirectory(ctx, "task", member, mo.None[string]())
	reviewErr := m.svc.VerifyFileRoot(ctx, webfile.FileCheckout{
		TaskID:       "task",
		SessionID:    member,
		WorktreeID:   mo.None[string](),
		WorktreePath: mo.None[string](),
		ProjectKey:   mo.None[string](),
		ExpectedRoot: "/repo",
	})
	// Assert the task root is never a fallback and Diff uses the same member guard.
	require.ErrorIs(t, reviewErr, review.ErrStale)
	require.ErrorIs(t, foreign, review.ErrUnknownSession)
	require.NoError(t, err)
	require.Equal(t, cwd, dir)
	require.ErrorIs(t, guarded, workspace.ErrStaleCheckout)
}
