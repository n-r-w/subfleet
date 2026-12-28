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

// readTaskHistory retains the live binding of a chat checkout before reading history.
func (s *Reviewer) readTaskHistory(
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
	s.readHistory(ctx, result, selected.Root.OrEmpty(), worktreeBase, base, commit, bindingErr)
}

// readHistory enriches a successful local read without making it depend on history.
func (s *Reviewer) readHistory(
	ctx context.Context,
	result *web.Changes,
	root string,
	worktreeBase, base, commit mo.Option[string],
	bindingErr error,
) {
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

// reviewRoot identifies the checked root and carries the already verified project binding, if any.
type reviewRoot struct {
	path       string            // Live Git top-level directory.
	projectKey mo.Option[string] // Verified registered owner, absent for task selection.
	baseRef    mo.Option[string] // Project checkout's recorded comparison base.
}

// selectedReviewRoot rechecks the supplied root as a precondition after checkout discovery.
func (s *Reviewer) selectedReviewRoot(
	ctx context.Context,
	target web.ReviewTarget,
	expectedRoot string,
) (reviewRoot, error) {
	var selected reviewRoot
	if target.Kind == web.TargetKindProject {
		project, err := s.resolveGitProject(ctx, target)
		if err != nil {
			return reviewRoot{}, err
		}
		selected = reviewRoot{
			path:       project.PhysicalCWD,
			projectKey: mo.Some(project.ProjectKey),
			baseRef:    project.BaseRef,
		}
	} else {
		origins, i, err := s.resolve(ctx, target)
		if err != nil {
			return reviewRoot{}, err
		}
		root, err := s.files.Worktree(ctx, origins[i].PhysicalCWD)
		if err != nil {
			return reviewRoot{}, err
		}
		selected = reviewRoot{
			path:       root,
			projectKey: mo.None[string](),
			baseRef:    mo.None[string](),
		}
	}
	if selected.path != expectedRoot {
		return reviewRoot{}, review.ErrStale
	}
	return selected, nil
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
	ctx context.Context,
	target gitopsuc.CheckoutAuthTarget,
) (gitopsuc.AuthorizedCheckout, error) {
	owner := web.ReviewTarget{
		Kind:       web.TargetKindTask,
		TaskID:     target.TaskID.OrEmpty(),
		SessionID:  target.SessionID,
		ProjectKey: target.ProjectKey.OrEmpty(),
		WorktreeID: target.WorktreeID,
	}
	if target.ProjectKey.IsSome() {
		owner.Kind = web.TargetKindProject
	}
	selected, err := s.selectedReviewRoot(ctx, owner, target.ExpectedRoot)
	if err != nil {
		return gitopsuc.AuthorizedCheckout{}, err
	}
	if selected.projectKey.IsSome() {
		return gitopsuc.AuthorizedCheckout{
			Root:            selected.path,
			ProjectKey:      selected.projectKey,
			WorktreeBaseRef: selected.baseRef,
		}, nil
	}
	root := selected.path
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
		ProjectKey:      key,
		WorktreeBaseRef: base,
	}, nil
}

// Diff checks the selected checkout before reading a local or historical patch.
func (s *Reviewer) Diff(
	ctx context.Context, target web.ReviewTarget, expectedRoot, path string,
	layer gitops.DiffLayer, base, commit mo.Option[string],
) (web.ReviewDiff, error) {
	diff, _, _, err := s.diffResolved(ctx, target, expectedRoot, path, layer, base, commit)
	return diff, err
}

// diffResolved obtains the parent patch and the authorized comparison inputs used to read it.
func (s *Reviewer) diffResolved(
	ctx context.Context, target web.ReviewTarget, expectedRoot, path string,
	layer gitops.DiffLayer, base, commit mo.Option[string],
) (web.ReviewDiff, reviewRoot, string, error) {
	selected, err := s.selectedReviewRoot(ctx, target, expectedRoot)
	if err != nil {
		return web.ReviewDiff{}, reviewRoot{}, "", err
	}
	var result web.ReviewDiff
	var ref string
	switch layer {
	case "", gitops.DiffLayerLocal, gitops.DiffLayerStaged, gitops.DiffLayerUnstaged:
		var patch review.Diff
		patch, err = s.files.Patch(ctx, selected.path, path)
		result = web.ReviewDiff{
			Diff:           patch,
			Version:        "",
			Committed:      mo.None[string](),
			CommittedLayer: mo.None[review.Layer](),
		}
	case gitops.DiffLayerCommitted:
		ref, err = s.reviewBase(ctx, selected, base)
		if err != nil {
			return web.ReviewDiff{}, reviewRoot{}, "", err
		}
		file, patch, patchErr := s.git.CommittedPatch(ctx, selected.path, ref, path)
		result, err = historicalDiff(file, patch, stalePinnedBase(base, patchErr))
	case gitops.DiffLayerCommit:
		file, patch, patchErr := s.git.CommitFilePatch(ctx, selected.path, commit.OrEmpty(), path)
		result, err = historicalDiff(file, patch, patchErr)
	default:
		return web.ReviewDiff{}, reviewRoot{}, "", workspace.ErrInvalidRequest
	}
	if err != nil {
		return web.ReviewDiff{}, reviewRoot{}, "", err
	}
	result.Version = patchVersion(result)
	return result, selected, ref, nil
}

// stalePinnedBase classifies a missing pinned base as stale without discarding the cause.
func stalePinnedBase(base mo.Option[string], err error) error {
	if base.IsSome() && errors.Is(err, gitops.ErrInvalidRef) {
		return errors.Join(review.ErrStale, err)
	}
	return err
}

// reviewBase admits the checkout and reuses Changes base selection only for unpinned reads.
func (s *Reviewer) reviewBase(ctx context.Context, selected reviewRoot, requested mo.Option[string]) (string, error) {
	base := selected.baseRef
	if selected.projectKey.IsNone() {
		info, err := s.inspectReviewCheckout(ctx, selected.path)
		if err != nil {
			return "", err
		}
		_, base, err = s.bindings.ResolveCheckoutBinding(ctx, info)
		if err != nil {
			return "", err
		}
	}
	if ref, ok := requested.Get(); ok {
		return ref, nil
	}
	state, err := s.git.InspectState(ctx, selected.path, mo.None[string](), base)
	if err != nil {
		return "", err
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
		Version:   "",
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
