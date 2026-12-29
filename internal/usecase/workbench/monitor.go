package workbench

import (
	"context"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/review"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/usecase/liveworkspace"
)

var _ liveworkspace.ReviewOwnerResolver = (*Reviewer)(nil)

// ResolveReviewWatch authorizes a live review root without computing Changes or a patch.
func (s *Reviewer) ResolveReviewWatch(ctx context.Context, interest web.MonitorInterest) (string, error) {
	if interest.ProjectKey != "" {
		project, err := s.resolveGitProject(ctx, web.ReviewTarget{
			Kind:       web.TargetKindProject,
			TaskID:     "",
			SessionID:  mo.None[string](),
			ProjectKey: interest.ProjectKey,
			WorktreeID: mo.EmptyableToOption(interest.WorktreeID),
		})
		return project.PhysicalCWD, err
	}
	origins, selected, err := s.resolve(ctx, web.ReviewTarget{
		Kind:       web.TargetKindTask,
		TaskID:     interest.TaskID,
		SessionID:  mo.EmptyableToOption(interest.SessionID),
		ProjectKey: "",
		WorktreeID: mo.None[string](),
	})
	if err != nil {
		return "", err
	}
	cwd := origins[selected].PhysicalCWD
	root, err := s.files.Worktree(ctx, cwd)
	if err != nil {
		return "", err
	}
	if !workspace.ContainsPath(root, cwd) {
		return "", review.ErrStale
	}
	_, err = s.inspectReviewCheckout(ctx, root)
	return root, err
}
