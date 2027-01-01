package checkout

import (
	"context"
	"errors"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/review"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
	"github.com/n-r-w/subfleet/internal/usecase/workbench"
)

// resolveProjectAnchor pins inventory to the registered main checkout and its effective Git root.
func (s *Service) resolveProjectAnchor(ctx context.Context, key string) (workbench.TaskRepoAnchor, error) {
	p, err := s.resolveProjectCheckout(ctx, key, mo.None[string]())
	if err != nil {
		return workbench.TaskRepoAnchor{}, err
	}
	if p.GitCommonDir.IsNone() {
		return workbench.TaskRepoAnchor{}, workspace.ErrNotGitProject
	}
	if topErr := s.checkTopLevel(ctx, p.PhysicalCWD); topErr != nil {
		return workbench.TaskRepoAnchor{}, topErr
	}
	return workbench.TaskRepoAnchor{
		Root:         p.PhysicalCWD,
		GitCommonDir: p.GitCommonDir.OrEmpty(),
		AllowMain:    false,
	}, nil
}

// originAnchor admits nested launch directories but never follows a redirect to another tree.
func (s *Service) originAnchor(
	ctx context.Context,
	cwd string,
) (workbench.TaskRepoAnchor, workbench.RootObservation, error) {
	var observed workbench.RootObservation
	observed.Root, observed.Err = s.roots.Worktree(ctx, cwd)
	if observed.Err == nil && !workspace.ContainsPath(observed.Root, cwd) {
		observed.Root, observed.Err = "", review.ErrStale
	}
	if observed.Err != nil {
		return workbench.TaskRepoAnchor{}, observed, observed.Err
	}
	observed.Info, observed.InspectErr = s.InspectReviewCheckout(ctx, observed.Root)
	if observed.InspectErr != nil {
		return workbench.TaskRepoAnchor{}, observed, observed.InspectErr
	}
	return workbench.TaskRepoAnchor{
		Root:         observed.Root,
		GitCommonDir: observed.Info.GitCommonDir.OrEmpty(),
		AllowMain:    observed.Info.IsLinked,
	}, observed, nil
}

// ResolveTaskAnchor selects a repository from one ordered task snapshot.
func (s *Service) ResolveTaskAnchor(
	ctx context.Context,
	origins []workbench.ReviewOrigin,
) (workbench.TaskRepoAnchor, workbench.RootObservation, error) {
	if len(origins) == 0 {
		return workbench.TaskRepoAnchor{}, workbench.RootObservation{}, review.ErrUnknownTask
	}
	launch := origins[0]
	anchor, observed, err := s.originAnchor(ctx, launch.PhysicalCWD)
	if !errors.Is(err, review.ErrMissingDirectory) || launch.GitCommonDir.IsNone() {
		return anchor, observed, err
	}

	// Only a missing launch directory permits fallback to the recorded repository.
	common := launch.GitCommonDir.OrEmpty()
	project, projectErr := s.resolveProjectAnchor(ctx, projectid.Key(common, launch.PhysicalCWD))
	if projectErr == nil && project.GitCommonDir == common {
		project.AllowMain = project.Root != launch.PhysicalCWD
		return project, observed, nil
	}
	if ctx.Err() != nil {
		return workbench.TaskRepoAnchor{}, observed, ctx.Err()
	}
	for _, member := range origins[1:] {
		candidate, _, memberErr := s.originAnchor(ctx, member.PhysicalCWD)
		if errors.Is(memberErr, review.ErrStale) {
			// Keep the diagnostic only if no later member verifies.
			err = memberErr
		}
		if ctx.Err() != nil {
			return workbench.TaskRepoAnchor{}, observed, ctx.Err()
		}
		if memberErr == nil && candidate.GitCommonDir == common {
			candidate.AllowMain = candidate.AllowMain || candidate.Root != launch.PhysicalCWD
			return candidate, observed, nil
		}
	}
	return workbench.TaskRepoAnchor{}, observed, err
}
