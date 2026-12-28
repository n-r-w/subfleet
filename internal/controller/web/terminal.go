package web

import (
	"context"
	"errors"
	"net/http"

	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
)

// ListWebTerminals returns the currently known tabs for the requested scope.
func (s *Service) ListWebTerminals(
	ctx context.Context,
	req webapi.ListWebTerminalsRequestObject,
) (webapi.ListWebTerminalsResponseObject, error) {
	if s.terminals == nil {
		return webapi.ListWebTerminals500JSONResponse(webapi.ErrorDetail{Error: ErrTerminalShutdown.Error()}), nil
	}
	target := TerminalTarget{
		TaskID:    req.Id,
		SessionID: mo.PointerToOption(req.Params.SessionId),
	}
	list, err := s.terminals.ListTerminals(ctx, target)
	if err != nil {
		detail, status := terminalFailure(err)
		if status == http.StatusNotFound {
			return webapi.ListWebTerminals404JSONResponse(detail), nil
		}
		return webapi.ListWebTerminals500JSONResponse{Error: err.Error()}, nil
	}
	var launchError *webapi.WebTerminalError
	if list.LaunchError != nil {
		detail, status := terminalFailure(list.LaunchError)
		// Preserve discovery of retained tabs even when live checkout verification returns an unclassified failure.
		if status == http.StatusInternalServerError {
			detail.Code = webapi.WebTerminalErrorCodeMissingDirectory
		}
		launchError = &detail
	}
	sessions := make([]webapi.WebTerminalSession, 0, len(list.Sessions))
	for i := range list.Sessions {
		sessions = append(sessions, webTerminalSession(list.Sessions[i]))
	}
	return webapi.ListWebTerminals200JSONResponse{
		Cwd:         list.CWD.ToPointer(),
		LaunchError: launchError,
		Sessions:    sessions,
	}, nil
}

// CreateWebTerminal starts one shell for the requested scope.
func (s *Service) CreateWebTerminal(
	ctx context.Context,
	req webapi.CreateWebTerminalRequestObject,
) (webapi.CreateWebTerminalResponseObject, error) {
	if s.terminals == nil {
		return webapi.CreateWebTerminal500JSONResponse(webapi.ErrorDetail{Error: ErrTerminalShutdown.Error()}), nil
	}
	if req.Body == nil {
		detail, _ := terminalFailure(ErrTerminalInvalidInput)
		return webapi.CreateWebTerminal422JSONResponse(detail), nil
	}
	cmd := CreateTerminalRequest{
		Target: TerminalTarget{
			TaskID:    req.Id,
			SessionID: mo.PointerToOption(req.Body.SessionId),
		},
		Size: TerminalSize{
			Cols: lo.FromPtr(req.Body.Cols),
			Rows: lo.FromPtr(req.Body.Rows),
		},
	}
	session, err := s.terminals.CreateTerminal(ctx, cmd)
	if err == nil {
		return webapi.CreateWebTerminal201JSONResponse(webTerminalSession(session)), nil
	}
	detail, status := terminalFailure(err)
	switch status {
	case http.StatusForbidden:
		return webapi.CreateWebTerminal403JSONResponse(detail), nil
	case http.StatusNotFound:
		return webapi.CreateWebTerminal404JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.CreateWebTerminal409JSONResponse(detail), nil
	case http.StatusUnprocessableEntity:
		return webapi.CreateWebTerminal422JSONResponse(detail), nil
	default:
		return webapi.CreateWebTerminal500JSONResponse{Error: err.Error()}, nil
	}
}

// CloseWebTerminal terminates and removes a shell.
func (s *Service) CloseWebTerminal(
	ctx context.Context,
	req webapi.CloseWebTerminalRequestObject,
) (webapi.CloseWebTerminalResponseObject, error) {
	if s.terminals == nil {
		return webapi.CloseWebTerminal500JSONResponse(webapi.ErrorDetail{Error: ErrTerminalShutdown.Error()}), nil
	}
	err := s.terminals.CloseTerminal(ctx, req.Id)
	if err == nil {
		return webapi.CloseWebTerminal204Response{}, nil
	}
	detail, status := terminalFailure(err)
	if status == http.StatusNotFound {
		return webapi.CloseWebTerminal404JSONResponse(detail), nil
	}
	return webapi.CloseWebTerminal500JSONResponse{Error: err.Error()}, nil
}

// webTerminalSession maps terminal metadata to its public representation.
func webTerminalSession(session TerminalSession) webapi.WebTerminalSession {
	var exitCode *int32
	if code, ok := session.ExitCode.Get(); ok {
		exitCode = new(int32(code)) //nolint:gosec // POSIX exit and signal codes are bounded.
	}
	return webapi.WebTerminalSession{
		CreatedAt: session.CreatedAt,
		Cwd:       session.CWD,
		ExitCode:  exitCode,
		Id:        session.ID,
		Shell:     session.Shell,
		Status:    webapi.WebTerminalStatus(session.Status),
		TaskId:    session.TaskID,
		Title:     session.Title,
	}
}

// terminalFailure pairs public terminal errors with their HTTP status without classifying unexpected failures.
func terminalFailure(err error) (detail webapi.WebTerminalError, status int) {
	var code webapi.WebTerminalErrorCode
	switch {
	case errors.Is(err, ErrUnknownTask):
		code, status = webapi.WebTerminalErrorCodeUnknownTask, http.StatusNotFound
	case errors.Is(err, ErrUnknownSession):
		code, status = webapi.WebTerminalErrorCodeUnknownSession, http.StatusNotFound
	case errors.Is(err, ErrUnknownTerminal):
		code, status = webapi.WebTerminalErrorCodeUnknownTerminal, http.StatusNotFound
	case errors.Is(err, ErrBrowserNoWorkingDirectory):
		code, status = webapi.WebTerminalErrorCodeNoWorkingDirectory, http.StatusUnprocessableEntity
	case errors.Is(err, ErrBrowserMissingDirectory):
		code, status = webapi.WebTerminalErrorCodeMissingDirectory, http.StatusUnprocessableEntity
	case errors.Is(err, ErrBrowserStaleCheckout):
		code, status = webapi.WebTerminalErrorCodeStaleCheckout, http.StatusConflict
	case errors.Is(err, ErrBrowserProtectedPath):
		code, status = webapi.WebTerminalErrorCodeProtectedPath, http.StatusForbidden
	case errors.Is(err, ErrTerminalLimit):
		code, status = webapi.WebTerminalErrorCodeLimitReached, http.StatusConflict
	case errors.Is(err, ErrTerminalInvalidInput):
		code, status = webapi.WebTerminalErrorCodeInvalidInput, http.StatusUnprocessableEntity
	default:
		status = http.StatusInternalServerError
	}
	return webapi.WebTerminalError{
		Code:  code,
		Error: err.Error(),
	}, status
}
