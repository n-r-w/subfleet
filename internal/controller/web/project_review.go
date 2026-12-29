package web

import (
	"context"
	"net/http"
	"strings"

	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/gitops"
)

// GetProjectChanges reports changes in one registered checkout.
func (s *Service) GetProjectChanges(
	ctx context.Context,
	req webapi.GetProjectChangesRequestObject,
) (webapi.GetProjectChangesResponseObject, error) {
	target, err := projectReviewTarget(req.ProjectKey, req.Params.WorktreeId)
	if err != nil {
		//nolint:nilerr // Errors are returned in the generated HTTP response.
		return webapi.GetProjectChanges400JSONResponse{Error: err.Error()}, nil
	}
	v, err := readGitProjection(ctx, s, lo.FromPtr(req.Params.Automatic), automaticTarget(target, MonitorGit),
		automaticProjectChanges, req, func(job context.Context) (Changes, error) {
			return s.reviewer.Changes(job, target, mo.PointerToOption(req.Params.Base),
				mo.PointerToOption(req.Params.Commit), false)
		})
	if err == nil {
		return webapi.GetProjectChanges200JSONResponse(mapChanges(v)), nil
	}
	detail, status := changesError(v, err)
	switch status {
	case http.StatusNotFound:
		return webapi.GetProjectChanges404JSONResponse(detail), nil
	case http.StatusForbidden:
		return webapi.GetProjectChanges403JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.GetProjectChanges409JSONResponse(detail), nil
	case http.StatusUnprocessableEntity:
		return webapi.GetProjectChanges422JSONResponse(detail), nil
	case http.StatusServiceUnavailable:
		return webapi.GetProjectChanges503JSONResponse(detail), nil
	default:
		return webapi.GetProjectChanges500JSONResponse(detail), nil
	}
}

// GetProjectDiff verifies the selected project checkout before serving either patch.
func (s *Service) GetProjectDiff(
	ctx context.Context,
	req webapi.GetProjectDiffRequestObject,
) (webapi.GetProjectDiffResponseObject, error) {
	p := req.Params
	target, err := projectReviewTarget(req.ProjectKey, p.WorktreeId)
	if err != nil {
		//nolint:nilerr // Errors are returned in the generated HTTP response.
		return webapi.GetProjectDiff400JSONResponse{Error: err.Error()}, nil
	}
	if strings.TrimSpace(p.Root) == "" || p.Path == "" {
		const invalidDiffTarget = "root and path must not be empty"
		return webapi.GetProjectDiff400JSONResponse{Error: invalidDiffTarget}, nil
	}
	diff, err := readGitProjection(ctx, s, lo.FromPtr(p.Automatic), automaticTarget(target, MonitorGit),
		automaticProjectDiff, req, func(job context.Context) (ReviewDiff, error) {
			return s.reviewer.Diff(job, target, p.Root, p.Path, gitops.DiffLayer(lo.FromPtr(p.Layer)),
				mo.PointerToOption(p.Base), mo.PointerToOption(p.Commit))
		})
	if err == nil {
		return webapi.GetProjectDiff200JSONResponse{
			Body:    mapReviewDiff(diff),
			Headers: webapi.GetProjectDiff200ResponseHeaders{SubfleetPatchVersion: diff.Version},
		}, nil
	}
	if invalidDiffRequest(err) {
		return webapi.GetProjectDiff400JSONResponse{Error: err.Error()}, nil
	}
	detail, status := reviewError(err)
	switch status {
	case http.StatusNotFound:
		return webapi.GetProjectDiff404JSONResponse(detail), nil
	case http.StatusForbidden:
		return webapi.GetProjectDiff403JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.GetProjectDiff409JSONResponse(detail), nil
	case http.StatusUnprocessableEntity:
		return webapi.GetProjectDiff422JSONResponse(detail), nil
	case http.StatusServiceUnavailable:
		return webapi.GetProjectDiff503JSONResponse(detail), nil
	default:
		return webapi.GetProjectDiff500JSONResponse(detail), nil
	}
}
