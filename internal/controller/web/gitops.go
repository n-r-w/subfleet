package web

import (
	"context"

	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/gitops"
)

// GitStage adds the requested working changes to the index.
func (s *Service) GitStage(
	ctx context.Context,
	req webapi.GitStageRequestObject,
) (webapi.GitStageResponseObject, error) {
	body := req.Body
	if err := s.gitOps.Stage(ctx, GitStageCommand{
		TaskID:    req.Id,
		SessionID: mo.PointerToOption(body.SessionId),
		Root:      body.Root,
		Paths:     lo.FromPtr(body.Paths),
		All:       lo.FromPtr(body.All),
	}); err != nil {
		return gitFailure(err, false), nil
	}
	return webapi.GitStage200JSONResponse{}, nil
}

// GitUnstage removes the requested changes from the index.
func (s *Service) GitUnstage(
	ctx context.Context,
	req webapi.GitUnstageRequestObject,
) (webapi.GitUnstageResponseObject, error) {
	body := req.Body
	if err := s.gitOps.Unstage(ctx, GitUnstageCommand{
		TaskID:    req.Id,
		SessionID: mo.PointerToOption(body.SessionId),
		Root:      body.Root,
		Paths:     lo.FromPtr(body.Paths),
		All:       lo.FromPtr(body.All),
	}); err != nil {
		return gitFailure(err, false), nil
	}
	return webapi.GitUnstage200JSONResponse{}, nil
}

// GitDiscard restores the requested tracked working files from the index.
func (s *Service) GitDiscard(
	ctx context.Context,
	req webapi.GitDiscardRequestObject,
) (webapi.GitDiscardResponseObject, error) {
	body := req.Body
	if err := s.gitOps.Discard(ctx, GitDiscardCommand{
		TaskID:    req.Id,
		SessionID: mo.PointerToOption(body.SessionId),
		Root:      body.Root,
		Paths:     lo.FromPtr(body.Paths),
		All:       lo.FromPtr(body.All),
	}); err != nil {
		return gitFailure(err, false), nil
	}
	return webapi.GitDiscard200JSONResponse{}, nil
}

// GitDeleteUntracked deletes exactly the requested confirmed untracked paths.
func (s *Service) GitDeleteUntracked(
	ctx context.Context, req webapi.GitDeleteUntrackedRequestObject,
) (webapi.GitDeleteUntrackedResponseObject, error) {
	body := req.Body
	result, err := s.gitOps.DeleteUntracked(ctx, GitDeleteUntrackedCommand{
		TaskID:    req.Id,
		SessionID: mo.PointerToOption(body.SessionId),
		Root:      body.Root,
		Paths:     body.Paths,
	})
	if err != nil {
		return gitFailure(err, false), nil
	}
	return webapi.GitDeleteUntracked200JSONResponse{DeletedPaths: lo.CoalesceSliceOrEmpty(result.DeletedPaths)}, nil
}

// GitCommit commits the reviewed index and preserves any follow-up push outcome.
func (s *Service) GitCommit(
	ctx context.Context,
	req webapi.GitCommitRequestObject,
) (webapi.GitCommitResponseObject, error) {
	body := req.Body
	result, err := s.gitOps.Commit(ctx, GitCommitCommand{
		TaskID:            req.Id,
		SessionID:         mo.PointerToOption(body.SessionId),
		Root:              body.Root,
		Message:           body.Message,
		ExpectedBranch:    mo.EmptyableToOption(lo.FromPtr(body.ExpectedBranch)),
		ExpectedIndexHash: body.ExpectedIndexHash,
		Push:              lo.FromPtr(body.Push),
		Remote:            mo.PointerToOption(body.Remote),
		DestinationBranch: mo.PointerToOption(body.DestinationBranch),
		SetUpstream:       lo.FromPtr(body.SetUpstream),
	})
	if err != nil {
		return gitFailure(err, false), nil
	}
	return webapi.GitCommit200JSONResponse{
		Committed:     result.Committed,
		CommitOid:     result.CommitOID,
		ShortOid:      result.ShortOID,
		PushSucceeded: result.PushSucceeded.ToPointer(),
		PushError:     result.PushError.ToPointer(),
		PushErrorKind: pushErrorKind(result.PushErrorKind),
	}, nil
}

// GitPush pushes to the named remote and branch using the reviewed lease when requested.
func (s *Service) GitPush(ctx context.Context, req webapi.GitPushRequestObject) (webapi.GitPushResponseObject, error) {
	body := req.Body
	result, err := s.gitOps.Push(ctx, GitPushCommand{
		TaskID:              req.Id,
		SessionID:           mo.PointerToOption(body.SessionId),
		Root:                body.Root,
		Remote:              body.Remote,
		DestinationBranch:   body.DestinationBranch,
		SetUpstream:         lo.FromPtr(body.SetUpstream),
		ForceWithLease:      lo.FromPtr(body.ForceWithLease),
		ExpectedUpstreamOID: mo.PointerToOption(body.ExpectedUpstreamOid),
	})
	if err != nil {
		return gitFailure(err, true), nil
	}
	return webapi.GitPush200JSONResponse{
		Remote:            result.Remote,
		DestinationBranch: result.DestinationBranch,
		SetUpstream:       result.SetUpstream,
		ErrorKind:         pushErrorKind(result.ErrorKind),
	}, nil
}

// pushErrorKind preserves absence of a push classification.
func pushErrorKind(kind mo.Option[gitops.PushErrorKind]) *webapi.WebGitPushErrorKind {
	value, ok := kind.Get()
	return mo.TupleToOption(webapi.WebGitPushErrorKind(value), ok).ToPointer()
}

// GitFetch refreshes remote refs without integrating the fetched changes.
func (s *Service) GitFetch(
	ctx context.Context,
	req webapi.GitFetchRequestObject,
) (webapi.GitFetchResponseObject, error) {
	body := req.Body
	result, err := s.gitOps.Fetch(ctx, GitFetchCommand{
		TaskID:    req.Id,
		SessionID: mo.PointerToOption(body.SessionId),
		Root:      body.Root,
		Remote:    mo.PointerToOption(body.Remote),
	})
	if err != nil {
		return gitFailure(err, true), nil
	}
	return webapi.GitFetch200JSONResponse{Remote: result.Remote}, nil
}

// GitPull fast-forwards the branch to its upstream.
func (s *Service) GitPull(ctx context.Context, req webapi.GitPullRequestObject) (webapi.GitPullResponseObject, error) {
	body := req.Body
	result, err := s.gitOps.Pull(ctx, GitPullCommand{
		TaskID:    req.Id,
		SessionID: mo.PointerToOption(body.SessionId),
		Root:      body.Root,
	})
	if err != nil {
		return gitFailure(err, true), nil
	}
	return webapi.GitPull200JSONResponse{
		PreviousHeadOid: result.PreviousHeadOID,
		HeadOid:         result.HeadOID,
	}, nil
}

// GitCheckout selects or creates the named local branch.
func (s *Service) GitCheckout(
	ctx context.Context,
	req webapi.GitCheckoutRequestObject,
) (webapi.GitCheckoutResponseObject, error) {
	body := req.Body
	result, err := s.gitOps.Checkout(ctx, GitCheckoutCommand{
		TaskID:    req.Id,
		SessionID: mo.PointerToOption(body.SessionId),
		Root:      body.Root,
		Branch:    body.Branch,
		Create:    lo.FromPtr(body.Create),
	})
	if err != nil {
		return gitFailure(err, false), nil
	}
	return webapi.GitCheckout200JSONResponse{
		Branch:  result.Branch,
		Created: result.Created,
	}, nil
}

// GitReviewStatus reports hosting readiness and an existing review for the selected pair.
func (s *Service) GitReviewStatus(
	ctx context.Context, req webapi.GitReviewStatusRequestObject,
) (webapi.GitReviewStatusResponseObject, error) {
	p := req.Params
	result, err := s.gitOps.ReviewStatus(ctx, GitReviewQuery{
		TaskID:    req.Id,
		SessionID: mo.PointerToOption(p.SessionId),
		Root:      p.Root,
		Remote:    mo.PointerToOption(p.Remote),
		Source:    mo.PointerToOption(p.Source),
		Target:    mo.PointerToOption(p.Target),
	})
	if err != nil {
		return gitFailure(err, true), nil
	}
	var existing *webapi.WebGitHostedReview
	if value, ok := result.Existing.Get(); ok {
		existing = new(mapHostedReview(value))
	}
	return webapi.GitReviewStatus200JSONResponse{
		Provider:        webapi.WebGitReviewProvider(result.Provider),
		Host:            result.Host.ToPointer(),
		Repo:            result.Repo.ToPointer(),
		Remote:          result.Remote.ToPointer(),
		CliName:         result.CLIName.ToPointer(),
		CliStatus:       webapi.WebGitReviewCLIStatus(result.CLIStatus),
		CliReason:       result.CLIReason.ToPointer(),
		SourceBranch:    result.SourceBranch,
		TargetBranch:    result.TargetBranch,
		SourceTipOid:    result.SourceTipOID.ToPointer(),
		TargetTipOid:    result.TargetTipOID.ToPointer(),
		SourcePublished: result.SourcePublished,
		SourceAhead:     apiCount(result.SourceAhead),
		SourceBehind:    apiCount(result.SourceBehind),
		SameBranch:      result.SameBranch,
		CommitCount:     apiCount(result.CommitCount),
		Existing:        existing,
		LookupStatus:    webapi.WebGitReviewLookupStatus(result.LookupStatus),
		LookupError:     result.LookupError.ToPointer(),
		SourceBranches:  lo.CoalesceSliceOrEmpty(result.SourceBranches),
		TargetBranches:  lo.CoalesceSliceOrEmpty(result.TargetBranches),
	}, nil
}

// GitCreateReview submits the reviewed title and description to the host.
func (s *Service) GitCreateReview(
	ctx context.Context, req webapi.GitCreateReviewRequestObject,
) (webapi.GitCreateReviewResponseObject, error) {
	body := req.Body
	result, err := s.gitOps.CreateReview(ctx, GitCreateReviewCommand{
		TaskID:       req.Id,
		SessionID:    mo.PointerToOption(body.SessionId),
		Root:         body.Root,
		Remote:       mo.PointerToOption(body.Remote),
		SourceBranch: body.SourceBranch,
		TargetBranch: body.TargetBranch,
		Title:        body.Title,
		Description:  body.Description,
		Draft:        body.Draft,
	})
	if err != nil {
		return gitFailure(err, true), nil
	}
	return webapi.GitCreateReview200JSONResponse{Review: mapHostedReview(result.Review)}, nil
}

// mapHostedReview maps the hosting identity and operator-facing link.
func mapHostedReview(result gitops.HostedReview) webapi.WebGitHostedReview {
	return webapi.WebGitHostedReview{
		Number: apiCount(result.Number),
		Title:  result.Title,
		Url:    result.URL,
		Draft:  result.Draft,
	}
}

// GitWritingBackends lists configured candidates and their live availability.
func (s *Service) GitWritingBackends(
	ctx context.Context, _ webapi.GitWritingBackendsRequestObject,
) (webapi.GitWritingBackendsResponseObject, error) {
	result, err := s.gitOps.WritingBackends(ctx)
	if err != nil {
		return gitFailure(err, false), nil
	}
	return webapi.GitWritingBackends200JSONResponse{
		Backends: lo.Map(result, func(b gitops.WritingBackend, _ int) webapi.WebWritingBackend {
			return webapi.WebWritingBackend{
				Name:       b.Name,
				Available:  b.Available,
				Diagnostic: b.Diagnostic.ToPointer(),
			}
		}),
	}, nil
}

// GitDraftCommit generates an editable message for the reviewed index without mutating it.
func (s *Service) GitDraftCommit(
	ctx context.Context, req webapi.GitDraftCommitRequestObject,
) (webapi.GitDraftCommitResponseObject, error) {
	body := req.Body
	result, err := s.gitOps.DraftCommit(ctx, GitDraftCommitCommand{
		TaskID:            req.Id,
		SessionID:         mo.PointerToOption(body.SessionId),
		Root:              body.Root,
		ExpectedIndexHash: body.ExpectedIndexHash,
	})
	if err != nil {
		return gitFailure(err, true), nil
	}
	return webapi.GitDraftCommit200JSONResponse{
		Message:   result.Message,
		IndexHash: result.IndexHash,
		Truncated: result.Truncated,
	}, nil
}

// GitDraftReview generates an editable title and description for the selected comparison.
func (s *Service) GitDraftReview(
	ctx context.Context, req webapi.GitDraftReviewRequestObject,
) (webapi.GitDraftReviewResponseObject, error) {
	body := req.Body
	result, err := s.gitOps.DraftReview(ctx, GitDraftReviewCommand{
		TaskID:       req.Id,
		SessionID:    mo.PointerToOption(body.SessionId),
		Root:         body.Root,
		Remote:       mo.PointerToOption(body.Remote),
		SourceBranch: body.SourceBranch,
		TargetBranch: body.TargetBranch,
	})
	if err != nil {
		return gitFailure(err, true), nil
	}
	return webapi.GitDraftReview200JSONResponse{
		Title:       result.Title,
		Description: result.Description,
		Truncated:   result.Truncated,
	}, nil
}
