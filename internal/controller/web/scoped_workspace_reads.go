package web

import (
	"context"
	"errors"
	"net/http"

	"github.com/n-r-w/subfleet/internal/domain/workspace"

	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
)

// CheckoutStatusUsecase reads one verified project checkout independently of its roster.
type CheckoutStatusUsecase interface {
	// CheckoutStatus reads the current state of the main or selected linked checkout.
	CheckoutStatus(context.Context, string, mo.Option[string], mo.Option[string]) (WorktreeView, error)
}

// CheckoutObservationUsecase reads only the association selected by the task or member.
type CheckoutObservationUsecase interface {
	// CheckoutObservation returns availability and branch facts without a timeline or fleet read.
	CheckoutObservation(context.Context, string, mo.Option[string]) (TaskWorktree, error)
}

// FileDecorationsUsecase reads Git indicators for authorized visible paths.
type FileDecorationsUsecase interface {
	// FileDecorations validates paths against the target's Files policy before Git classification.
	FileDecorations(context.Context, FileBrowserTarget, []string) (FileDecorations, error)
}

// FileDecorations contains keyed Git indicators for admitted Files paths.
type FileDecorations struct {
	// Entries contains only admitted paths in Git worktrees.
	Entries map[string]FileDecoration
	// Restricted indicates that host policy withheld part of the result.
	Restricted bool
	// Error preserves diagnostics for a failed decoration read without suppressing membership.
	Error string
}

// FileDecoration describes independent ignore and Git status on a visible path.
type FileDecoration struct {
	// Status is the strongest file marker for the path.
	Status string
	// FolderStatus derives from the strongest changed descendant of a directory.
	FolderStatus string
	// Ignored reports whether the admitted path is ignored and not tracked.
	Ignored bool
}

// mapFileDecorations converts admitted display facts to their HTTP representation.
func mapFileDecorations(v FileDecorations) webapi.WebFileDecorations {
	entries := make(map[string]webapi.WebFileDecoration, len(v.Entries))
	for path, item := range v.Entries {
		entries[path] = webapi.WebFileDecoration{
			Status: mo.TupleToOption(webapi.WebFileDecorationStatus(item.Status), item.Status != "").ToPointer(),
			FolderStatus: mo.TupleToOption(webapi.WebFolderDecorationStatus(item.FolderStatus), item.FolderStatus != "").
				ToPointer(),
			Ignored: lo.EmptyableToPtr(item.Ignored),
		}
	}
	return webapi.WebFileDecorations{
		Entries:    entries,
		Restricted: lo.EmptyableToPtr(v.Restricted),
		Error:      optionalStringPtr(v.Error),
	}
}

// maxDecorationPaths is the maximum visible-path batch accepted by a decoration read.
const maxDecorationPaths = 512

// GetCheckoutStatus reads one verified checkout without loading sibling statuses or counts.
func (s *Service) GetCheckoutStatus(ctx context.Context, req webapi.GetCheckoutStatusRequestObject) (
	webapi.GetCheckoutStatusResponseObject, error,
) {
	selection, err := projectReviewTarget(req.ProjectKey, req.Params.WorktreeId, req.Params.WorktreePath)
	if err != nil {
		detail, _ := workspaceProblem(errors.Join(workspace.ErrInvalidRequest, err))
		return webapi.GetCheckoutStatus400JSONResponse(detail), nil
	}
	target := automaticTarget(selection, MonitorRow)
	v, err := readGitProjection(ctx, s, lo.FromPtr(req.Params.Automatic), target,
		automaticCheckoutStatus, req, func(job context.Context) (WorktreeView, error) {
			return s.projects.CheckoutStatus(job, req.ProjectKey, selection.WorktreeID, selection.WorktreePath)
		})
	if err == nil {
		return webapi.GetCheckoutStatus200JSONResponse(mapWorktree(v)), nil
	}
	detail, status := workspaceProblem(err)
	switch status {
	case http.StatusForbidden:
		return webapi.GetCheckoutStatus403JSONResponse(detail), nil
	case http.StatusUnprocessableEntity:
		return webapi.GetCheckoutStatus422JSONResponse(detail), nil
	case http.StatusBadRequest:
		return webapi.GetCheckoutStatus400JSONResponse(detail), nil
	case http.StatusNotFound:
		return webapi.GetCheckoutStatus404JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.GetCheckoutStatus409JSONResponse(detail), nil
	default:
		return webapi.GetCheckoutStatus500JSONResponse(detail), nil
	}
}

// GetCheckoutObservation returns the currently selected task or member checkout.
func (s *Service) GetCheckoutObservation(ctx context.Context, req webapi.GetCheckoutObservationRequestObject) (
	webapi.GetCheckoutObservationResponseObject, error,
) {
	target := automaticTarget(reviewTarget(req.Id, req.Params.SessionId), MonitorGit)
	v, err := readGitProjection(ctx, s, lo.FromPtr(req.Params.Automatic), target,
		automaticCheckoutObservation, req, func(job context.Context) (TaskWorktree, error) {
			return s.monitor.CheckoutObservation(job, req.Id, mo.PointerToOption(req.Params.SessionId))
		})
	if err == nil {
		return webapi.GetCheckoutObservation200JSONResponse(*mapTaskWorktree(mo.Some(v))), nil
	}
	detail, status := reviewError(err)
	switch status {
	case http.StatusNotFound:
		return webapi.GetCheckoutObservation404JSONResponse(detail), nil
	case http.StatusForbidden:
		return webapi.GetCheckoutObservation403JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.GetCheckoutObservation409JSONResponse(detail), nil
	case http.StatusUnprocessableEntity:
		return webapi.GetCheckoutObservation422JSONResponse(detail), nil
	case http.StatusServiceUnavailable:
		return webapi.GetCheckoutObservation503JSONResponse(detail), nil
	default:
		return webapi.GetCheckoutObservation500JSONResponse(detail), nil
	}
}

// GetTaskFileDecorations reads Git decoration for the selected task Files root.
func (s *Service) GetTaskFileDecorations(ctx context.Context, req webapi.GetTaskFileDecorationsRequestObject) (
	webapi.GetTaskFileDecorationsResponseObject, error,
) {
	if !validDecorationBatch(req.Body) {
		return webapi.GetTaskFileDecorations400JSONResponse{Error: browserPathDiagnostic(ErrBrowserInvalidInput)}, nil
	}
	target, err := browserTarget(taskReviewTarget(req.Id, req.Params.SessionId, req.Params.WorktreePath))
	if err != nil {
		//nolint:nilerr // Errors are returned in the generated HTTP response.
		return webapi.GetTaskFileDecorations400JSONResponse{Error: err.Error()}, nil
	}
	v, err := readGitProjection(ctx, s, lo.FromPtr(req.Params.Automatic), fileDecorationTarget(target),
		automaticTaskDecorations, req, func(job context.Context) (FileDecorations, error) {
			return s.fileBrowser.FileDecorations(job, target, req.Body.Paths)
		})
	if err == nil {
		return webapi.GetTaskFileDecorations200JSONResponse(mapFileDecorations(v)), nil
	}
	detailStatus, detail := browserError(err)
	switch detailStatus {
	case http.StatusBadRequest:
		return webapi.GetTaskFileDecorations400JSONResponse{Error: detail.Error}, nil
	case http.StatusForbidden:
		return webapi.GetTaskFileDecorations403JSONResponse(detail), nil
	case http.StatusNotFound:
		return webapi.GetTaskFileDecorations404JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.GetTaskFileDecorations409JSONResponse(detail), nil
	case http.StatusUnprocessableEntity:
		return webapi.GetTaskFileDecorations422JSONResponse(detail), nil
	default:
		return webapi.GetTaskFileDecorations500JSONResponse(detail), nil
	}
}

// GetProjectFileDecorations reads Git decoration in the selected project checkout.
func (s *Service) GetProjectFileDecorations(ctx context.Context, req webapi.GetProjectFileDecorationsRequestObject) (
	webapi.GetProjectFileDecorationsResponseObject, error,
) {
	target, err := browserTarget(projectReviewTarget(req.ProjectKey, req.Params.WorktreeId, req.Params.WorktreePath))
	if err != nil {
		//nolint:nilerr // Errors are returned in the generated HTTP response.
		return webapi.GetProjectFileDecorations400JSONResponse{Error: err.Error()}, nil
	}
	if !validDecorationBatch(req.Body) {
		return webapi.GetProjectFileDecorations400JSONResponse{
			Error: browserPathDiagnostic(ErrBrowserInvalidInput),
		}, nil
	}
	v, err := readGitProjection(ctx, s, lo.FromPtr(req.Params.Automatic), fileDecorationTarget(target),
		automaticProjectDecorations, req, func(job context.Context) (FileDecorations, error) {
			return s.fileBrowser.FileDecorations(job, target, req.Body.Paths)
		})
	if err == nil {
		return webapi.GetProjectFileDecorations200JSONResponse(mapFileDecorations(v)), nil
	}
	status, detail := browserError(err)
	switch status {
	case http.StatusBadRequest:
		return webapi.GetProjectFileDecorations400JSONResponse{Error: detail.Error}, nil
	case http.StatusForbidden:
		return webapi.GetProjectFileDecorations403JSONResponse(detail), nil
	case http.StatusNotFound:
		return webapi.GetProjectFileDecorations404JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.GetProjectFileDecorations409JSONResponse(detail), nil
	case http.StatusUnprocessableEntity:
		return webapi.GetProjectFileDecorations422JSONResponse(detail), nil
	default:
		return webapi.GetProjectFileDecorations500JSONResponse(detail), nil
	}
}

// validDecorationBatch rejects missing paths and oversized batches before Git scheduling.
func validDecorationBatch(body *webapi.WebFileDecorationRequest) bool {
	return body != nil && body.Paths != nil && len(body.Paths) <= maxDecorationPaths
}
