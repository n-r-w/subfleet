package workbench

import (
	"context"
	"errors"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/review"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	gitopsuc "github.com/n-r-w/subfleet/internal/usecase/gitops"
)

// recentCommitLimit bounds the inline commit list in the Changes response.
const recentCommitLimit = 50

// readHistory enriches a successful local read without making it depend on history.
func (s *Reviewer) readHistory(
	ctx context.Context,
	result *web.Changes,
	selected reviewCheckout,
	base, commit mo.Option[string],
) {
	var worktreeBase mo.Option[string]
	bindingErr := selected.inspectErr
	if bindingErr == nil {
		result.ProjectKey, worktreeBase, bindingErr = s.bindings.ResolveCheckoutBinding(ctx, selected.info)
	}
	root := selected.Root.OrEmpty()
	state, inspectErr := s.git.InspectState(ctx, root, base, worktreeBase)
	var historyErr error
	if inspectErr == nil {
		historyErr = s.readCommits(ctx, result, root, state, commit)
	}
	if err := errors.Join(bindingErr, inspectErr, historyErr); err != nil {
		if prior, ok := state.HistoryError.Get(); ok {
			err = errors.Join(errors.New(prior), err)
		}
		state.HistoryError = mo.Some(err.Error())
	}
	result.GitState = mo.Some(state)
}

// readCommits preserves each independent comparison, history list, and selected commit result.
func (s *Reviewer) readCommits(
	ctx context.Context, result *web.Changes, root string, state gitops.CheckoutState, commit mo.Option[string],
) error {
	var committedErr, recentErr, selectedErr error
	if !state.Unborn {
		if base, ok := state.BaseRef.Get(); ok {
			changed, err := s.git.CommittedChanges(ctx, root, base)
			result.Committed, committedErr = mo.TupleToOption(changed, err == nil), err
		}
		recent, err := s.git.RecentCommits(ctx, root, recentCommitLimit)
		result.RecentCommits, recentErr = mo.TupleToOption(recent, err == nil), err
	}
	if ref := commit.OrEmpty(); ref != "" {
		selected, err := s.git.CommitDetail(ctx, root, ref)
		result.SelectedCommit, selectedErr = mo.TupleToOption(selected, err == nil), err
	}
	return errors.Join(committedErr, recentErr, selectedErr)
}

// selectedReviewRoot rechecks the supplied root as a precondition after task membership and disk discovery.
func (s *Reviewer) selectedReviewRoot(
	ctx context.Context,
	target web.ReviewTarget,
	expectedRoot string,
) (string, ReviewOrigin, error) {
	origins, i, err := s.resolve(ctx, target)
	if err != nil {
		return "", ReviewOrigin{}, err
	}
	origin := origins[i]
	root, err := s.files.Worktree(ctx, origin.PhysicalCWD)
	if err != nil {
		return "", ReviewOrigin{}, err
	}
	if root != expectedRoot {
		return "", ReviewOrigin{}, review.ErrStale
	}
	return root, origin, nil
}

// inspectReviewCheckout rejects a root that changed between directory discovery and Git observation.
func (s *Reviewer) inspectReviewCheckout(ctx context.Context, root string) (workspace.CheckoutInfo, error) {
	info, err := s.checkout.InspectCheckout(ctx, root)
	if err != nil {
		return workspace.CheckoutInfo{}, err
	}
	if info.Root != root || info.MissingOnDisk || info.GitCommonDir.IsNone() {
		return workspace.CheckoutInfo{}, review.ErrStale
	}
	return info, nil
}

// AuthorizeCheckout resolves the verified live checkout, rather than a historical task binding.
func (s *Reviewer) AuthorizeCheckout(
	ctx context.Context, taskID string, sessionID mo.Option[string], expectedRoot string,
) (gitopsuc.AuthorizedCheckout, error) {
	root, origin, err := s.selectedReviewRoot(ctx, web.ReviewTarget{
		TaskID:    taskID,
		SessionID: sessionID,
	}, expectedRoot)
	if err != nil {
		return gitopsuc.AuthorizedCheckout{}, err
	}
	info, err := s.inspectReviewCheckout(ctx, root)
	if err != nil {
		return gitopsuc.AuthorizedCheckout{}, err
	}
	key, base, err := s.bindings.ResolveCheckoutBinding(ctx, info)
	if err != nil {
		return gitopsuc.AuthorizedCheckout{}, err
	}
	return gitopsuc.AuthorizedCheckout{
		Root:            root,
		GitCommonDir:    info.GitCommonDir,
		ProjectKey:      key,
		WorktreeBaseRef: base,
		TaskBackend:     origin.TaskBackend,
	}, nil
}

// Diff checks the selected checkout before reading a local or historical patch.
func (s *Reviewer) Diff(
	ctx context.Context, target web.ReviewTarget, expectedRoot, path string,
	layer gitops.DiffLayer, base, commit mo.Option[string],
) (web.ReviewDiff, error) {
	root, _, err := s.selectedReviewRoot(ctx, target, expectedRoot)
	if err != nil {
		return web.ReviewDiff{}, err
	}
	switch layer {
	case "", gitops.DiffLayerLocal, gitops.DiffLayerStaged, gitops.DiffLayerUnstaged:
		diff, patchErr := s.files.Patch(ctx, root, path)
		return web.ReviewDiff{
			Diff:           diff,
			Committed:      mo.None[string](),
			CommittedLayer: mo.None[review.Layer](),
		}, patchErr
	case gitops.DiffLayerCommitted:
		ref, baseErr := s.reviewBase(ctx, root, base)
		if baseErr != nil {
			return web.ReviewDiff{}, baseErr
		}
		file, patch, patchErr := s.git.CommittedPatch(ctx, root, ref, path)
		// The pinned ref can also disappear between inspection and patch resolution.
		if base.IsSome() && errors.Is(patchErr, gitops.ErrInvalidRef) {
			patchErr = errors.Join(review.ErrStale, patchErr)
		}
		return historicalDiff(file, patch, patchErr)
	case gitops.DiffLayerCommit:
		file, patch, patchErr := s.git.CommitFilePatch(ctx, root, commit.OrEmpty(), path)
		return historicalDiff(file, patch, patchErr)
	default:
		return web.ReviewDiff{}, workspace.ErrInvalidRequest
	}
}

// reviewBase reuses the same base selection as Changes.
func (s *Reviewer) reviewBase(ctx context.Context, root string, requested mo.Option[string]) (string, error) {
	info, err := s.inspectReviewCheckout(ctx, root)
	if err != nil {
		return "", err
	}
	_, base, err := s.bindings.ResolveCheckoutBinding(ctx, info)
	if err != nil {
		return "", err
	}
	state, err := s.git.InspectState(ctx, root, requested, base)
	if err != nil {
		return "", err
	}
	// A list may fall back to another base, but a pinned diff may not.
	if requested.IsSome() && requested != state.BaseRef {
		if diagnostic, ok := state.HistoryError.Get(); ok {
			return "", errors.Join(review.ErrStale, errors.New(diagnostic))
		}
		return "", review.ErrStale
	}
	if ref, ok := state.BaseRef.Get(); ok {
		return ref, nil
	}
	if diagnostic, ok := state.HistoryError.Get(); ok {
		return "", errors.New(diagnostic)
	}
	return "", gitops.ErrInvalidRef
}

// historicalDiff keeps the local layer objects and patches structurally intact for older consumers.
func historicalDiff(file gitops.CommittedFile, patch string, err error) (web.ReviewDiff, error) {
	if err != nil {
		return web.ReviewDiff{}, err
	}
	added, hasAdded := file.Added.Get()
	removed, hasRemoved := file.Removed.Get()
	local := review.Diff{
		File: review.Change{
			Path:       file.Path,
			Original:   file.OldPath,
			Index:      review.Layer{},
			Worktree:   review.Layer{},
			Preview:    file.Preview,
			Diagnostic: file.Diagnostic.OrEmpty(),
		},
		Index:    "",
		Worktree: "",
	}
	return web.ReviewDiff{
		Diff:      local,
		Committed: mo.Some(patch),
		CommittedLayer: mo.Some(review.Layer{
			Status: file.Status,
			Lines: mo.TupleToOption(review.Lines{
				Added:   added,
				Removed: removed,
			}, hasAdded && hasRemoved),
		}),
	}, nil
}
