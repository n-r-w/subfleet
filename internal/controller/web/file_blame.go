package web

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/n-r-w/subfleet/api/operator/webapi"
)

// GetWebFileBlameStatus reports Git eligibility for an authorized file.
func (s *Service) GetWebFileBlameStatus(
	ctx context.Context, req webapi.GetWebFileBlameStatusRequestObject,
) (webapi.GetWebFileBlameStatusResponseObject, error) {
	if req.Token == "" {
		return webapi.GetWebFileBlameStatus400JSONResponse{Error: errMissingToken.Error()}, nil
	}
	view, err := s.files.CheckFileBlameStatus(ctx, req.Token)
	if err == nil {
		return webapi.GetWebFileBlameStatus200JSONResponse{
			Status:  webapi.WebFileBlameStatus(view.Status),
			HeadOid: view.HeadOID.ToPointer(),
		}, nil
	}
	status, detail := fileBlameError(err)
	switch status {
	case http.StatusForbidden:
		return webapi.GetWebFileBlameStatus403JSONResponse(detail), nil
	case http.StatusNotFound:
		return webapi.GetWebFileBlameStatus404JSONResponse(detail), nil
	case http.StatusUnprocessableEntity:
		return webapi.GetWebFileBlameStatus422JSONResponse(detail), nil
	case http.StatusGatewayTimeout:
		return webapi.GetWebFileBlameStatus504JSONResponse(detail), nil
	default:
		return webapi.GetWebFileBlameStatus500JSONResponse(detail), nil
	}
}

// GetWebFileBlame attributes the exact current source of an authorized file.
func (s *Service) GetWebFileBlame(
	ctx context.Context, req webapi.GetWebFileBlameRequestObject,
) (webapi.GetWebFileBlameResponseObject, error) {
	if req.Token == "" {
		return webapi.GetWebFileBlame400JSONResponse{Error: errMissingToken.Error()}, nil
	}
	view, err := s.files.BlameFile(ctx, req.Token)
	if err == nil {
		return webapi.GetWebFileBlame200JSONResponse(fileBlameResponse(view)), nil
	}
	status, detail := fileBlameError(err)
	switch status {
	case http.StatusForbidden:
		return webapi.GetWebFileBlame403JSONResponse(detail), nil
	case http.StatusNotFound:
		return webapi.GetWebFileBlame404JSONResponse(detail), nil
	case http.StatusUnprocessableEntity:
		return webapi.GetWebFileBlame422JSONResponse(detail), nil
	case http.StatusServiceUnavailable:
		return webapi.GetWebFileBlame503JSONResponse(detail), nil
	case http.StatusGatewayTimeout:
		return webapi.GetWebFileBlame504JSONResponse(detail), nil
	default:
		return webapi.GetWebFileBlame500JSONResponse(detail), nil
	}
}

// fileBlameResponse maps verified attribution and always emits arrays, including for empty files.
func fileBlameResponse(view FileBlameView) webapi.WebFileBlameResponse {
	commits := make([]webapi.WebFileBlameCommit, len(view.Commits))
	for i, c := range view.Commits {
		commits[i] = webapi.WebFileBlameCommit{
			Oid:          c.OID,
			ShortOid:     c.ShortOID,
			Author:       c.Author,
			AuthoredAt:   c.AuthoredAt.Format(time.RFC3339),
			Subject:      c.Subject,
			PreviousPath: c.PreviousPath.ToPointer(),
		}
	}
	// All line numbers are bounded by the maximum inline source size (2 MiB).
	blocks := make([]webapi.WebFileBlameBlock, len(view.Blocks))
	for i, b := range view.Blocks {
		blocks[i] = webapi.WebFileBlameBlock{
			StartLine: int32(b.StartLine), //nolint:gosec // Bounded by inline source size.
			EndLine:   int32(b.EndLine),   //nolint:gosec // Bounded by inline source size.
			CommitOid: b.CommitOID.ToPointer(),
		}
	}
	return webapi.WebFileBlameResponse{
		ContentHash: view.ContentHash,
		LineCount:   int32(view.LineCount), //nolint:gosec // Bounded by inline source size.
		Commits:     commits,
		Blocks:      blocks,
	}
}

// fileBlameError shares grant classification and redaction with file inspection.
func fileBlameError(err error) (int, webapi.WebFileBlameErrorDetail) {
	status, file := fileError(err)
	detail := webapi.WebFileBlameErrorDetail{
		Code:   webapi.WebFileBlameErrorCode(file.Code),
		Error:  file.Error,
		Path:   file.Path,
		Origin: file.Origin,
	}
	if status != http.StatusInternalServerError {
		return status, detail
	}
	switch {
	case errors.Is(err, ErrBlameUnsupportedFile):
		status, detail.Code = http.StatusUnprocessableEntity, webapi.WebFileBlameErrorUnsupportedFile
	case errors.Is(err, ErrBlameIncompatibleContent):
		status, detail.Code = http.StatusUnprocessableEntity, webapi.WebFileBlameErrorIncompatibleContent
	case errors.Is(err, ErrBlameNotInRepository):
		status, detail.Code = http.StatusUnprocessableEntity, webapi.WebFileBlameErrorNotInRepository
	case errors.Is(err, ErrBlameUntracked):
		status, detail.Code = http.StatusUnprocessableEntity, webapi.WebFileBlameErrorUntracked
	case errors.Is(err, ErrBlameNoCommits):
		status, detail.Code = http.StatusUnprocessableEntity, webapi.WebFileBlameErrorNoCommits
	case errors.Is(err, ErrBlameGitUnavailable):
		status, detail.Code = http.StatusServiceUnavailable, webapi.WebFileBlameErrorGitUnavailable
	case errors.Is(err, ErrBlameTimeout), errors.Is(err, context.DeadlineExceeded):
		status, detail.Code = http.StatusGatewayTimeout, webapi.WebFileBlameErrorTimeout
	case errors.Is(err, ErrBlameCommandFailed):
		detail.Code = webapi.WebFileBlameErrorCommandFailed
	}
	return status, detail
}
