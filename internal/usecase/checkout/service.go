package checkout

import (
	"context"
	"errors"
	"slices"

	workspaceuc "github.com/n-r-w/subfleet/internal/usecase/workspace"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/usecase/filebrowser"
	"github.com/n-r-w/subfleet/internal/usecase/gitops"
	"github.com/n-r-w/subfleet/internal/usecase/liveworkspace"
	"github.com/n-r-w/subfleet/internal/usecase/terminal"
	"github.com/n-r-w/subfleet/internal/usecase/webfile"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
)

// Service reads recorded checkout scope and verifies its live path and identity.
type Service struct {
	agentScratchPatterns []string // Agent-owned paths excluded from sibling inventory.
	origins              ReviewOrigins
	roots                RootReader
	repo                 Repository
	dirs                 DirResolver
	git                  GitInspector
}

// Service supplies the read-only checkout ports for Workbench.
var (
	_ workspaceuc.LiveWorktrees         = (*Service)(nil)
	_ gitops.CheckoutAuthorizer         = (*Service)(nil)
	_ webfile.RootVerifier              = (*Service)(nil)
	_ liveworkspace.ReviewOwnerResolver = (*Service)(nil)
	_ filebrowser.Workspaces            = (*Service)(nil)
	_ terminal.DirectoryResolver        = (*Service)(nil)
	_ workbench.WorkspaceCheckouts      = (*Service)(nil)
)

// New joins the registry reader with live path and Git inspection.
func New(
	repo Repository,
	dirs DirResolver,
	git GitInspector,
	origins ReviewOrigins,
	roots RootReader,
	patterns []string,
) *Service {
	return &Service{
		agentScratchPatterns: slices.Clone(patterns),
		origins:              origins,
		roots:                roots,
		repo:                 repo,
		dirs:                 dirs,
		git:                  git,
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

// ResolveProjectCheckoutDirectory verifies a recorded or live project checkout.
func (s *Service) ResolveProjectCheckoutDirectory(
	ctx context.Context,
	projectKey string,
	worktreeID, worktreePath mo.Option[string],
) (string, error) {
	if path, ok := worktreePath.Get(); ok {
		row, err := s.VerifyProjectWorktreePath(ctx, projectKey, path)
		return row.PhysicalPath, err
	}
	binding, err := s.resolveProjectCheckout(ctx, projectKey, worktreeID)
	return binding.PhysicalCWD, err
}

// resolveProjectCheckout verifies a registered directory and returns its checkout binding.
func (s *Service) resolveProjectCheckout(
	ctx context.Context,
	projectKey string,
	worktreeID mo.Option[string],
) (projectCheckout, error) {
	binding, err := s.recordedProjectCheckout(ctx, projectKey, worktreeID)
	if err != nil {
		return projectCheckout{}, err
	}
	physical, err := s.verifyRecordedDirectory(binding.PhysicalCWD, false)
	if err != nil {
		return projectCheckout{}, err
	}
	if binding.GitCommonDir.IsNone() && worktreeID.IsNone() {
		return binding, nil
	}
	info, err := s.git.InspectCheckout(ctx, physical)
	if err != nil {
		return projectCheckout{}, checkoutDirectoryError(err)
	}
	if info.MissingOnDisk {
		return projectCheckout{}, workspace.ErrMissingWorkingDirectory
	}
	if worktreeID.IsSome() {
		if !info.MatchesLinked(physical, binding.GitCommonDir) {
			return projectCheckout{}, workspace.ErrStaleCheckout
		}
	} else if !info.MatchesMain(physical, binding.GitCommonDir.OrEmpty()) {
		return projectCheckout{}, workspace.ErrStaleCheckout
	}
	return binding, nil
}

// projectCheckout holds the registry facts used for directory and Git checks.
type projectCheckout struct {
	ProjectKey   string            // Registered owner.
	PhysicalCWD  string            // Main or linked checkout path.
	GitCommonDir mo.Option[string] // Absent for plain folders.
	BaseRef      mo.Option[string] // Recorded comparison base.
}

// recordedProjectCheckout admits only registered selections; its path is not a live observation.
func (s *Service) recordedProjectCheckout(
	ctx context.Context,
	projectKey string,
	worktreeID mo.Option[string],
) (projectCheckout, error) {
	p, err := s.repo.GetProject(ctx, projectKey)
	if err != nil {
		return projectCheckout{}, err
	}
	path, base := p.RootPath, mo.None[string]()
	if id, linked := worktreeID.Get(); linked {
		w, lookupErr := s.repo.GetWorktree(ctx, id)
		if lookupErr != nil {
			return projectCheckout{}, lookupErr
		}
		if w.CheckReadyForProject(projectKey) != nil {
			return projectCheckout{}, workspace.ErrWorktreeNotFound
		}
		path, base = w.Path, w.BaseRef
	}
	return projectCheckout{
		ProjectKey:   p.Key,
		PhysicalCWD:  path,
		GitCommonDir: p.GitCommonDir,
		BaseRef:      base,
	}, nil
}

// CheckLaunchGuarded reports whether the writer excludes launches at the directory.
func (s *Service) CheckLaunchGuarded(ctx context.Context, cwd string) (bool, error) {
	return s.repo.CheckoutGuarded(ctx, cwd)
}

// ResolveTaskCheckoutDirectory verifies the task, selected member or live worktree.
func (s *Service) ResolveTaskCheckoutDirectory(
	ctx context.Context,
	id string,
	session, path mo.Option[string],
) (string, error) {
	if p, ok := path.Get(); ok {
		return s.ResolveTaskWorktreePath(ctx, id, p)
	}
	if session.IsNone() {
		return s.ResolveTaskDirectory(ctx, id)
	}
	origins, i, err := s.selectOrigin(ctx, id, session)
	if err != nil {
		return "", err
	}
	physical, err := s.VerifySessionDirectory(ctx, origins[i].PhysicalCWD, origins[i].GitCommonDir)
	if err != nil {
		return "", err
	}
	if guardErr := s.checkMemberGuard(ctx, physical); guardErr != nil {
		return "", guardErr
	}
	return physical, nil
}

// checkMemberGuard excludes member paths during provisioning or removal.
func (s *Service) checkMemberGuard(ctx context.Context, physical string) error {
	guarded, err := s.CheckoutGuarded(ctx, physical)
	if err != nil {
		return err
	}
	if guarded {
		return workspace.ErrStaleCheckout
	}
	return nil
}

// ResolveTaskWorktreePath admits an exact live task checkout.
func (s *Service) ResolveTaskWorktreePath(ctx context.Context, id, path string) (string, error) {
	root, err := s.pathRoot(ctx, id, mo.None[string](), path)
	return root.path, err
}
