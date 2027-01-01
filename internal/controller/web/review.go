package web

import (
	"context"
	"errors"
	"net/http"

	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/review"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// reviewTarget builds a ReviewTarget from a task ID and optional session ID pointer.
func reviewTarget(id string, session *string) ReviewTarget {
	return ReviewTarget{
		Kind:       TargetKindTask,
		TaskID:     id,
		SessionID:  mo.PointerToOption(session),
		ProjectKey: "",
		WorktreeID: mo.None[string](),
	}
}

// GetMentions returns structured path suggestions and their reference base.
func (s *Service) GetMentions(
	ctx context.Context,
	req webapi.GetMentionsRequestObject,
) (webapi.GetMentionsResponseObject, error) {
	p := req.Params
	matches, err := s.reviewer.Mentions(ctx, reviewTarget(req.Id, p.SessionId), lo.FromPtr(p.Q))
	if err == nil {
		return webapi.GetMentions200JSONResponse{
			BasePath: matches.BasePath,
			Items: lo.Map(matches.Items, func(item MentionItem, _ int) webapi.WebMentionItem {
				return webapi.WebMentionItem{
					AbsPath: item.AbsPath,
					Kind:    webapi.WebFileEntryKind(item.Kind),
					Name:    item.Name,
					NavPath: item.NavPath.ToPointer(),
					Parent:  optionalStringPtr(item.Parent),
				}
			}),
			Truncated: matches.Truncated,
		}, nil
	}
	detail, status := reviewError(err)
	switch status {
	case http.StatusNotFound:
		return webapi.GetMentions404JSONResponse(detail), nil
	case http.StatusForbidden:
		return webapi.GetMentions403JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.GetMentions409JSONResponse(detail), nil
	case http.StatusUnprocessableEntity:
		return webapi.GetMentions422JSONResponse(detail), nil
	case http.StatusServiceUnavailable:
		return webapi.GetMentions503JSONResponse(detail), nil
	default:
		return webapi.GetMentions500JSONResponse(detail), nil
	}
}

// GetChanges keeps other workspaces available when the selected checkout fails.
func (s *Service) GetChanges(
	ctx context.Context,
	req webapi.GetChangesRequestObject,
) (webapi.GetChangesResponseObject, error) {
	target := reviewTarget(req.Id, req.Params.SessionId)
	v, err := readGitProjection(ctx, s, lo.FromPtr(req.Params.Automatic), automaticTarget(target, MonitorGit),
		automaticTaskChanges, req, func(job context.Context) (Changes, error) {
			return s.reviewer.Changes(job, target, mo.PointerToOption(req.Params.Base),
				mo.PointerToOption(req.Params.Commit), lo.FromPtr(req.Params.SelectedOnly))
		})
	if err == nil {
		return webapi.GetChanges200JSONResponse(mapChanges(v)), nil
	}
	detail, status := changesError(v, err)
	switch status {
	case http.StatusNotFound:
		return webapi.GetChanges404JSONResponse(detail), nil
	case http.StatusForbidden:
		return webapi.GetChanges403JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.GetChanges409JSONResponse(detail), nil
	case http.StatusUnprocessableEntity:
		return webapi.GetChanges422JSONResponse(detail), nil
	case http.StatusServiceUnavailable:
		return webapi.GetChanges503JSONResponse(detail), nil
	default:
		return webapi.GetChanges500JSONResponse(detail), nil
	}
}

// mapReviewWorkspaces projects task navigation rows and keeps an empty result as an array.
func mapReviewWorkspaces(input []ReviewWorkspace) []webapi.WebReviewWorkspace {
	workspaces := make([]webapi.WebReviewWorkspace, len(input))
	for i := range input {
		w := &input[i]
		var problem *webapi.WebReviewProblem
		if w.Err != nil {
			code, _ := reviewCode(w.Err)
			problem = &webapi.WebReviewProblem{
				Code:  webapi.WebReviewProblemCode(code),
				Error: w.Err.Error(),
			}
		}
		workspaces[i] = webapi.WebReviewWorkspace{
			SessionId:    w.SessionID.ToPointer(),
			PhysicalCwd:  w.PhysicalCWD,
			Root:         w.Root.ToPointer(),
			Branch:       w.Branch.ToPointer(),
			SessionCount: mo.TupleToOption(apiCount(w.SessionCount), w.SessionCount > 0).ToPointer(),
			Shared:       w.Shared,
			Problem:      problem,
		}
	}
	return workspaces
}

// mapChanges maps local and optional history results to the shared response.
func mapChanges(v Changes) webapi.WebChanges {
	var state *webapi.WebGitCheckoutState
	if gitState, ok := v.GitState.Get(); ok {
		state = new(mapGitCheckoutState(gitState))
	}
	var committed *webapi.WebCommittedChanges
	if comparison, ok := v.Committed.Get(); ok {
		committed = new(mapCommittedChanges(comparison))
	}
	var recent *[]webapi.WebGitCommitSummary
	if commits, ok := v.RecentCommits.Get(); ok {
		recent = new(lo.Map(commits, mapGitCommitSummary))
	}
	var selected *webapi.WebGitCommitDetail
	if commit, ok := v.SelectedCommit.Get(); ok {
		selected = new(mapGitCommitDetail(commit))
	}
	return webapi.WebChanges{
		HostUser:        v.HostUser.ToPointer(),
		Root:            v.Root,
		RootBranch:      v.RootBranch.ToPointer(),
		RootPath:        optionalStringPtr(v.RootPath),
		Branch:          v.Branch.ToPointer(),
		Unborn:          v.Unborn,
		Restricted:      v.Restricted,
		Files:           lo.Map(v.Files, func(f review.Change, _ int) webapi.WebChange { return mapChange(f) }),
		Workspaces:      mapReviewWorkspaces(v.Workspaces),
		InitialGitError: v.InitialGitError.ToPointer(),
		ProjectKey:      v.ProjectKey.ToPointer(),
		GitState:        state,
		Committed:       committed,
		RecentCommits:   recent,
		SelectedCommit:  selected,
	}
}

// changesError retains any checkout navigation or root diagnostics from a partial response.
func changesError(v Changes, err error) (detail webapi.WebReviewError, status int) {
	detail, status = reviewError(err)
	if len(v.Workspaces) != 0 {
		detail.Workspaces = new(mapReviewWorkspaces(v.Workspaces))
	}
	detail.InitialGitError = v.InitialGitError.ToPointer()
	detail.RootBranch, detail.RootPath = v.RootBranch.ToPointer(), optionalStringPtr(v.RootPath)
	return detail, status
}

// GetDiff rechecks membership and the checkout before serving either patch.
func (s *Service) GetDiff(ctx context.Context, req webapi.GetDiffRequestObject) (webapi.GetDiffResponseObject, error) {
	p := req.Params
	target := reviewTarget(req.Id, p.SessionId)
	diff, err := readGitProjection(ctx, s, lo.FromPtr(p.Automatic), automaticTarget(target, MonitorGit),
		automaticTaskDiff, req, func(job context.Context) (ReviewDiff, error) {
			return s.reviewer.Diff(job, target, p.Root, p.Path, gitops.DiffLayer(lo.FromPtr(p.Layer)),
				mo.PointerToOption(p.Base), mo.PointerToOption(p.Commit))
		})
	if err == nil {
		return webapi.GetDiff200JSONResponse(mapReviewDiff(diff)), nil
	}
	if invalidDiffRequest(err) {
		return webapi.GetDiff400JSONResponse{Error: err.Error()}, nil
	}
	detail, status := reviewError(err)
	switch status {
	case http.StatusNotFound:
		return webapi.GetDiff404JSONResponse(detail), nil
	case http.StatusForbidden:
		return webapi.GetDiff403JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.GetDiff409JSONResponse(detail), nil
	case http.StatusUnprocessableEntity:
		return webapi.GetDiff422JSONResponse(detail), nil
	case http.StatusServiceUnavailable:
		return webapi.GetDiff503JSONResponse(detail), nil
	default:
		return webapi.GetDiff500JSONResponse(detail), nil
	}
}

// mapReviewDiff projects bounded layer-exact diff sections into the Web API contract.
func mapReviewDiff(diff ReviewDiff) webapi.WebDiff {
	var committedLayer *webapi.WebChangeLayer
	if layer, ok := diff.CommittedLayer.Get(); ok {
		committedLayer = new(mapLayer(layer))
	}
	sections := make([]webapi.WebDiffSection, len(diff.Sections))
	for i := range diff.Sections {
		sections[i] = mapReviewDiffSection(diff.Sections[i])
	}
	return webapi.WebDiff{
		File:           mapChange(diff.File),
		Sections:       sections,
		CommittedLayer: committedLayer,
	}
}

// mapReviewDiffSection projects one comparison section while preserving empty strings distinct from absent fields.
func mapReviewDiffSection(sec ReviewDiffSection) webapi.WebDiffSection {
	s := sec.Section
	return webapi.WebDiffSection{
		Section:      webapi.WebDiffSectionLayer(s.Layer),
		Kind:         webapi.WebDiffSectionKind(s.Kind),
		Editable:     sec.Editable,
		OldName:      s.OldName.ToPointer(),
		NewName:      s.NewName.ToPointer(),
		OldContent:   s.OldContent.ToPointer(),
		NewContent:   s.NewContent.ToPointer(),
		ContentHash:  sec.ContentHash.ToPointer(),
		MetadataNote: s.MetadataNote.ToPointer(),
		PlainPatch:   s.PlainPatch.ToPointer(),
		Diagnostic:   s.Diagnostic.ToPointer(),
	}
}

// invalidDiffRequest distinguishes malformed inputs from a comparison that went stale.
func invalidDiffRequest(err error) bool {
	return !errors.Is(err, review.ErrStale) && (errors.Is(err, gitops.ErrInvalidRef) ||
		errors.Is(err, gitops.ErrInvalidPath) || errors.Is(err, workspace.ErrInvalidRequest))
}

// mapChange converts a domain Git change entry into its Web API model.
func mapChange(f review.Change) webapi.WebChange {
	return webapi.WebChange{
		Path:       f.Path,
		Original:   f.Original.ToPointer(),
		Index:      mapLayer(f.Index),
		Worktree:   mapLayer(f.Worktree),
		Preview:    webapi.WebChangePreview(f.Preview),
		Diagnostic: optionalStringPtr(f.Diagnostic),
	}
}

// mapLayer converts a staged or worktree change layer into its Web API model.
func mapLayer(layer review.Layer) webapi.WebChangeLayer {
	var counts *webapi.WebLineCounts
	if lines, ok := layer.Lines.Get(); ok {
		counts = new(webapi.WebLineCounts(lines))
	}
	return webapi.WebChangeLayer{
		Status: layer.Status,
		Lines:  counts,
	}
}

// reviewError maps a review error to its Web API detail and HTTP status code.
func reviewError(err error) (detail webapi.WebReviewError, status int) {
	code, status := reviewCode(err)
	return webapi.WebReviewError{
		Code:            code,
		Error:           checkoutDiagnostic(err),
		Workspaces:      nil,
		InitialGitError: nil,
		RootBranch:      nil,
		RootPath:        nil,
	}, status
}

// reviewCode maps known review domain errors to machine-readable codes and HTTP statuses.
func reviewCode(err error) (code webapi.WebReviewErrorCode, status int) {
	switch {
	case errors.Is(err, ErrUnknownProject), errors.Is(err, workspace.ErrProjectNotFound):
		return webapi.WebReviewErrorCodeUnknownProject, http.StatusNotFound
	case errors.Is(err, ErrUnknownWorktree), errors.Is(err, workspace.ErrWorktreeNotFound):
		return webapi.WebReviewErrorCodeUnknownWorktree, http.StatusNotFound
	case errors.Is(err, review.ErrUnknownTask), errors.Is(err, ErrUnknownTask), errors.Is(err, chat.ErrUnknown):
		return webapi.WebReviewErrorCodeUnknownTask, http.StatusNotFound
	case errors.Is(err, review.ErrUnknownSession), errors.Is(err, ErrUnknownSession):
		return webapi.WebReviewErrorCodeUnknownSession, http.StatusNotFound
	case errors.Is(err, review.ErrProtected):
		return webapi.WebReviewErrorCodeProtected, http.StatusForbidden
	case errors.Is(err, review.ErrStale), errors.Is(err, workspace.ErrStaleCheckout):
		return webapi.WebReviewErrorCodeStale, http.StatusConflict
	case errors.Is(err, review.ErrUnknownDirectory), errors.Is(err, workspace.ErrNoWorkingDirectory):
		return webapi.WebReviewErrorCodeUnknownDirectory, http.StatusUnprocessableEntity
	case errors.Is(err, review.ErrMissingDirectory), errors.Is(err, workspace.ErrMissingWorkingDirectory):
		return webapi.WebReviewErrorCodeMissingDirectory, http.StatusUnprocessableEntity
	case errors.Is(err, review.ErrNotRepository):
		return webapi.WebReviewErrorCodeNotRepository, http.StatusUnprocessableEntity
	case errors.Is(err, review.ErrGitUnavailable):
		return webapi.WebReviewErrorCodeGitUnavailable, http.StatusServiceUnavailable
	default:
		return webapi.WebReviewErrorCodeReadError, http.StatusInternalServerError
	}
}
