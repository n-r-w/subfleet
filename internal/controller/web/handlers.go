package web

import (
	"context"
	"errors"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
)

// Pagination bounds for timeline and task list endpoints.
const (
	defaultSessionsLimit = 50
	minSessionsLimit     = 1
	maxSessionsLimit     = 200
)

// GetSessionDetail returns full session metadata and a projected transcript page.
func (s *Service) GetSessionDetail(
	ctx context.Context,
	req webapi.GetSessionDetailRequestObject,
) (webapi.GetSessionDetailResponseObject, error) {
	if req.Id == "" {
		return webapi.GetSessionDetail400JSONResponse{Error: "session id is required"}, nil
	}
	page, invalid := parseTimelinePage(
		req.Params.Before,
		req.Params.After,
		req.Params.Seek,
		req.Params.AroundCursor,
		req.Params.Limit,
	)
	if invalid != "" {
		return webapi.GetSessionDetail400JSONResponse{Error: invalid}, nil
	}
	detail, err := s.monitor.GetSessionDetail(ctx, SessionQuery{
		ID:   req.Id,
		Page: page,
	})
	if err != nil {
		if errors.Is(err, ErrUnknownSession) || errors.Is(err, ErrAnchorNotFound) {
			return webapi.GetSessionDetail404JSONResponse{Error: err.Error()}, nil
		}
		return webapi.GetSessionDetail500JSONResponse{Error: err.Error()}, nil
	}
	roles := detail.SubagentRoles
	if roles == nil {
		roles = make(map[string]string)
	}
	return webapi.GetSessionDetail200JSONResponse{
		HomePath:       detail.HomePath.ToPointer(),
		HostUser:       detail.HostUser.ToPointer(),
		Cursor:         detail.Cursor,
		History:        mapSessionHistory(detail.History),
		ProjectKey:     detail.ProjectKey,
		Session:        mapWebSessionDetail(&detail.Session, s.memoryEnabled()),
		LastEventSeq:   detail.LastEventSeq,
		CountBefore:    detail.Position.Before,
		CountWithin:    detail.Position.Within,
		CountAfter:     detail.Position.After,
		HistoryIndices: detail.Position.Indices,
		HasBefore:      detail.HasBefore,
		HasAfter:       detail.HasAfter,
		ActiveTurn:     detail.ActiveTurn.ToPointer(),
		SubagentRoles:  roles,
	}, nil
}

// PostReload triggers daemon configuration reload and maps shutdown/rejection errors.
func (s *Service) PostReload(
	ctx context.Context,
	_ webapi.PostReloadRequestObject,
) (webapi.PostReloadResponseObject, error) {
	warning, err := s.reloader.Reload(ctx)
	if errors.Is(err, policy.ErrReloadClosed) {
		return webapi.PostReload503JSONResponse{Error: err.Error()}, nil
	}
	if err != nil {
		//nolint:nilerr // A typed HTTP error response is returned instead of a transport failure.
		return webapi.PostReload400JSONResponse{Error: err.Error()}, nil
	}
	var message *string
	if warning != nil {
		message = new(warning.Error())
	}
	return webapi.PostReload200JSONResponse{
		Applied: true,
		Warning: message,
	}, nil
}
