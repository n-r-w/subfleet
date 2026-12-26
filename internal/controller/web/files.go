package web

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/n-r-w/subfleet/api/operator/webapi"
)

// HTTP routing, header, media type, and Content-Security-Policy constants for file serving.
const (
	filePrefix         = "/api/v1/web/files/"
	tokenParam         = "token"
	fileContentSuffix  = "/content"
	fileContentPattern = "GET " + filePrefix + "{" + tokenParam + "}" + fileContentSuffix
	filePreviewSuffix  = "/preview"
	filePreviewPattern = "GET " + filePrefix + "{" + tokenParam + "}" + filePreviewSuffix
	htmlPreviewCSP     = "sandbox allow-scripts; frame-ancestors 'self'"
	downloadParam      = "download"
	dispositionHeader  = "Content-Disposition"
	attachment         = "attachment"
	inline             = "inline"
	filenameParam      = "filename"
	defaultFilename    = "file"
	binaryMedia        = "application/octet-stream"
	sandboxCSP         = "default-src 'none'; sandbox"
	svgCSP             = "default-src 'none'; img-src 'none'; style-src 'unsafe-inline'; sandbox"
	pdfCSP             = "default-src 'none'; script-src 'none'; style-src 'unsafe-inline'; " +
		"object-src 'self'; frame-ancestors 'none'"
)

// errMissingToken is returned when a file request omits its grant token.
var errMissingToken = errors.New("missing file token")

// fileWriter preserves no-store even when ServeContent drops it on range errors,
// and suppresses generated JSON bodies on HEAD.
type fileWriter struct {
	http.ResponseWriter
	// head suppresses writing response bodies for HEAD requests.
	head bool
}

// Compile-time check that fileWriter implements http.ResponseWriter.
var _ http.ResponseWriter = fileWriter{}

// WriteHeader enforces Cache-Control: no-store before delegating status writing.
func (w fileWriter) WriteHeader(status int) {
	w.Header().Set(cacheControlHeader, cacheNoStore)
	w.ResponseWriter.WriteHeader(status)
}

// Write discards bytes on HEAD requests and otherwise writes through to the wrapped writer.
func (w fileWriter) Write(data []byte) (int, error) {
	if w.head {
		return len(data), nil
	}
	return w.ResponseWriter.Write(data)
}

// GetWebFileAvailability checks candidate links separately from transcript delivery.
func (s *Service) GetWebFileAvailability(
	ctx context.Context,
	req webapi.GetWebFileAvailabilityRequestObject,
) (webapi.GetWebFileAvailabilityResponseObject, error) {
	return webapi.GetWebFileAvailability200JSONResponse(s.files.AvailableFiles(ctx, req.Params.Token)), nil
}

// OpenWebFile inspects a file selected in the browser and issues a task grant.
func (s *Service) OpenWebFile(
	ctx context.Context,
	req webapi.OpenWebFileRequestObject,
) (webapi.OpenWebFileResponseObject, error) {
	if req.Body == nil || !req.Body.Scope.Valid() || strings.TrimSpace(req.Body.TaskId) == "" ||
		req.Body.Path == "" || strings.ContainsRune(req.Body.Path, 0) {
		const invalidRequest = "task_id, a valid scope, and a path are required"
		return webapi.OpenWebFile400JSONResponse{Error: invalidRequest}, nil
	}
	view, err := s.files.OpenBrowserFile(ctx, OpenBrowserFileRequest{
		TaskID: req.Body.TaskId,
		Scope:  OpenFileScope(req.Body.Scope),
		Path:   req.Body.Path,
	})
	if err == nil {
		return webapi.OpenWebFile200JSONResponse(fileResponse(view)), nil
	}
	if errors.Is(err, ErrBrowserInvalidInput) {
		return webapi.OpenWebFile400JSONResponse{Error: err.Error()}, nil
	}
	status, detail := browserOpenError(err)
	switch status {
	case http.StatusNotFound:
		return webapi.OpenWebFile404JSONResponse(detail), nil
	case http.StatusForbidden:
		return webapi.OpenWebFile403JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.OpenWebFile409JSONResponse(detail), nil
	case http.StatusUnprocessableEntity:
		return webapi.OpenWebFile422JSONResponse(detail), nil
	default:
		return webapi.OpenWebFile500JSONResponse(detail), nil
	}
}

// browserOpenError extends token error handling with browser admission failures.
func browserOpenError(err error) (int, webapi.WebFileErrorDetail) {
	status, detail := fileError(err)
	switch {
	case errors.Is(err, ErrUnknownTask):
		status, detail.Code = http.StatusNotFound, webapi.WebFileErrorUnknownTask
	case errors.Is(err, ErrBrowserNoWorkingDirectory):
		status, detail.Code = http.StatusUnprocessableEntity, webapi.WebFileErrorNoWorkingDirectory
	case errors.Is(err, ErrBrowserMissingDirectory):
		status, detail.Code = http.StatusUnprocessableEntity, webapi.WebFileErrorMissingDirectory
	case errors.Is(err, ErrBrowserStaleCheckout):
		status, detail.Code = http.StatusConflict, webapi.WebFileErrorStaleCheckout
	}
	return status, detail
}

// GetWebFile returns metadata and any bounded preview for an existing grant.
func (s *Service) GetWebFile(
	ctx context.Context,
	req webapi.GetWebFileRequestObject,
) (webapi.GetWebFileResponseObject, error) {
	if req.Token == "" {
		return webapi.GetWebFile400JSONResponse{Error: errMissingToken.Error()}, nil
	}
	view, err := s.files.InspectFile(ctx, req.Token)
	if err != nil {
		status, detail := fileError(err)
		switch status {
		case http.StatusNotFound:
			return webapi.GetWebFile404JSONResponse(detail), nil
		case http.StatusForbidden:
			return webapi.GetWebFile403JSONResponse(detail), nil
		case http.StatusUnprocessableEntity:
			return webapi.GetWebFile422JSONResponse(detail), nil
		default:
			return webapi.GetWebFile500JSONResponse(detail), nil
		}
	}
	return webapi.GetWebFile200JSONResponse(fileResponse(view)), nil
}

// fileResponse maps a document obtained through either browser admission or a token.
func fileResponse(view FileInspectView) webapi.WebFileResponse {
	return webapi.WebFileResponse{
		HomePath:          view.HomePath.ToPointer(),
		Token:             view.Token,
		Origin:            mapFileOrigin(view.Origin),
		Name:              view.Name,
		Path:              view.Path,
		Size:              view.Size,
		MediaType:         view.MediaType,
		PreviewKind:       webapi.WebFilePreviewKind(view.PreviewKind),
		Language:          view.Language.ToPointer(),
		Text:              view.Text.ToPointer(),
		PreviewLimitBytes: view.PreviewLimitBytes.ToPointer(),
		FileLinks:         mapFileLinks(view.FileLinks),
	}
}

// mapFileOrigin converts a file grant origin to its Web API representation.
func mapFileOrigin(origin FileOrigin) webapi.WebFileOrigin {
	return webapi.WebFileOrigin{
		Kind: webapi.WebFileOriginKind(origin.Kind),
		Id:   origin.ID,
	}
}

// fileError maps file inspection and open failures to HTTP status codes and error details.
func fileError(err error) (int, webapi.WebFileErrorDetail) {
	if errors.Is(err, ErrFileGrantInvalid) {
		return http.StatusNotFound, webapi.WebFileErrorDetail{
			Code:   webapi.WebFileErrorGrantInvalid,
			Error:  ErrFileGrantInvalid.Error(),
			Path:   nil,
			Origin: nil,
		}
	}
	status := http.StatusInternalServerError
	detail := webapi.WebFileErrorDetail{
		Code:   webapi.WebFileErrorInternalError,
		Error:  err.Error(),
		Path:   nil,
		Origin: nil,
	}
	if failure, ok := errors.AsType[*FileGrantError](err); ok {
		detail.Path = &failure.Path
		detail.Origin = new(mapFileOrigin(failure.Origin))
	}
	switch {
	case errors.Is(err, ErrFileNotFound):
		status, detail.Code = http.StatusNotFound, webapi.WebFileErrorFileNotFound
	case errors.Is(err, ErrFilePermissionDenied):
		status, detail.Code = http.StatusForbidden, webapi.WebFileErrorPermissionDenied
	case errors.Is(err, ErrFileNonRegular):
		status, detail.Code = http.StatusUnprocessableEntity, webapi.WebFileErrorNonRegularFile
	}
	return status, detail
}

// parseDownload parses the optional download query parameter as a boolean flag.
func parseDownload(r *http.Request) (bool, error) {
	v, err := singleParam(r.URL.Query()[downloadParam], downloadParam)
	if err != nil {
		return false, err
	}
	const yes, no, one, zero = "true", "false", "1", "0"
	switch v.OrElse(no) {
	case yes, one:
		return true, nil
	case no, zero:
		return false, nil
	default:
		return false, fmt.Errorf("invalid %s parameter", downloadParam)
	}
}

// serveWebFileContent streams an authorized file inline when safe or as an attachment.
func (s *Service) serveWebFileContent(w http.ResponseWriter, r *http.Request) {
	download, err := parseDownload(r)
	if err != nil {
		writeWebError(r.Context(), w, http.StatusBadRequest, err)
		return
	}
	opened, err := s.files.OpenFile(r.Context(), r.PathValue(tokenParam))
	if err != nil {
		writeFileError(w, r, err)
		return
	}
	defer func() {
		if closeErr := opened.Content.Close(); closeErr != nil {
			const msg = "close streamed file"
			slog.ErrorContext(r.Context(), msg, "error", closeErr)
		}
	}()
	media, disposition, csp := binaryMedia, attachment, sandboxCSP
	if !download {
		switch opened.InlineKind {
		case FileInlineRasterImage:
			media, disposition = opened.MediaType, inline
		case FileInlineSVG:
			media, disposition, csp = opened.MediaType, inline, svgCSP
		case FileInlinePDF:
			media, disposition, csp = opened.MediaType, inline, pdfCSP
		case FileInlineNone: // Other formats always download.
		}
	}
	w.Header().Set(contentTypeHeader, media)
	w.Header().Set(cspHeader, csp)
	w.Header().Set(dispositionHeader, contentDisposition(disposition, opened.Name))
	http.ServeContent(w, r, "", time.Time{}, opened.Content)
}

// serveWebFilePreview serves complete authorized HTML in an opaque-origin sandbox.
func (s *Service) serveWebFilePreview(w http.ResponseWriter, r *http.Request) {
	preview, err := s.files.OpenHTMLPreview(r.Context(), r.PathValue(tokenParam))
	if err != nil {
		switch {
		case errors.Is(err, ErrFilePreviewTooLarge):
			writeWebError(r.Context(), w, http.StatusRequestEntityTooLarge, err)
		case errors.Is(err, ErrFilePreviewUnsupported):
			writeWebError(r.Context(), w, http.StatusUnsupportedMediaType, err)
		default:
			writeFileError(w, r, err)
		}
		return
	}
	w.Header().Set(contentTypeHeader, HTMLPreviewMediaType)
	w.Header().Set(contentLengthHeader, strconv.Itoa(len(preview.Content)))
	w.Header().Set(dispositionHeader, contentDisposition(inline, preview.Name))
	w.Header().Set(cspHeader, htmlPreviewCSP)
	// Preview is a complete validated document, not a byte-range stream.
	w.WriteHeader(http.StatusOK)
	if _, writeErr := w.Write(preview.Content); writeErr != nil {
		const msg = "write HTML preview"
		slog.ErrorContext(r.Context(), msg, "error", writeErr)
	}
}

// writeFileError writes a JSON file error detail unless the request method is HEAD.
func writeFileError(w http.ResponseWriter, r *http.Request, err error) {
	status, detail := fileError(err)
	w.Header().Set(contentTypeHeader, jsonMedia)
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		if writeErr := json.MarshalWrite(w, detail); writeErr != nil {
			const msg = "write file error"
			slog.ErrorContext(r.Context(), msg, "error", writeErr)
		}
	}
}

// contentDisposition formats a safe Content-Disposition header with sanitized filename characters.
func contentDisposition(disposition, name string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '/' || r == '\\' {
			return '_'
		}
		return r
	}, name)
	value := mime.FormatMediaType(disposition, map[string]string{filenameParam: name})
	if value == "" || name == "" {
		return mime.FormatMediaType(disposition, map[string]string{filenameParam: defaultFilename})
	}
	return value
}
