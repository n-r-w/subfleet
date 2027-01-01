package web

import (
	"context"
	"errors"
	"net/http"

	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/review"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// GetTaskFileTree lists one directory in the task's project.
func (s *Service) GetTaskFileTree(
	ctx context.Context,
	req webapi.GetTaskFileTreeRequestObject,
) (webapi.GetTaskFileTreeResponseObject, error) {
	target, err := browserTarget(taskReviewTarget(req.Id, req.Params.SessionId, req.Params.WorktreePath))
	if err != nil {
		//nolint:nilerr // Errors are returned in the generated HTTP response.
		return webapi.GetTaskFileTree400JSONResponse{Error: err.Error()}, nil
	}
	v, err := s.fileBrowser.FileTree(ctx, target,
		lo.FromPtr(req.Params.Path),
		lo.FromPtr(req.Params.IncludeIgnored),
		lo.FromPtr(req.Params.MembershipOnly),
	)
	if err == nil {
		return webapi.GetTaskFileTree200JSONResponse{
			RootPath:  v.RootPath,
			Path:      v.Path,
			Entries:   browserEntries(v.Entries),
			Truncated: v.Truncated,
		}, nil
	}
	status, detail := browserError(err)
	switch status {
	case http.StatusBadRequest:
		return webapi.GetTaskFileTree400JSONResponse{Error: detail.Error}, nil
	case http.StatusForbidden:
		return webapi.GetTaskFileTree403JSONResponse(detail), nil
	case http.StatusNotFound:
		return webapi.GetTaskFileTree404JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.GetTaskFileTree409JSONResponse(detail), nil
	case http.StatusUnprocessableEntity:
		return webapi.GetTaskFileTree422JSONResponse(detail), nil
	default:
		return webapi.GetTaskFileTree500JSONResponse(detail), nil
	}
}

// SearchTaskFiles finds files and directories in the task's project.
func (s *Service) SearchTaskFiles(
	ctx context.Context,
	req webapi.SearchTaskFilesRequestObject,
) (webapi.SearchTaskFilesResponseObject, error) {
	target, err := browserTarget(taskReviewTarget(req.Id, req.Params.SessionId, req.Params.WorktreePath))
	if err != nil {
		//nolint:nilerr // Errors are returned in the generated HTTP response.
		return webapi.SearchTaskFiles400JSONResponse{Error: err.Error()}, nil
	}
	v, err := s.fileBrowser.SearchFiles(ctx, target,
		lo.FromPtr(req.Params.Q),
		lo.FromPtr(req.Params.IncludeIgnored),
		lo.FromPtr(req.Params.MembershipOnly),
	)
	if err == nil {
		return webapi.SearchTaskFiles200JSONResponse{
			RootPath:  v.RootPath,
			Entries:   browserEntries(v.Entries),
			Truncated: v.Truncated,
		}, nil
	}
	status, detail := browserError(err)
	switch status {
	case http.StatusBadRequest:
		return webapi.SearchTaskFiles400JSONResponse{Error: detail.Error}, nil
	case http.StatusForbidden:
		return webapi.SearchTaskFiles403JSONResponse(detail), nil
	case http.StatusNotFound:
		return webapi.SearchTaskFiles404JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.SearchTaskFiles409JSONResponse(detail), nil
	case http.StatusUnprocessableEntity:
		return webapi.SearchTaskFiles422JSONResponse(detail), nil
	default:
		return webapi.SearchTaskFiles500JSONResponse(detail), nil
	}
}

// ListHostEntries lists one directory on the daemon host.
func (s *Service) ListHostEntries(
	ctx context.Context,
	req webapi.ListHostEntriesRequestObject,
) (webapi.ListHostEntriesResponseObject, error) {
	p := req.Params
	v, err := s.fileBrowser.ListHostEntries(
		ctx,
		lo.FromPtr(p.Path),
		lo.FromPtr(p.ShowHidden),
		lo.FromPtr(p.DirsOnly),
		mo.PointerToOption(p.Prefix),
	)
	if err == nil {
		return webapi.ListHostEntries200JSONResponse{
			Path:       v.Path,
			ParentPath: v.ParentPath.ToPointer(),
			IsRoot:     v.IsRoot,
			HomePath:   v.HomePath,
			Entries:    browserEntries(v.Entries),
			Truncated:  v.Truncated,
		}, nil
	}
	status, detail := browserError(err)
	switch status {
	case http.StatusBadRequest:
		return webapi.ListHostEntries400JSONResponse{Error: detail.Error}, nil
	case http.StatusForbidden:
		return webapi.ListHostEntries403JSONResponse(detail), nil
	case http.StatusNotFound:
		return webapi.ListHostEntries404JSONResponse(detail), nil
	case http.StatusUnprocessableEntity:
		return webapi.ListHostEntries422JSONResponse(detail), nil
	default:
		return webapi.ListHostEntries500JSONResponse(detail), nil
	}
}

// browserEntries converts browser entries without emitting absent file metadata.
func browserEntries(entries []FileBrowserEntry) []webapi.WebFileBrowserEntry {
	return lo.Map(entries, func(entry FileBrowserEntry, _ int) webapi.WebFileBrowserEntry {
		return webapi.WebFileBrowserEntry{
			AbsPath: entry.AbsPath,
			Ignored: mo.TupleToOption(entry.Ignored, entry.Ignored).ToPointer(),
			Kind:    webapi.WebFileEntryKind(entry.Kind),
			Name:    entry.Name,
			Path:    entry.Path,
			Size:    entry.Size.ToPointer(),
		}
	})
}

// browserError classifies listing and search failures while preserving the operator diagnostic.
func browserError(err error) (int, webapi.WebFileBrowserError) {
	status, code := browserErrorCode(err)
	return status, webapi.WebFileBrowserError{
		Code:  code,
		Error: browserPathDiagnostic(err),
	}
}

// browserErrorCode maps the shared browser errors to their transport outcomes.
func browserErrorCode(err error) (int, webapi.WebFileBrowserErrorCode) {
	err = checkoutFailure(err)
	switch {
	case errors.Is(err, ErrBrowserInvalidInput):
		return http.StatusBadRequest, ""
	case errors.Is(err, ErrUnknownProject), errors.Is(err, workspace.ErrProjectNotFound):
		return http.StatusNotFound, webapi.WebFileBrowserErrorUnknownProject
	case errors.Is(err, ErrUnknownWorktree), errors.Is(err, workspace.ErrWorktreeNotFound):
		return http.StatusNotFound, webapi.WebFileBrowserErrorUnknownWorktree
	case errors.Is(err, ErrUnknownSession):
		return http.StatusNotFound, webapi.WebFileBrowserErrorUnknownSession
	case errors.Is(err, ErrUnknownTask), errors.Is(err, chat.ErrUnknown):
		return http.StatusNotFound, webapi.WebFileBrowserErrorUnknownTask
	case errors.Is(err, ErrBrowserNotFound):
		return http.StatusNotFound, webapi.WebFileBrowserErrorNotFound
	case errors.Is(err, workspace.ErrNoWorkingDirectory):
		return http.StatusUnprocessableEntity, webapi.WebFileBrowserErrorNoWorkingDirectory
	case errors.Is(err, workspace.ErrMissingWorkingDirectory):
		return http.StatusUnprocessableEntity, webapi.WebFileBrowserErrorMissingDirectory
	case errors.Is(err, ErrBrowserNotDirectory):
		return http.StatusUnprocessableEntity, webapi.WebFileBrowserErrorNotDirectory
	case errors.Is(err, workspace.ErrStaleCheckout):
		return http.StatusConflict, webapi.WebFileBrowserErrorStaleCheckout
	case errors.Is(err, ErrBrowserProtectedPath), errors.Is(err, workspace.ErrWorkingDirectoryProtected):
		return http.StatusForbidden, webapi.WebFileBrowserErrorProtectedPath
	case errors.Is(err, ErrBrowserPermissionDenied):
		return http.StatusForbidden, webapi.WebFileBrowserErrorPermissionDenied
	default:
		return http.StatusInternalServerError, webapi.WebFileBrowserErrorInternalError
	}
}

// checkoutFailure translates live repository failures to the shared Files and Terminal vocabulary.
func checkoutFailure(err error) error {
	switch {
	case errors.Is(err, review.ErrUnknownSession):
		return errors.Join(ErrUnknownSession, err)
	case errors.Is(err, review.ErrUnknownTask):
		return errors.Join(ErrUnknownTask, err)
	case errors.Is(err, review.ErrProtected):
		return errors.Join(workspace.ErrWorkingDirectoryProtected, err)
	case errors.Is(err, review.ErrStale),
		errors.Is(err, review.ErrNotRepository),
		errors.Is(err, workspace.ErrNotGitProject):
		return errors.Join(workspace.ErrStaleCheckout, err)
	case errors.Is(err, review.ErrMissingDirectory):
		return errors.Join(workspace.ErrMissingWorkingDirectory, err)
	case errors.Is(err, review.ErrUnknownDirectory):
		return errors.Join(workspace.ErrNoWorkingDirectory, err)
	default:
		return err
	}
}
