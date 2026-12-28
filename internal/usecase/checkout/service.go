package checkout

import (
	"context"
	"errors"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/usecase/filebrowser"
	"github.com/n-r-w/subfleet/internal/usecase/terminal"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
)

// Service reads recorded checkout scope and verifies its live path and identity.
type Service struct {
	repo Repository
	dirs DirResolver
	git  GitInspector
}

// Service supplies the read-only checkout ports for Workbench.
var (
	_ filebrowser.Workspaces          = (*Service)(nil)
	_ terminal.DirectoryResolver      = (*Service)(nil)
	_ workbench.WorkspaceCheckouts    = (*Service)(nil)
	_ workbench.TaskDirectoryVerifier = (*Service)(nil)
)

// New joins the registry reader with live path and Git inspection.
func New(repo Repository, dirs DirResolver, git GitInspector) *Service {
	return &Service{
		repo: repo,
		dirs: dirs,
		git:  git,
	}
}

// ProjectExists reports whether a project has a registry row.
func (s *Service) ProjectExists(ctx context.Context, projectKey string) (bool, error) {
	_, err := s.repo.GetProject(ctx, projectKey)
	if errors.Is(err, workspace.ErrProjectNotFound) {
		return false, nil
	}
	return err == nil, err
}

// ProjectCheckoutScope reads the recorded directory without checking disk or Git.
func (s *Service) ProjectCheckoutScope(
	ctx context.Context,
	projectKey string,
	worktreeID mo.Option[string],
) (string, error) {
	binding, err := s.recordedProjectCheckout(ctx, projectKey, worktreeID)
	return binding.PhysicalCWD, err
}

// ResolveProjectCheckoutDirectory verifies the directory used by the project file browser.
func (s *Service) ResolveProjectCheckoutDirectory(
	ctx context.Context,
	projectKey string,
	worktreeID mo.Option[string],
) (string, error) {
	binding, err := s.ResolveProjectCheckout(ctx, projectKey, worktreeID)
	return binding.PhysicalCWD, err
}

// VerifyProjectCheckoutDirectory verifies the live directory for a terminal launch.
func (s *Service) VerifyProjectCheckoutDirectory(
	ctx context.Context,
	projectKey string,
	worktreeID mo.Option[string],
) (string, error) {
	return s.ResolveProjectCheckoutDirectory(ctx, projectKey, worktreeID)
}

// ResolveProjectCheckout verifies a registered directory and returns its checkout binding.
func (s *Service) ResolveProjectCheckout(
	ctx context.Context,
	projectKey string,
	worktreeID mo.Option[string],
) (workbench.ProjectCheckout, error) {
	binding, err := s.recordedProjectCheckout(ctx, projectKey, worktreeID)
	if err != nil {
		return workbench.ProjectCheckout{}, err
	}
	physical, err := s.verifyRecordedDirectory(binding.PhysicalCWD, false)
	if err != nil {
		return workbench.ProjectCheckout{}, err
	}
	if binding.GitCommonDir.IsNone() && worktreeID.IsNone() {
		return binding, nil
	}
	info, err := s.git.InspectCheckout(ctx, physical)
	if err != nil {
		return workbench.ProjectCheckout{}, checkoutDirectoryError(err)
	}
	if info.MissingOnDisk {
		return workbench.ProjectCheckout{}, web.ErrBrowserMissingDirectory
	}
	if worktreeID.IsSome() {
		if !info.MatchesLinked(physical, binding.GitCommonDir) {
			return workbench.ProjectCheckout{}, web.ErrBrowserStaleCheckout
		}
	} else if !info.MatchesMain(physical, binding.GitCommonDir.OrEmpty()) {
		return workbench.ProjectCheckout{}, web.ErrBrowserStaleCheckout
	}
	return binding, nil
}

// recordedProjectCheckout admits only registered selections; its path is not a live observation.
func (s *Service) recordedProjectCheckout(
	ctx context.Context,
	projectKey string,
	worktreeID mo.Option[string],
) (workbench.ProjectCheckout, error) {
	p, err := s.repo.GetProject(ctx, projectKey)
	if err != nil {
		return workbench.ProjectCheckout{}, err
	}
	path, base := p.RootPath, mo.None[string]()
	if id, linked := worktreeID.Get(); linked {
		w, lookupErr := s.repo.GetWorktree(ctx, id)
		if lookupErr != nil {
			return workbench.ProjectCheckout{}, lookupErr
		}
		if w.CheckReadyForProject(projectKey) != nil {
			return workbench.ProjectCheckout{}, workspace.ErrWorktreeNotFound
		}
		path, base = w.Path, w.BaseRef
	}
	return workbench.ProjectCheckout{
		ProjectKey:   p.Key,
		WorktreeID:   worktreeID,
		PhysicalCWD:  path,
		GitCommonDir: p.GitCommonDir,
		BaseRef:      base,
	}, nil
}

// CheckLaunchGuarded reports whether the writer excludes launches at the directory.
func (s *Service) CheckLaunchGuarded(ctx context.Context, cwd string) (bool, error) {
	return s.repo.CheckoutGuarded(ctx, cwd)
}
