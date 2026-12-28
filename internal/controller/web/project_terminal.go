package web

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
)

// projectTerminalTarget validates the project path and optional linked checkout selector.
func projectTerminalTarget(key string, worktree *string) (ReviewTarget, error) {
	if strings.TrimSpace(key) == "" {
		return ReviewTarget{}, errors.New("project key must not be blank")
	}
	if worktree != nil && strings.TrimSpace(*worktree) == "" {
		return ReviewTarget{}, errors.New("worktree ID must not be blank")
	}
	return ReviewTarget{
		Kind:       TargetKindProject,
		TaskID:     "",
		SessionID:  mo.None[string](),
		ProjectKey: key,
		WorktreeID: mo.PointerToOption(worktree),
	}, nil
}

// ListWebProjectTerminals returns tabs for a registered project checkout.
func (s *Service) ListWebProjectTerminals(
	ctx context.Context, req webapi.ListWebProjectTerminalsRequestObject,
) (webapi.ListWebProjectTerminalsResponseObject, error) {
	target, err := projectTerminalTarget(req.ProjectKey, req.Params.WorktreeId)
	if err != nil {
		//nolint:nilerr // Errors are returned in the generated HTTP response.
		return webapi.ListWebProjectTerminals400JSONResponse{Error: err.Error()}, nil
	}
	list, err := s.terminals.ListTerminals(ctx, target)
	if err == nil {
		return webapi.ListWebProjectTerminals200JSONResponse(webTerminalList(list)), nil
	}
	detail, status := terminalFailure(err)
	if status == http.StatusNotFound {
		return webapi.ListWebProjectTerminals404JSONResponse(detail), nil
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
	target, err := projectTerminalTarget(req.ProjectKey, req.Body.WorktreeId)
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
