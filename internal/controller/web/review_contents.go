package web

import (
	"context"
	"net/http"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/review"
)

// GetDiffContents reads one versioned task checkout section.
func (s *Service) GetDiffContents(
	ctx context.Context, req webapi.GetDiffContentsRequestObject,
) (webapi.GetDiffContentsResponseObject, error) {
	p := req.Params
	target := reviewTarget(req.Id, p.SessionId)
	layer, section := gitops.DiffLayer(p.Layer), gitops.DiffLayer(p.Section)
	contents, err := s.reviewer.DiffContents(ctx, target, p.Root, p.Path, layer, section,
		mo.PointerToOption(p.Base), mo.PointerToOption(p.Commit), p.SubfleetPatchVersion)
	if err == nil {
		return webapi.GetDiffContents200JSONResponse(mapDiffContents(contents)), nil
	}
	if invalidDiffRequest(err) {
		return webapi.GetDiffContents400JSONResponse{Error: err.Error()}, nil
	}
	detail, status := reviewError(err)
	switch status {
	case http.StatusNotFound:
		return webapi.GetDiffContents404JSONResponse(detail), nil
	case http.StatusForbidden:
		return webapi.GetDiffContents403JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.GetDiffContents409JSONResponse(detail), nil
	case http.StatusUnprocessableEntity:
		return webapi.GetDiffContents422JSONResponse(detail), nil
	case http.StatusServiceUnavailable:
		return webapi.GetDiffContents503JSONResponse(detail), nil
	default:
		return webapi.GetDiffContents500JSONResponse(detail), nil
	}
}

// GetProjectDiffContents reads one versioned project checkout section.
func (s *Service) GetProjectDiffContents(
	ctx context.Context, req webapi.GetProjectDiffContentsRequestObject,
) (webapi.GetProjectDiffContentsResponseObject, error) {
	p := req.Params
	target, err := projectReviewTarget(req.ProjectKey, p.WorktreeId)
	if err != nil {
		//nolint:nilerr // Errors are returned in the generated HTTP response.
		return webapi.GetProjectDiffContents400JSONResponse{Error: err.Error()}, nil
	}
	layer, section := gitops.DiffLayer(p.Layer), gitops.DiffLayer(p.Section)
	contents, err := s.reviewer.DiffContents(ctx, target, p.Root, p.Path, layer, section,
		mo.PointerToOption(p.Base), mo.PointerToOption(p.Commit), p.SubfleetPatchVersion)
	if err == nil {
		return webapi.GetProjectDiffContents200JSONResponse(mapDiffContents(contents)), nil
	}
	if invalidDiffRequest(err) {
		return webapi.GetProjectDiffContents400JSONResponse{Error: err.Error()}, nil
	}
	detail, status := reviewError(err)
	switch status {
	case http.StatusNotFound:
		return webapi.GetProjectDiffContents404JSONResponse(detail), nil
	case http.StatusForbidden:
		return webapi.GetProjectDiffContents403JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.GetProjectDiffContents409JSONResponse(detail), nil
	case http.StatusUnprocessableEntity:
		return webapi.GetProjectDiffContents422JSONResponse(detail), nil
	case http.StatusServiceUnavailable:
		return webapi.GetProjectDiffContents503JSONResponse(detail), nil
	default:
		return webapi.GetProjectDiffContents500JSONResponse(detail), nil
	}
}

// mapDiffContents preserves the difference between absent sides and empty files.
func mapDiffContents(contents review.DiffContents) webapi.WebDiffContents {
	return webapi.WebDiffContents{
		Preview:    webapi.WebDiffContentsPreview(contents.Preview),
		Diagnostic: contents.Diagnostic.ToPointer(),
		OldName:    contents.OldName.ToPointer(),
		OldContent: contents.OldContent.ToPointer(),
		NewName:    contents.NewName.ToPointer(),
		NewContent: contents.NewContent.ToPointer(),
	}
}
