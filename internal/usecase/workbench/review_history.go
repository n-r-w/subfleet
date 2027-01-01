package workbench

import (
	"context"
	"errors"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/review"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/pkg/filerevision"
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

// Diff checks the selected checkout before reading layer-exact bounded comparison sections.
func (s *Reviewer) Diff(
	ctx context.Context, target web.ReviewTarget, expectedRoot, path string,
	layer gitops.DiffLayer, base, commit mo.Option[string],
) (web.ReviewDiff, error) {
	selected, err := s.bindings.ResolveReviewRoot(ctx, newReviewSelection(target), mo.Some(expectedRoot))
	if err != nil {
		return web.ReviewDiff{}, err
	}
	if layer == "" {
		layer = gitops.DiffLayerLocal
	}
	switch layer {
	case gitops.DiffLayerLocal, gitops.DiffLayerStaged, gitops.DiffLayerUnstaged:
		diff, diffErr := s.files.Diff(ctx, selected.Path, path, review.LayerSelection(layer))
		if diffErr != nil {
			return web.ReviewDiff{}, diffErr
		}
		return projectReviewDiff(diff, mo.None[review.Layer]()), nil
	case gitops.DiffLayerCommitted:
		ref, baseErr := s.reviewBase(ctx, selected, base)
		if baseErr != nil {
			return web.ReviewDiff{}, baseErr
		}
		file, section, diffErr := s.git.CommittedDiff(ctx, selected.Path, ref, path)
		return historicalDiff(file, section, stalePinnedBase(base, diffErr))
	case gitops.DiffLayerCommit:
		file, section, diffErr := s.git.CommitFileDiff(ctx, selected.Path, commit.OrEmpty(), path)
		return historicalDiff(file, section, diffErr)
	default:
		return web.ReviewDiff{}, workspace.ErrInvalidRequest
	}
}

// SaveDiffFile authorizes the checkout root and delegates conditional atomic replacement to the checkout file saver.
func (s *Reviewer) SaveDiffFile(ctx context.Context, cmd web.SaveDiffFileCommand) (web.SavedDiffFile, error) {
	err := s.bindings.VerifyDiffRoot(ctx, newReviewSelection(cmd.Target), cmd.ExpectedRoot)
	if err != nil {
		return web.SavedDiffFile{}, err
	}
	saved, err := s.fileSaver.SaveCheckoutFile(ctx, cmd.ExpectedRoot, cmd.Path, []byte(cmd.Content), cmd.ExpectedHash)
	if err != nil {
		return web.SavedDiffFile{}, err
	}
	return web.SavedDiffFile{
		ContentHash: saved.ContentHash,
		Size:        saved.Size,
	}, nil
}

// projectDiffSection derives Web editability and the raw-byte save precondition from one neutral section.
func projectDiffSection(section review.ComparisonSection) web.ReviewDiffSection {
	if section.Layer == string(gitops.DiffLayerUnstaged) && section.Kind == review.SectionText {
		if content, ok := section.NewContent.Get(); ok {
			return web.ReviewDiffSection{
				Section:     section,
				Editable:    true,
				ContentHash: mo.Some(filerevision.Hash([]byte(content))),
			}
		}
	}
	return web.ReviewDiffSection{
		Section:     section,
		Editable:    false,
		ContentHash: mo.None[string](),
	}
}

// projectReviewDiff attaches Web editability policy and save preconditions to neutral domain comparison sections.
func projectReviewDiff(diff review.Diff, committedLayer mo.Option[review.Layer]) web.ReviewDiff {
	sections := make([]web.ReviewDiffSection, len(diff.Sections))
	for i := range diff.Sections {
		sections[i] = projectDiffSection(diff.Sections[i])
	}
	return web.ReviewDiff{
		File:           diff.File,
		Sections:       sections,
		CommittedLayer: committedLayer,
	}
}

// stalePinnedBase classifies a missing pinned base as stale without discarding the cause.
func stalePinnedBase(base mo.Option[string], err error) error {
	if base.IsSome() && errors.Is(err, gitops.ErrInvalidRef) {
		return errors.Join(review.ErrStale, err)
	}
	return err
}

// reviewBase admits the checkout and reuses Changes base selection only for unpinned reads.
func (s *Reviewer) reviewBase(ctx context.Context, selected ReviewRoot, requested mo.Option[string]) (string, error) {
	base := selected.BaseRef
	if selected.ProjectKey.IsNone() && selected.Checkout.IsNone() {
		info, err := s.bindings.InspectReviewCheckout(ctx, selected.Path)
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
	state, err := s.git.InspectState(ctx, selected.Path, mo.None[string](), base)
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

// historicalDiff wraps one historical comparison section with its change metadata and line stats.
func historicalDiff(
	file gitops.CommittedFile,
	section review.ComparisonSection,
	err error,
) (web.ReviewDiff, error) {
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
		Sections: []review.ComparisonSection{section},
	}
	return projectReviewDiff(local, mo.Some(review.Layer{
		Status: file.Status,
		Lines: mo.TupleToOption(review.Lines{
			Added:   added,
			Removed: removed,
		}, hasAdded && hasRemoved),
	})), nil
}
