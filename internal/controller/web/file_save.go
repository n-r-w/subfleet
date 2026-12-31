package web

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// Route patterns, body size caps, and validation messages for file save requests.
const (
	saveWebFilePattern         = "PUT /api/v1/web/files/{token}"
	saveTaskDiffFilePattern    = "PUT /api/v1/web/tasks/{id}/diff/file"
	saveProjectDiffFilePattern = "PUT /api/v1/web/projects/{projectKey}/diff/file"
	saveFieldContent           = "content"
	saveFieldExpectedHash      = "expected_hash"
	saveFieldRoot              = "root"
	saveFieldPath              = "path"
	maxSaveRequestBodyBytes    = 16 << 20
	errInvalidSaveBody         = "save body must be a valid UTF-8 JSON object " +
		"with string content and expected_hash"
	errSaveBodyTooLarge         = "save request body exceeds size limit"
	errInvalidFileSaveBody      = "expected_hash is required"
	errInvalidDiffFileSaveBody  = "root, path, and expected_hash must not be empty"
	errUnexpectedWorktreeParam  = "worktree_id is not allowed for task diff saves"
	errUnexpectedSessionParam   = "session_id is not allowed for project diff saves"
	errBlankSessionParam        = "session_id must not be blank"
	fileConflictErrorCodeString = "conflict"
)

// validateSaveBody enforces strict UTF-8 and explicit non-null required string fields on save PUT endpoints
// before generated oapi-codegen JSON binding can coerce missing/null values or replace invalid UTF-8 bytes.
func validateSaveBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var isDiff bool
		switch r.Pattern {
		case saveWebFilePattern:
			isDiff = false
		case saveTaskDiffFilePattern, saveProjectDiffFilePattern:
			isDiff = true
		default:
			next.ServeHTTP(w, r)
			return
		}
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxSaveRequestBodyBytes))
		var limitErr *http.MaxBytesError
		switch {
		case errors.As(err, &limitErr):
			writeFileError(w, r, fmt.Errorf("%s: %w", errSaveBodyTooLarge, ErrFilePayloadTooLarge))
			return
		case err != nil || !validSaveJSONBody(data, isDiff):
			writeWebError(r.Context(), w, http.StatusBadRequest, errors.New(errInvalidSaveBody))
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(data))
		next.ServeHTTP(w, r)
	})
}

// validSaveJSONBody runs one strict encoding/json/v2 preflight check for a JSON object envelope,
// valid UTF-8/surrogates, and explicit non-null required string fields before generated typed binding.
func validSaveJSONBody(data []byte, isDiff bool) bool {
	var fields map[string]jsontext.Value
	if json.Unmarshal(data, &fields) != nil || fields == nil {
		return false
	}
	if !hasJSONStringField(fields, saveFieldContent) || !hasJSONStringField(fields, saveFieldExpectedHash) {
		return false
	}
	if isDiff {
		return hasJSONStringField(fields, saveFieldRoot) && hasJSONStringField(fields, saveFieldPath)
	}
	return true
}

// hasJSONStringField reports whether fields contains an explicit non-null JSON string value for key.
func hasJSONStringField(fields map[string]jsontext.Value, key string) bool {
	raw, ok := fields[key]
	return ok && raw.Kind() == '"'
}

// SaveWebFile validates the save request and conditionally saves UTF-8 text through an active file grant.
func (s *Service) SaveWebFile(
	ctx context.Context,
	req webapi.SaveWebFileRequestObject,
) (webapi.SaveWebFileResponseObject, error) {
	if req.Token == "" {
		return webapi.SaveWebFile400JSONResponse{Error: errMissingToken.Error()}, nil
	}
	if req.Body == nil || strings.TrimSpace(req.Body.ExpectedHash) == "" {
		return webapi.SaveWebFile400JSONResponse{Error: errInvalidFileSaveBody}, nil
	}
	view, err := s.files.SaveFile(ctx, SaveFileCommand{
		Token:        req.Token,
		Content:      req.Body.Content,
		ExpectedHash: req.Body.ExpectedHash,
	})
	if err == nil {
		return webapi.SaveWebFile200JSONResponse(fileResponse(view)), nil
	}
	return saveWebFileErrorResponse(err), nil
}

// saveWebFileErrorResponse translates SaveFile errors into typed SaveWebFile HTTP responses.
func saveWebFileErrorResponse(err error) webapi.SaveWebFileResponseObject {
	if errors.Is(err, ErrFileInvalidContent) || errors.Is(err, ErrBinaryFile) ||
		errors.Is(err, ErrBrowserInvalidInput) {
		return webapi.SaveWebFile400JSONResponse{Error: err.Error()}
	}
	if conflict, ok := errors.AsType[*FileConflictError](err); ok {
		var resp webapi.SaveWebFile409JSONResponse
		if encodeErr := resp.FromWebFileConflictError(mapFileConflict(conflict)); encodeErr != nil {
			return webapi.SaveWebFile500JSONResponse{
				Code:   webapi.WebFileErrorInternalError,
				Error:  encodeErr.Error(),
				Path:   nil,
				Origin: nil,
			}
		}
		return resp
	}
	status, detail := browserOpenError(err)
	switch status {
	case http.StatusForbidden:
		return webapi.SaveWebFile403JSONResponse(detail)
	case http.StatusNotFound:
		return webapi.SaveWebFile404JSONResponse(detail)
	case http.StatusConflict:
		var resp webapi.SaveWebFile409JSONResponse
		if encodeErr := resp.FromWebFileErrorDetail(detail); encodeErr != nil {
			return webapi.SaveWebFile500JSONResponse{
				Code:   webapi.WebFileErrorInternalError,
				Error:  encodeErr.Error(),
				Path:   nil,
				Origin: nil,
			}
		}
		return resp
	case http.StatusRequestEntityTooLarge:
		return webapi.SaveWebFile413JSONResponse(detail)
	case http.StatusUnprocessableEntity:
		return webapi.SaveWebFile422JSONResponse(detail)
	default:
		return webapi.SaveWebFile500JSONResponse(detail)
	}
}

// SaveTaskDiffFile validates the request and saves a working-tree file in a verified task checkout.
func (s *Service) SaveTaskDiffFile(
	ctx context.Context,
	req webapi.SaveTaskDiffFileRequestObject,
) (webapi.SaveTaskDiffFileResponseObject, error) {
	cmd, err := parseTaskDiffSaveRequest(req.Id, req.Body)
	if err != nil {
		//nolint:nilerr // Validation errors are returned in the generated 400 HTTP response.
		return webapi.SaveTaskDiffFile400JSONResponse{Error: err.Error()}, nil
	}
	saved, err := s.reviewer.SaveDiffFile(ctx, cmd)
	if err == nil {
		return webapi.SaveTaskDiffFile200JSONResponse{
			ContentHash: saved.ContentHash,
			Size:        saved.Size,
		}, nil
	}
	return newDiffSaveErrorResponse(err)
}

// SaveProjectDiffFile validates the request and saves a working-tree file in a verified project checkout.
func (s *Service) SaveProjectDiffFile(
	ctx context.Context,
	req webapi.SaveProjectDiffFileRequestObject,
) (webapi.SaveProjectDiffFileResponseObject, error) {
	cmd, err := parseProjectDiffSaveRequest(req.ProjectKey, req.Body)
	if err != nil {
		//nolint:nilerr // Validation errors are returned in the generated 400 HTTP response.
		return webapi.SaveProjectDiffFile400JSONResponse{Error: err.Error()}, nil
	}
	saved, err := s.reviewer.SaveDiffFile(ctx, cmd)
	if err == nil {
		return webapi.SaveProjectDiffFile200JSONResponse{
			ContentHash: saved.ContentHash,
			Size:        saved.Size,
		}, nil
	}
	return newDiffSaveErrorResponse(err)
}

// parseTaskDiffSaveRequest validates the task-scoped working-tree save payload.
func parseTaskDiffSaveRequest(taskID string, body *webapi.WebDiffFileSaveRequest) (SaveDiffFileCommand, error) {
	if err := validateCommonDiffSaveBody(body); err != nil {
		return SaveDiffFileCommand{}, err
	}
	if body.WorktreeId != nil {
		return SaveDiffFileCommand{}, errors.New(errUnexpectedWorktreeParam)
	}
	if body.SessionId != nil && strings.TrimSpace(*body.SessionId) == "" {
		return SaveDiffFileCommand{}, errors.New(errBlankSessionParam)
	}
	return SaveDiffFileCommand{
		Target:       reviewTarget(taskID, body.SessionId),
		ExpectedRoot: body.Root,
		Path:         body.Path,
		Content:      body.Content,
		ExpectedHash: body.ExpectedHash,
	}, nil
}

// parseProjectDiffSaveRequest validates the project-scoped working-tree save payload.
func parseProjectDiffSaveRequest(projectKey string, body *webapi.WebDiffFileSaveRequest) (SaveDiffFileCommand, error) {
	if err := validateCommonDiffSaveBody(body); err != nil {
		return SaveDiffFileCommand{}, err
	}
	if body.SessionId != nil {
		return SaveDiffFileCommand{}, errors.New(errUnexpectedSessionParam)
	}
	target, err := projectReviewTarget(projectKey, body.WorktreeId)
	if err != nil {
		return SaveDiffFileCommand{}, err
	}
	return SaveDiffFileCommand{
		Target:       target,
		ExpectedRoot: body.Root,
		Path:         body.Path,
		Content:      body.Content,
		ExpectedHash: body.ExpectedHash,
	}, nil
}

// validateCommonDiffSaveBody checks required root, path, and expected_hash fields.
func validateCommonDiffSaveBody(body *webapi.WebDiffFileSaveRequest) error {
	if body == nil ||
		strings.TrimSpace(body.Root) == "" ||
		body.Path == "" ||
		strings.ContainsRune(body.Path, 0) ||
		strings.TrimSpace(body.ExpectedHash) == "" {
		return errors.New(errInvalidDiffFileSaveBody)
	}
	return nil
}

// mapFileConflict projects a file hash conflict into its wire payload.
func mapFileConflict(conflict *FileConflictError) webapi.WebFileConflictError {
	return webapi.WebFileConflictError{
		Code:        webapi.WebFileConflictErrorCode(fileConflictErrorCodeString),
		Error:       conflict.Error(),
		CurrentHash: conflict.CurrentHash,
	}
}

// diffSaveErrorResponse writes one schema-typed JSON error payload for task or project diff file saves.
type diffSaveErrorResponse struct {
	status int    // HTTP status code emitted for the failure.
	body   []byte // JSON payload encoded from the matching generated OpenAPI error model.
}

var (
	_ webapi.SaveTaskDiffFileResponseObject    = diffSaveErrorResponse{}
	_ webapi.SaveProjectDiffFileResponseObject = diffSaveErrorResponse{}
)

// newDiffSaveErrorResponse encodes a diff-save failure using its exact generated OpenAPI error struct.
func newDiffSaveErrorResponse(err error) (diffSaveErrorResponse, error) {
	status, payload, marshalErr := encodeDiffFileSaveError(err)
	if marshalErr != nil {
		return diffSaveErrorResponse{}, marshalErr
	}
	return diffSaveErrorResponse{
		status: status,
		body:   payload,
	}, nil
}

// VisitSaveTaskDiffFileResponse writes the encoded error response for SaveTaskDiffFile.
func (r diffSaveErrorResponse) VisitSaveTaskDiffFileResponse(w http.ResponseWriter) error {
	return r.write(w)
}

// VisitSaveProjectDiffFileResponse writes the encoded error response for SaveProjectDiffFile.
func (r diffSaveErrorResponse) VisitSaveProjectDiffFileResponse(w http.ResponseWriter) error {
	return r.write(w)
}

// write sends the JSON content type, HTTP status code, and encoded error body.
func (r diffSaveErrorResponse) write(w http.ResponseWriter) error {
	w.Header().Set(contentTypeHeader, jsonMedia)
	w.WriteHeader(r.status)
	_, err := w.Write(r.body)
	return err
}

// encodeDiffFileSaveError classifies a diff-save failure and marshals the corresponding OpenAPI wire model.
func encodeDiffFileSaveError(err error) (status int, payload []byte, marshalErr error) {
	switch {
	case errors.Is(err, ErrFileInvalidContent),
		errors.Is(err, ErrBinaryFile),
		errors.Is(err, ErrBrowserInvalidInput),
		errors.Is(err, gitops.ErrInvalidPath),
		errors.Is(err, workspace.ErrInvalidRequest):
		payload, marshalErr = json.Marshal(webapi.ErrorDetail{Error: err.Error()})
		return http.StatusBadRequest, payload, marshalErr
	case errors.Is(err, ErrFilePayloadTooLarge),
		errors.Is(err, ErrFileTooLarge),
		errors.Is(err, ErrFileNotFound),
		errors.Is(err, ErrFilePermissionDenied),
		errors.Is(err, ErrFileNonRegular):
		fileStatus, detail := fileError(err)
		payload, marshalErr = json.Marshal(detail)
		return fileStatus, payload, marshalErr
	}
	if conflict, ok := errors.AsType[*FileConflictError](err); ok {
		payload, marshalErr = json.Marshal(mapFileConflict(conflict))
		return http.StatusConflict, payload, marshalErr
	}
	detail, status := reviewError(err)
	if status == http.StatusInternalServerError {
		payload, marshalErr = json.Marshal(webapi.WebFileErrorDetail{
			Code:   webapi.WebFileErrorInternalError,
			Error:  err.Error(),
			Path:   nil,
			Origin: nil,
		})
		return http.StatusInternalServerError, payload, marshalErr
	}
	payload, marshalErr = json.Marshal(detail)
	return status, payload, marshalErr
}
