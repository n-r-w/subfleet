package web

import (
	"context"
	"net/http"

	"github.com/samber/lo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
)

// ListWebProjectTerminals returns tabs for a registered project checkout.
func (s *Service) ListWebProjectTerminals(
	ctx context.Context, req webapi.ListWebProjectTerminalsRequestObject,
) (webapi.ListWebProjectTerminalsResponseObject, error) {
	target, err := projectReviewTarget(req.ProjectKey, req.Params.WorktreeId, req.Params.WorktreePath)
	if err != nil {
		//nolint:nilerr // Errors are returned in the generated HTTP response.
		return webapi.ListWebProjectTerminals400JSONResponse{Error: err.Error()}, nil
	}
	list, err := s.terminals.ListTerminals(ctx, target)
	if err == nil {
		return webapi.ListWebProjectTerminals200JSONResponse(webTerminalList(list)), nil
	}
	detail, status := terminalFailure(err)
	switch status {
	case http.StatusForbidden:
		return webapi.ListWebProjectTerminals403JSONResponse(detail), nil
	case http.StatusNotFound:
		return webapi.ListWebProjectTerminals404JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.ListWebProjectTerminals409JSONResponse(detail), nil
	case http.StatusUnprocessableEntity:
		return webapi.ListWebProjectTerminals422JSONResponse(detail), nil
	}
	return webapi.ListWebProjectTerminals500JSONResponse{Error: err.Error()}, nil
}

// CreateWebProjectTerminal starts a shell in a registered project checkout.
func (s *Service) CreateWebProjectTerminal(
	ctx context.Context, req webapi.CreateWebProjectTerminalRequestObject,
) (webapi.CreateWebProjectTerminalResponseObject, error) {
	if req.Body == nil {
		detail, _ := terminalFailure(ErrTerminalInvalidInput)
		return webapi.CreateWebProjectTerminal422JSONResponse(detail), nil
	}
	target, err := projectReviewTarget(req.ProjectKey, req.Body.WorktreeId, req.Body.WorktreePath)
	if err != nil {
		//nolint:nilerr // Errors are returned in the generated HTTP response.
		return webapi.CreateWebProjectTerminal400JSONResponse{Error: err.Error()}, nil
	}
	session, err := s.terminals.CreateTerminal(ctx, CreateTerminalRequest{
		Target: target,
		Size: TerminalSize{
			Cols: lo.FromPtr(req.Body.Cols),
			Rows: lo.FromPtr(req.Body.Rows),
		},
	})
	if err == nil {
		return webapi.CreateWebProjectTerminal201JSONResponse(webTerminalSession(session)), nil
	}
	detail, status := terminalFailure(err)
	switch status {
	case http.StatusForbidden:
		return webapi.CreateWebProjectTerminal403JSONResponse(detail), nil
	case http.StatusNotFound:
		return webapi.CreateWebProjectTerminal404JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.CreateWebProjectTerminal409JSONResponse(detail), nil
	case http.StatusUnprocessableEntity:
		return webapi.CreateWebProjectTerminal422JSONResponse(detail), nil
	default:
		return webapi.CreateWebProjectTerminal500JSONResponse{Error: err.Error()}, nil
	}
}
