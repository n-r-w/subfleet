package web

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/samber/lo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// taskTerminalTarget validates the task path and optional session selector.
func taskTerminalTarget(id string, session *string) (ReviewTarget, error) {
	if strings.TrimSpace(id) == "" {
		return ReviewTarget{}, errors.New("task ID must not be blank")
	}
	if session != nil && strings.TrimSpace(*session) == "" {
		return ReviewTarget{}, errors.New("session ID must not be blank")
	}
	return reviewTarget(id, session), nil
}

// ListWebTerminals returns the currently known tabs for the requested scope.
func (s *Service) ListWebTerminals(
	ctx context.Context,
	req webapi.ListWebTerminalsRequestObject,
) (webapi.ListWebTerminalsResponseObject, error) {
	target, err := taskTerminalTarget(req.Id, req.Params.SessionId)
	if err != nil {
		//nolint:nilerr // Errors are returned in the generated HTTP response.
		return webapi.ListWebTerminals400JSONResponse{Error: err.Error()}, nil
	}
	list, err := s.terminals.ListTerminals(ctx, target)
	if err != nil {
		detail, status := terminalFailure(err)
		if status == http.StatusNotFound {
			return webapi.ListWebTerminals404JSONResponse(detail), nil
		}
		return webapi.ListWebTerminals500JSONResponse{Error: err.Error()}, nil
	}
	return webapi.ListWebTerminals200JSONResponse(webTerminalList(list)), nil
}

// webTerminalList keeps retained tabs discoverable independently of launch eligibility.
func webTerminalList(list TerminalList) webapi.WebTerminalListResponse {
	var launchError *webapi.WebTerminalError
	if list.LaunchError != nil {
		detail, status := terminalFailure(list.LaunchError)
		// Preserve discovery of retained tabs even when live checkout verification returns an unclassified failure.
		if status == http.StatusInternalServerError {
			detail.Code = webapi.WebTerminalErrorCodeLaunchUnavailable
		}
		launchError = &detail
	}
	sessions := make([]webapi.WebTerminalSession, 0, len(list.Sessions))
	for i := range list.Sessions {
		sessions = append(sessions, webTerminalSession(list.Sessions[i]))
	}
	return webapi.WebTerminalListResponse{
		Cwd:         list.CWD.ToPointer(),
		LaunchError: launchError,
		Sessions:    sessions,
	}
}

// CreateWebTerminal starts one shell for the requested scope.
func (s *Service) CreateWebTerminal(
	ctx context.Context,
	req webapi.CreateWebTerminalRequestObject,
) (webapi.CreateWebTerminalResponseObject, error) {
	if req.Body == nil {
		detail, _ := terminalFailure(ErrTerminalInvalidInput)
		return webapi.CreateWebTerminal422JSONResponse(detail), nil
	}
	target, err := taskTerminalTarget(req.Id, req.Body.SessionId)
	if err != nil {
		//nolint:nilerr // Errors are returned in the generated HTTP response.
		return webapi.CreateWebTerminal400JSONResponse{Error: err.Error()}, nil
	}
	cmd := CreateTerminalRequest{
		Target: target,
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
		Title:     session.Title,
	}
}

// terminalFailure pairs public terminal errors with their HTTP status without classifying unexpected failures.
func terminalFailure(err error) (detail webapi.WebTerminalError, status int) {
	var code webapi.WebTerminalErrorCode
	switch {
	case errors.Is(err, ErrUnknownTask), errors.Is(err, chat.ErrUnknown):
		code, status = webapi.WebTerminalErrorCodeUnknownTask, http.StatusNotFound
	case errors.Is(err, ErrUnknownSession):
		code, status = webapi.WebTerminalErrorCodeUnknownSession, http.StatusNotFound
	case errors.Is(err, ErrUnknownProject):
		code, status = webapi.WebTerminalErrorCodeUnknownProject, http.StatusNotFound
	case errors.Is(err, ErrUnknownWorktree):
		code, status = webapi.WebTerminalErrorCodeUnknownWorktree, http.StatusNotFound
	case errors.Is(err, ErrUnknownTerminal):
		code, status = webapi.WebTerminalErrorCodeUnknownTerminal, http.StatusNotFound
	case errors.Is(err, workspace.ErrNoWorkingDirectory):
		code, status = webapi.WebTerminalErrorCodeNoWorkingDirectory, http.StatusUnprocessableEntity
	case errors.Is(err, workspace.ErrMissingWorkingDirectory):
		code, status = webapi.WebTerminalErrorCodeMissingDirectory, http.StatusUnprocessableEntity
	case errors.Is(err, workspace.ErrStaleCheckout):
		code, status = webapi.WebTerminalErrorCodeStaleCheckout, http.StatusConflict
	case errors.Is(err, workspace.ErrWorkingDirectoryProtected):
		code, status = webapi.WebTerminalErrorCodeProtectedPath, http.StatusForbidden
	case errors.Is(err, ErrTerminalLaunchGuarded):
		code, status = webapi.WebTerminalErrorCodeLaunchUnavailable, http.StatusConflict
	case errors.Is(err, ErrTerminalLimit):
		code, status = webapi.WebTerminalErrorCodeLimitReached, http.StatusConflict
	case errors.Is(err, ErrTerminalInvalidInput):
		code, status = webapi.WebTerminalErrorCodeInvalidInput, http.StatusUnprocessableEntity
	default:
		status = http.StatusInternalServerError
	}
	return webapi.WebTerminalError{
		Code:  code,
		Error: browserPathDiagnostic(err),
	}, status
}
