package web

import (
	"context"

	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
)

// ProjectGitStage adds the requested working changes to the index.
func (s *Service) ProjectGitStage(
	ctx context.Context,
	req webapi.ProjectGitStageRequestObject,
) (webapi.ProjectGitStageResponseObject, error) {
	target, err := projectGitCheckoutTarget(req.ProjectKey, req.Body.WorktreeId, req.Body.WorktreePath, req.Body.Root)
	if err != nil {
		return gitFailure(err, false), nil
	}
	if opErr := s.gitOps.Stage(ctx, gitPathSelection(target, req.Body.Paths, req.Body.All)); opErr != nil {
		return gitFailure(opErr, false), nil
	}
	return webapi.ProjectGitStage200JSONResponse{}, nil
}

// ProjectGitUnstage removes the requested changes from the index.
func (s *Service) ProjectGitUnstage(
	ctx context.Context,
	req webapi.ProjectGitUnstageRequestObject,
) (webapi.ProjectGitUnstageResponseObject, error) {
	target, err := projectGitCheckoutTarget(req.ProjectKey, req.Body.WorktreeId, req.Body.WorktreePath, req.Body.Root)
	if err != nil {
		return gitFailure(err, false), nil
	}
	if opErr := s.gitOps.Unstage(ctx, gitPathSelection(target, req.Body.Paths, req.Body.All)); opErr != nil {
		return gitFailure(opErr, false), nil
	}
	return webapi.ProjectGitUnstage200JSONResponse{}, nil
}

// ProjectGitDiscard restores the requested tracked working files from the index.
func (s *Service) ProjectGitDiscard(
	ctx context.Context,
	req webapi.ProjectGitDiscardRequestObject,
) (webapi.ProjectGitDiscardResponseObject, error) {
	target, err := projectGitCheckoutTarget(req.ProjectKey, req.Body.WorktreeId, req.Body.WorktreePath, req.Body.Root)
	if err != nil {
		return gitFailure(err, false), nil
	}
	if opErr := s.gitOps.Discard(ctx, gitPathSelection(target, req.Body.Paths, req.Body.All)); opErr != nil {
		return gitFailure(opErr, false), nil
	}
	return webapi.ProjectGitDiscard200JSONResponse{}, nil
}

// ProjectGitDeleteUntracked deletes exactly the requested confirmed untracked paths.
func (s *Service) ProjectGitDeleteUntracked(
	ctx context.Context, req webapi.ProjectGitDeleteUntrackedRequestObject,
) (webapi.ProjectGitDeleteUntrackedResponseObject, error) {
	body := req.Body
	target, err := projectGitCheckoutTarget(req.ProjectKey, body.WorktreeId, body.WorktreePath, body.Root)
	if err != nil {
		return gitFailure(err, false), nil
	}
	result, err := s.gitOps.DeleteUntracked(ctx, GitDeleteUntrackedCommand{
		Checkout: target,
		Paths:    body.Paths,
	})
	if err != nil {
		return gitFailure(err, false), nil
	}
	return webapi.ProjectGitDeleteUntracked200JSONResponse{
		DeletedPaths: lo.CoalesceSliceOrEmpty(result.DeletedPaths),
	}, nil
}

// ProjectGitCommit commits the reviewed index and preserves any follow-up push outcome.
func (s *Service) ProjectGitCommit(
	ctx context.Context,
	req webapi.ProjectGitCommitRequestObject,
) (webapi.ProjectGitCommitResponseObject, error) {
	body := req.Body
	target, err := projectGitCheckoutTarget(req.ProjectKey, body.WorktreeId, body.WorktreePath, body.Root)
	if err != nil {
		return gitFailure(err, false), nil
	}
	result, err := s.gitOps.Commit(
		ctx,
		gitCommitCommand(
			target,
			body.Message,
			body.ExpectedBranch,
			body.ExpectedIndexHash,
			body.Push,
			body.Remote,
			body.DestinationBranch,
			body.SetUpstream,
		),
	)
	if err != nil {
		return gitFailure(err, false), nil
	}
	return webapi.ProjectGitCommit200JSONResponse(mapGitCommit(result)), nil
}

// ProjectGitPush pushes to the named remote and branch using the reviewed lease when requested.
func (s *Service) ProjectGitPush(
	ctx context.Context,
	req webapi.ProjectGitPushRequestObject,
) (webapi.ProjectGitPushResponseObject, error) {
	body := req.Body
	target, err := projectGitCheckoutTarget(req.ProjectKey, body.WorktreeId, body.WorktreePath, body.Root)
	if err != nil {
		return gitFailure(err, false), nil
	}
	result, err := s.gitOps.Push(ctx, gitPushCommand(target, body.Remote, body.DestinationBranch,
		body.SetUpstream, body.ForceWithLease, body.ExpectedUpstreamOid))
	if err != nil {
		return gitFailure(err, true), nil
	}
	return webapi.ProjectGitPush200JSONResponse(mapGitPush(result)), nil
}

// ProjectGitFetch refreshes remote refs without integrating the fetched changes.
func (s *Service) ProjectGitFetch(
	ctx context.Context,
	req webapi.ProjectGitFetchRequestObject,
) (webapi.ProjectGitFetchResponseObject, error) {
	body := req.Body
	target, err := projectGitCheckoutTarget(req.ProjectKey, body.WorktreeId, body.WorktreePath, body.Root)
	if err != nil {
		return gitFailure(err, false), nil
	}
	result, err := s.gitOps.Fetch(ctx, GitFetchCommand{
		Checkout: target,
		Remote:   mo.PointerToOption(body.Remote),
	})
	if err != nil {
		return gitFailure(err, true), nil
	}
	return webapi.ProjectGitFetch200JSONResponse{Remote: result.Remote}, nil
}

// ProjectGitPull fast-forwards the branch to its upstream.
func (s *Service) ProjectGitPull(
	ctx context.Context,
	req webapi.ProjectGitPullRequestObject,
) (webapi.ProjectGitPullResponseObject, error) {
	body := req.Body
	target, err := projectGitCheckoutTarget(req.ProjectKey, body.WorktreeId, body.WorktreePath, body.Root)
	if err != nil {
		return gitFailure(err, false), nil
	}
	result, err := s.gitOps.Pull(ctx, GitPullCommand{
		Checkout: target,
	})
	if err != nil {
		return gitFailure(err, true), nil
	}
	return webapi.ProjectGitPull200JSONResponse(mapGitPull(result)), nil
}

// ProjectGitCheckout selects or creates the named local branch.
func (s *Service) ProjectGitCheckout(
	ctx context.Context,
	req webapi.ProjectGitCheckoutRequestObject,
) (webapi.ProjectGitCheckoutResponseObject, error) {
	body := req.Body
	target, err := projectGitCheckoutTarget(req.ProjectKey, body.WorktreeId, body.WorktreePath, body.Root)
	if err != nil {
		return gitFailure(err, false), nil
	}
	result, err := s.gitOps.Checkout(ctx, GitCheckoutCommand{
		Checkout: target,
		Branch:   body.Branch,
		Create:   lo.FromPtr(body.Create),
	})
	if err != nil {
		return gitFailure(err, false), nil
	}
	return webapi.ProjectGitCheckout200JSONResponse(mapGitCheckout(result)), nil
}

// ProjectGitReviewStatus reports hosting readiness and an existing review for the selected pair.
func (s *Service) ProjectGitReviewStatus(
	ctx context.Context, req webapi.ProjectGitReviewStatusRequestObject,
) (webapi.ProjectGitReviewStatusResponseObject, error) {
	p := req.Params
	target, err := projectGitCheckoutTarget(req.ProjectKey, p.WorktreeId, p.WorktreePath, p.Root)
	if err != nil {
		return gitFailure(err, false), nil
	}
	result, err := s.gitOps.ReviewStatus(ctx, gitReviewQuery(target, p.Remote, p.Source, p.Target))
	if err != nil {
		return gitFailure(err, true), nil
	}
	return webapi.ProjectGitReviewStatus200JSONResponse(mapGitReviewStatus(result)), nil
}

// ProjectGitCreateReview submits the reviewed title and description to the host.
func (s *Service) ProjectGitCreateReview(
	ctx context.Context, req webapi.ProjectGitCreateReviewRequestObject,
) (webapi.ProjectGitCreateReviewResponseObject, error) {
	body := req.Body
	target, err := projectGitCheckoutTarget(req.ProjectKey, body.WorktreeId, body.WorktreePath, body.Root)
	if err != nil {
		return gitFailure(err, false), nil
	}
	result, err := s.gitOps.CreateReview(
		ctx,
		gitCreateReviewCommand(
			target,
			body.Remote,
			body.SourceBranch,
			body.TargetBranch,
			body.Title,
			body.Description,
			body.Draft,
		),
	)
	if err != nil {
		return gitFailure(err, true), nil
	}
	return webapi.ProjectGitCreateReview200JSONResponse{Review: mapHostedReview(result.Review)}, nil
}

// ProjectGitDraftCommit generates an editable message for the reviewed index without mutating it.
func (s *Service) ProjectGitDraftCommit(
	ctx context.Context, req webapi.ProjectGitDraftCommitRequestObject,
) (webapi.ProjectGitDraftCommitResponseObject, error) {
	body := req.Body
	target, err := projectGitCheckoutTarget(req.ProjectKey, body.WorktreeId, body.WorktreePath, body.Root)
	if err != nil {
		return gitFailure(err, false), nil
	}
	result, err := s.gitOps.DraftCommit(ctx, GitDraftCommitCommand{
		Checkout:          target,
		ExpectedIndexHash: body.ExpectedIndexHash,
	})
	if err != nil {
		return gitFailure(err, true), nil
	}
	return webapi.ProjectGitDraftCommit200JSONResponse(mapGitDraftCommit(result)), nil
}

// ProjectGitDraftReview generates an editable title and description for the selected comparison.
func (s *Service) ProjectGitDraftReview(
	ctx context.Context, req webapi.ProjectGitDraftReviewRequestObject,
) (webapi.ProjectGitDraftReviewResponseObject, error) {
	body := req.Body
	target, err := projectGitCheckoutTarget(req.ProjectKey, body.WorktreeId, body.WorktreePath, body.Root)
	if err != nil {
		return gitFailure(err, false), nil
	}
	result, err := s.gitOps.DraftReview(ctx, GitDraftReviewCommand{
		Checkout:     target,
		Remote:       mo.PointerToOption(body.Remote),
		SourceBranch: body.SourceBranch,
		TargetBranch: body.TargetBranch,
	})
	if err != nil {
		return gitFailure(err, true), nil
	}
	return webapi.ProjectGitDraftReview200JSONResponse(mapGitDraftReview(result)), nil
}
