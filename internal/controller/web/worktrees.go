package web

import (
	"context"
	"encoding/json/v2"
	"io"
	"log/slog"
	"net/http"

	"github.com/samber/lo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// ListAllWorktrees lists ready, live checkout choices across projects.
func (s *Service) ListAllWorktrees(
	ctx context.Context,
	_ webapi.ListAllWorktreesRequestObject,
) (webapi.ListAllWorktreesResponseObject, error) {
	values, err := s.projects.ListAllWorktrees(ctx)
	if err == nil {
		return webapi.ListAllWorktrees200JSONResponse(
			lo.Map(values, func(w WorktreeView, _ int) webapi.WebWorktreeChoice { return mapWorktreeChoice(w) }),
		), nil
	}
	detail, _ := workspaceProblem(err)
	return webapi.ListAllWorktrees500JSONResponse(detail), nil
}

// GetProjectWorktrees returns the main checkout and registered worktrees.
func (s *Service) GetProjectWorktrees(
	ctx context.Context,
	req webapi.GetProjectWorktreesRequestObject,
) (webapi.GetProjectWorktreesResponseObject, error) {
	value, err := s.projects.ListProjectWorktrees(ctx, req.ProjectKey, lo.FromPtr(req.Params.IncludeStatus))
	if err == nil {
		return webapi.GetProjectWorktrees200JSONResponse(mapProjectWorktrees(value)), nil
	}
	detail, status := workspaceProblem(err)
	switch status {
	case http.StatusNotFound:
		return webapi.GetProjectWorktrees404JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.GetProjectWorktrees409JSONResponse(detail), nil
	default:
		return webapi.GetProjectWorktrees500JSONResponse(detail), nil
	}
}

// CreateWorktree admits asynchronous worktree provisioning.
func (s *Service) CreateWorktree(
	ctx context.Context,
	req webapi.CreateWorktreeRequestObject,
) (webapi.CreateWorktreeResponseObject, error) {
	value, err := s.projects.StartProvision(ctx, provisionRequest(req.Body))
	if err == nil {
		return webapi.CreateWorktree202JSONResponse(mapProvision(value)), nil
	}
	detail, status := workspaceProblem(err)
	switch status {
	case http.StatusBadRequest:
		return webapi.CreateWorktree400JSONResponse(detail), nil
	case http.StatusForbidden:
		return webapi.CreateWorktree403JSONResponse(detail), nil
	case http.StatusNotFound:
		return webapi.CreateWorktree404JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.CreateWorktree409JSONResponse(detail), nil
	case http.StatusUnprocessableEntity:
		return webapi.CreateWorktree422JSONResponse(detail), nil
	case http.StatusServiceUnavailable:
		return webapi.CreateWorktree503JSONResponse(detail), nil
	default:
		return webapi.CreateWorktree500JSONResponse(detail), nil
	}
}

// GetWorktreeOperation polls compact provisioning progress.
func (s *Service) GetWorktreeOperation(
	ctx context.Context,
	req webapi.GetWorktreeOperationRequestObject,
) (webapi.GetWorktreeOperationResponseObject, error) {
	value, err := s.projects.GetOperation(ctx, req.OperationId)
	if err == nil {
		return webapi.GetWorktreeOperation200JSONResponse(mapProvision(value)), nil
	}
	detail, status := workspaceProblem(err)
	switch status {
	case http.StatusNotFound:
		return webapi.GetWorktreeOperation404JSONResponse(detail), nil
	default:
		return webapi.GetWorktreeOperation500JSONResponse(detail), nil
	}
}

// CancelWorktreeOperation requests cancellation and returns the current operation state.
func (s *Service) CancelWorktreeOperation(
	ctx context.Context,
	req webapi.CancelWorktreeOperationRequestObject,
) (webapi.CancelWorktreeOperationResponseObject, error) {
	value, err := s.projects.CancelOperation(ctx, req.OperationId)
	if err == nil {
		return webapi.CancelWorktreeOperation200JSONResponse(mapProvision(value)), nil
	}
	detail, status := workspaceProblem(err)
	switch status {
	case http.StatusNotFound:
		return webapi.CancelWorktreeOperation404JSONResponse(detail), nil
	default:
		return webapi.CancelWorktreeOperation500JSONResponse(detail), nil
	}
}

// DiscoverExternalWorktrees reports importable linked checkouts.
func (s *Service) DiscoverExternalWorktrees(
	ctx context.Context,
	req webapi.DiscoverExternalWorktreesRequestObject,
) (webapi.DiscoverExternalWorktreesResponseObject, error) {
	values, err := s.projects.DiscoverExternalWorktrees(ctx, req.ProjectKey)
	if err == nil {
		return webapi.DiscoverExternalWorktrees200JSONResponse(mapCandidates(values)), nil
	}
	detail, status := workspaceProblem(err)
	switch status {
	case http.StatusNotFound:
		return webapi.DiscoverExternalWorktrees404JSONResponse(detail), nil
	case http.StatusUnprocessableEntity:
		return webapi.DiscoverExternalWorktrees422JSONResponse(detail), nil
	default:
		return webapi.DiscoverExternalWorktrees500JSONResponse(detail), nil
	}
}

// ImportExternalWorktree registers a linked checkout without changing Git.
func (s *Service) ImportExternalWorktree(
	ctx context.Context,
	req webapi.ImportExternalWorktreeRequestObject,
) (webapi.ImportExternalWorktreeResponseObject, error) {
	value, err := s.projects.ImportExternalWorktree(ctx, req.ProjectKey, req.Body.Path)
	if err == nil {
		views, readErr := s.projects.ListProjectWorktrees(ctx, req.ProjectKey, false)
		err = readErr
		if err == nil {
			for i := range views.Worktrees {
				view := &views.Worktrees[i]
				if view.ID == value.ID {
					return webapi.ImportExternalWorktree201JSONResponse(mapWorktree(*view)), nil
				}
			}
			err = workspace.ErrWorktreeNotFound
		}
	}
	detail, status := workspaceProblem(err)
	switch status {
	case http.StatusBadRequest:
		return webapi.ImportExternalWorktree400JSONResponse(detail), nil
	case http.StatusNotFound:
		return webapi.ImportExternalWorktree404JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.ImportExternalWorktree409JSONResponse(detail), nil
	case http.StatusUnprocessableEntity:
		return webapi.ImportExternalWorktree422JSONResponse(detail), nil
	case http.StatusForbidden:
		return webapi.ImportExternalWorktree403JSONResponse(detail), nil
	default:
		return webapi.ImportExternalWorktree500JSONResponse(detail), nil
	}
}

// ForgetExternalWorktree removes registration without deleting a checkout.
func (s *Service) ForgetExternalWorktree(
	ctx context.Context,
	req webapi.ForgetExternalWorktreeRequestObject,
) (webapi.ForgetExternalWorktreeResponseObject, error) {
	err := s.projects.ForgetExternalWorktree(ctx, req.ProjectKey, req.WorktreeId)
	if err == nil {
		return webapi.ForgetExternalWorktree200JSONResponse(webapi.WebWorktreeForgetResult{
			WorktreeId: req.WorktreeId,
			Forgotten:  true,
		}), nil
	}
	detail, status := workspaceProblem(err)
	switch status {
	case http.StatusNotFound:
		return webapi.ForgetExternalWorktree404JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.ForgetExternalWorktree409JSONResponse(detail), nil
	default:
		return webapi.ForgetExternalWorktree500JSONResponse(detail), nil
	}
}

// RemoveManagedWorktree removes a managed checkout with operator-supplied consent.
func (s *Service) RemoveManagedWorktree(
	ctx context.Context,
	req webapi.RemoveManagedWorktreeRequestObject,
) (webapi.RemoveManagedWorktreeResponseObject, error) {
	value, err := s.projects.RemoveManagedWorktree(ctx, removeRequest(req))
	if err == nil {
		return webapi.RemoveManagedWorktree200JSONResponse(mapRemoval(value)), nil
	}
	detail, status := workspaceProblem(err)
	switch status {
	case http.StatusBadRequest:
		return webapi.RemoveManagedWorktree400JSONResponse(detail), nil
	case http.StatusForbidden:
		return webapi.RemoveManagedWorktree403JSONResponse(detail), nil
	case http.StatusNotFound:
		return webapi.RemoveManagedWorktree404JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.RemoveManagedWorktree409JSONResponse(detail), nil
	case http.StatusServiceUnavailable:
		return webapi.RemoveManagedWorktree503JSONResponse(detail), nil
	default:
		return webapi.RemoveManagedWorktree500JSONResponse(detail), nil
	}
}

// worktreeOperationOutputPattern is the raw HTTP route defined by GetWorktreeOperationOutput.
const worktreeOperationOutputPattern = "GET /api/v1/web/worktree-operations/{operationId}/output"

// serveWorktreeOperationOutput streams the retained diagnostics without buffering or truncation.
func (s *Service) serveWorktreeOperationOutput(w http.ResponseWriter, r *http.Request) {
	output, err := s.projects.OpenOperationOutput(r.PathValue("operationId"))
	if err != nil {
		detail, status := workspaceProblem(err)
		w.Header().Set(contentTypeHeader, jsonMedia)
		w.WriteHeader(status)
		if writeErr := json.MarshalWrite(w, &detail); writeErr != nil {
			slog.WarnContext(r.Context(), "write worktree output error response", "error", writeErr)
		}
		return
	}
	defer func() { _ = output.Close() }()
	const plainText = "text/plain; charset=utf-8"
	w.Header().Set(contentTypeHeader, plainText)
	w.Header().Set(cacheControlHeader, cacheNoStore)
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		if _, copyErr := io.Copy(w, output); copyErr != nil {
			slog.DebugContext(r.Context(), "write worktree operation output", "error", copyErr)
		}
	}
}
