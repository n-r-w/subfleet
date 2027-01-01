package web

import (
	"context"
	"net/http"

	"github.com/samber/lo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
)

// GetProjectFileTree lists one directory in the selected project checkout.
func (s *Service) GetProjectFileTree(
	ctx context.Context,
	req webapi.GetProjectFileTreeRequestObject,
) (webapi.GetProjectFileTreeResponseObject, error) {
	target, err := browserTarget(projectReviewTarget(req.ProjectKey, req.Params.WorktreeId, req.Params.WorktreePath))
	if err != nil {
		//nolint:nilerr // Errors are returned in the generated HTTP response.
		return webapi.GetProjectFileTree400JSONResponse{Error: err.Error()}, nil
	}
	v, err := s.fileBrowser.FileTree(
		ctx,
		target,
		lo.FromPtr(req.Params.Path),
		lo.FromPtr(req.Params.IncludeIgnored),
		lo.FromPtr(req.Params.MembershipOnly),
	)
	if err == nil {
		return webapi.GetProjectFileTree200JSONResponse{
			RootPath:  v.RootPath,
			Path:      v.Path,
			Entries:   browserEntries(v.Entries),
			Truncated: v.Truncated,
		}, nil
	}
	status, detail := browserError(err)
	switch status {
	case http.StatusBadRequest:
		return webapi.GetProjectFileTree400JSONResponse{Error: detail.Error}, nil
	case http.StatusForbidden:
		return webapi.GetProjectFileTree403JSONResponse(detail), nil
	case http.StatusNotFound:
		return webapi.GetProjectFileTree404JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.GetProjectFileTree409JSONResponse(detail), nil
	case http.StatusUnprocessableEntity:
		return webapi.GetProjectFileTree422JSONResponse(detail), nil
	default:
		return webapi.GetProjectFileTree500JSONResponse(detail), nil
	}
}

// SearchProjectFiles finds files and directories in the selected project checkout.
func (s *Service) SearchProjectFiles(
	ctx context.Context,
	req webapi.SearchProjectFilesRequestObject,
) (webapi.SearchProjectFilesResponseObject, error) {
	target, err := browserTarget(projectReviewTarget(req.ProjectKey, req.Params.WorktreeId, req.Params.WorktreePath))
	if err != nil {
		//nolint:nilerr // Errors are returned in the generated HTTP response.
		return webapi.SearchProjectFiles400JSONResponse{Error: err.Error()}, nil
	}
	v, err := s.fileBrowser.SearchFiles(
		ctx,
		target,
		lo.FromPtr(req.Params.Q),
		lo.FromPtr(req.Params.IncludeIgnored),
		lo.FromPtr(req.Params.MembershipOnly),
	)
	if err == nil {
		return webapi.SearchProjectFiles200JSONResponse{
			RootPath:  v.RootPath,
			Entries:   browserEntries(v.Entries),
			Truncated: v.Truncated,
		}, nil
	}
	status, detail := browserError(err)
	switch status {
	case http.StatusBadRequest:
		return webapi.SearchProjectFiles400JSONResponse{Error: detail.Error}, nil
	case http.StatusForbidden:
		return webapi.SearchProjectFiles403JSONResponse(detail), nil
	case http.StatusNotFound:
		return webapi.SearchProjectFiles404JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.SearchProjectFiles409JSONResponse(detail), nil
	case http.StatusUnprocessableEntity:
		return webapi.SearchProjectFiles422JSONResponse(detail), nil
	default:
		return webapi.SearchProjectFiles500JSONResponse(detail), nil
	}
}
