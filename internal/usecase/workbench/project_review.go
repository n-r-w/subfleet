package workbench

import (
	"context"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/review"
)

// resolveGitProject verifies the registered checkout and rejects a plain project directory.
func (s *Reviewer) resolveGitProject(ctx context.Context, target web.ReviewTarget) (ProjectCheckout, error) {
	selected, err := s.bindings.ResolveProjectCheckout(ctx, target.ProjectKey, target.WorktreeID)
	if err != nil {
		return ProjectCheckout{}, err
	}
	if selected.GitCommonDir.IsNone() {
		return ProjectCheckout{}, review.ErrNotRepository
	}
	// The checkout port verifies that the registered physical path is the live Git top level.
	return selected, nil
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
