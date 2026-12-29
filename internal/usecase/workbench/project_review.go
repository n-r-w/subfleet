package workbench

import (
	"context"
	"errors"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/review"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// resolveGitProject verifies that the registered checkout is still Git's working-tree root.
func (s *Reviewer) resolveGitProject(ctx context.Context, target web.ReviewTarget) (ProjectCheckout, error) {
	selected, err := s.bindings.ResolveProjectCheckout(ctx, target.ProjectKey, target.WorktreeID)
	if err != nil {
		return ProjectCheckout{}, reviewCheckoutError(err)
	}
	if selected.GitCommonDir.IsNone() {
		return ProjectCheckout{}, review.ErrNotRepository
	}
	root, err := s.files.Worktree(ctx, selected.PhysicalCWD)
	if err != nil {
		return ProjectCheckout{}, err
	}
	if root != selected.PhysicalCWD {
		return ProjectCheckout{}, review.ErrStale
	}
	return selected, nil
}

// reviewCheckoutError classifies a protected checkout selection using the review domain sentinel.
func reviewCheckoutError(err error) error {
	if errors.Is(err, workspace.ErrWorkingDirectoryProtected) {
		return errors.Join(review.ErrProtected, err)
	}
	return err
}

// projectChanges reads one registered checkout without discovering task workspaces.
func (s *Reviewer) projectChanges(
	ctx context.Context,
	target web.ReviewTarget,
	base, commit mo.Option[string],
) (web.Changes, error) {
	selected, err := s.resolveGitProject(ctx, target)
	if err != nil {
		return web.Changes{}, err
	}
	status, err := s.files.Status(ctx, selected.PhysicalCWD)
	if err != nil {
		return web.Changes{}, err
	}
	result := web.Changes{
		HostUser:        s.hostUser,
		Status:          status,
		ProjectKey:      mo.Some(selected.ProjectKey),
		GitState:        mo.None[gitops.CheckoutState](),
		Committed:       mo.None[gitops.CommittedChanges](),
		RecentCommits:   mo.None[[]gitops.CommitSummary](),
		SelectedCommit:  mo.None[gitops.CommitDetail](),
		Workspaces:      []web.ReviewWorkspace{},
		RootBranch:      status.Branch,
		RootPath:        selected.PhysicalCWD,
		InitialGitError: mo.None[string](),
	}
	s.readHistory(ctx, &result, selected.PhysicalCWD, selected.BaseRef, base, commit, nil)
	return result, nil
}
