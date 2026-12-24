//go:build !integration

package workspace

import (
	"errors"
	"io/fs"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
)

// TestInspectAndAddRejectBareRepository returns a typed error without making a registry mutation.
func TestInspectAndAddRejectBareRepository(t *testing.T) {
	t.Parallel()
	// Arrange a directory whose Git identity is a bare repository without a main checkout.
	ctx := t.Context()
	m := mockWorkspace(t)
	const path = "/bare.git"
	m.dirs.EXPECT().ResolveWorkingDirectory(path).Return(path, nil).Times(2)
	m.dirs.EXPECT().ResolveGitCommonDir(ctx, path).Return(mo.Some(path), nil).Times(2)
	m.git.EXPECT().
		ResolveMainCheckout(ctx, path).
		Return(MainCheckoutInfo{}, workspace.ErrBareRepositoryUnsupported).
		Times(2)

	// Act and assert neither read-only inspection nor explicit add attempts to register a bare path.
	_, err := m.svc.InspectPath(ctx, path)
	require.ErrorIs(t, err, workspace.ErrBareRepositoryUnsupported)
	_, err = m.svc.AddProject(ctx, path)
	require.ErrorIs(t, err, workspace.ErrBareRepositoryUnsupported)
}

// TestBackfillKeepsMissingHistoricalIdentity does not require the historical checkout to remain on disk.
func TestBackfillKeepsMissingHistoricalIdentity(t *testing.T) {
	t.Parallel()
	// Arrange historical navigation origins for both a missing Git checkout and a plain directory.
	ctx := t.Context()
	m := mockWorkspace(t)
	gitProject := projectFixture()
	plain := m.svc.newProject("", "/plain", "plain")
	gitProject.CreatedAtMs, plain.CreatedAtMs = 10, 12
	m.repo.EXPECT().ListNavigationOriginsForBackfill(ctx).Return([]NavigationOrigin{
		{GitCommonDir: gitProject.GitCommonDir.OrEmpty(), PhysicalCWD: "/gone", Managed: false, InitializedAtMs: 10},
		{GitCommonDir: "", PhysicalCWD: "/plain", Managed: false, InitializedAtMs: 12},
	}, nil)
	m.dirs.EXPECT().ResolveWorkingDirectory("/gone").Return("", fs.ErrNotExist)
	m.repo.EXPECT().BackfillProjects(ctx, gomock.Cond(func(rows []BackfillProject) bool {
		gitRow := BackfillProject{
			Project:      gitProject,
			ResolvedMain: false,
		}
		plainRow := BackfillProject{
			Project:      plain,
			ResolvedMain: false,
		}
		return len(rows) == 2 &&
			(rows[0] == gitRow && rows[1] == plainRow || rows[0] == plainRow && rows[1] == gitRow)
	})).Return(nil)

	// Act and assert both historical origins reach the writer without inventing checkout liveness.
	require.NoError(t, m.svc.BackfillProjects(ctx))
}

// TestBackfillLinkedOnlyHistory preserves a historical working directory rather than separate Git metadata.
func TestBackfillLinkedOnlyHistory(t *testing.T) {
	t.Parallel()
	// Arrange a linked checkout whose separate Git common directory cannot reveal the main root.
	ctx := t.Context()
	m := mockWorkspace(t)
	const common, linked = "/repo-metadata", "/linked"
	p := m.svc.newProject(common, linked, "linked")
	p.CreatedAtMs = 10
	m.repo.EXPECT().ListNavigationOriginsForBackfill(ctx).Return([]NavigationOrigin{
		{GitCommonDir: common, PhysicalCWD: linked, Managed: false, InitializedAtMs: 10},
	}, nil)
	m.dirs.EXPECT().ResolveWorkingDirectory(linked).Return(linked, nil)
	m.git.EXPECT().ResolveMainCheckout(ctx, linked).Return(MainCheckoutInfo{}, errors.ErrUnsupported)
	m.repo.EXPECT().BackfillProjects(ctx, []BackfillProject{{Project: p, ResolvedMain: false}}).Return(nil)

	// Act and assert the history is retained under the original project key.
	require.NoError(t, m.svc.BackfillProjects(ctx))
}

// TestReadModelsPropagateObservationFailures do not replace failed registry or Git observations with empty workspaces.
func TestReadModelsPropagateObservationFailures(t *testing.T) {
	t.Parallel()
	// Arrange the failures independently so each affected view preserves its boundary error.
	ctx := t.Context()
	p := projectFixture()
	w := treeFixture(p)
	cause := errors.New("fixture workspace read failure")
	cases := []struct {
		name    string
		arrange func(workspaceMocks)
		read    func(*Service) error
	}{
		{name: "projects registry", arrange: func(m workspaceMocks) {
			m.repo.EXPECT().ListProjects(ctx).Return(nil, cause)
		}, read: func(s *Service) error { _, err := s.ListProjects(ctx); return err }},
		{name: "projects ready worktrees", arrange: func(m workspaceMocks) {
			m.repo.EXPECT().ListProjects(ctx).Return([]workspace.Project{p}, nil)
			m.repo.EXPECT().ListAllReadyWorktrees(ctx).Return(nil, cause)
		}, read: func(s *Service) error { _, err := s.ListProjects(ctx); return err }},
		{name: "projects activity", arrange: func(m workspaceMocks) {
			m.repo.EXPECT().ListProjects(ctx).Return([]workspace.Project{p}, nil).Times(2)
			m.repo.EXPECT().ListAllReadyWorktrees(ctx).Return(nil, nil)
			m.repo.EXPECT().ListProjectChats(ctx, "").Return(nil, cause)
		}, read: func(s *Service) error { _, err := s.ListProjects(ctx); return err }},
		{name: "checkout detail", arrange: func(m workspaceMocks) {
			m.repo.EXPECT().GetProject(ctx, p.Key).Return(p, nil)
			m.git.EXPECT().
				InspectCheckout(ctx, p.RootPath, p.GitCommonDir).
				Return(checkoutFixture(p, p.RootPath, false, false), nil)
			m.repo.EXPECT().ListProjectWorktrees(ctx, p.Key).Return([]workspace.Worktree{w}, nil)
			m.git.EXPECT().InspectCheckout(ctx, w.Path, p.GitCommonDir).Return(workspace.CheckoutInfo{}, cause)
		}, read: func(s *Service) error { _, err := s.ListProjectWorktrees(ctx, p.Key, false); return err }},
		{name: "project snapshot", arrange: func(m workspaceMocks) {
			m.repo.EXPECT().GetProject(ctx, p.Key).Return(p, nil)
			m.repo.EXPECT().ListProjectWorktrees(ctx, p.Key).Return([]workspace.Worktree{w}, nil)
			m.dirs.EXPECT().FilterExistingDirectories(ctx, []string{w.Path}).Return([]string{w.Path})
			m.repo.EXPECT().ListProjectChats(ctx, p.Key).Return(nil, cause)
		}, read: func(s *Service) error { _, err := s.GetProject(ctx, p.Key); return err }},
		{name: "path lookup", arrange: func(m workspaceMocks) {
			m.dirs.EXPECT().ResolveWorkingDirectory(p.RootPath).Return(p.RootPath, nil)
			m.dirs.EXPECT().ResolveGitCommonDir(ctx, p.RootPath).Return(mo.None[string](), nil)
			m.repo.EXPECT().GetProject(ctx, projectid.Key("", p.RootPath)).Return(workspace.Project{}, cause)
		}, read: func(s *Service) error { _, err := s.InspectPath(ctx, p.RootPath); return err }},
	}

	// Act on each read and assert its actual failure is not hidden by a synthetic empty view.
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m := mockWorkspace(t)
			tc.arrange(m)
			require.ErrorIs(t, tc.read(m.svc), cause)
		})
	}
}
