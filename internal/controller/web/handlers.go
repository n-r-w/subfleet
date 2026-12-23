package web

import (
	"context"
	"errors"
	"fmt"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// Pagination bounds for session and task list endpoints.
const (
	defaultSessionsLimit = 50
	minSessionsLimit     = 1
	maxSessionsLimit     = 200
)

// GetProjects returns listener metadata and all discovered projects.
func (s *Service) GetProjects(
	ctx context.Context,
	_ webapi.GetProjectsRequestObject,
) (webapi.GetProjectsResponseObject, error) {
	projects, err := s.monitor.ListProjects(ctx)
	if err != nil {
		//nolint:nilerr // A typed HTTP error response is returned instead of a transport failure.
		return webapi.GetProjects500JSONResponse{Error: err.Error()}, nil
	}
	items := make([]webapi.ProjectSummary, 0, len(projects))
	for i := range projects {
		items = append(items, mapProjectSummary(&projects[i]))
	}
	return webapi.GetProjects200JSONResponse{
		WebMode:  webapi.WebMode(s.webMode),
		WebAddr:  s.webAddr,
		Projects: items,
	}, nil
}

// GetProjectSessions validates filter/pagination bounds and returns one paginated project snapshot.
func (s *Service) GetProjectSessions(
	ctx context.Context,
	req webapi.GetProjectSessionsRequestObject,
) (webapi.GetProjectSessionsResponseObject, error) {
	query, validationErr := buildProjectSessionsQuery(req)
	if validationErr != nil {
		//nolint:nilerr // A typed HTTP 400 response is returned instead of a handler failure.
		return webapi.GetProjectSessions400JSONResponse{Error: validationErr.Error()}, nil
	}
	page, err := s.monitor.ListProjectSessions(ctx, query)
	if err != nil {
		if errors.Is(err, ErrUnknownProject) {
			return webapi.GetProjectSessions404JSONResponse{Error: err.Error()}, nil
		}
		return webapi.GetProjectSessions500JSONResponse{Error: err.Error()}, nil
	}
	roles := page.AvailableRoles
	if roles == nil {
		roles = make([]string, 0)
	}
	sessions := make([]webapi.WebSessionSummary, 0, len(page.Sessions))
	for i := range page.Sessions {
		sessions = append(sessions, mapWebSessionSummary(&page.Sessions[i]))
	}
	return webapi.GetProjectSessions200JSONResponse{
		Project: mapProjectSummary(&page.Project),
		Summary: webapi.ProjectSessionsSummary{
			Total:   page.Summary.Total,
			Active:  page.Summary.Active,
			Errored: page.Summary.Errored,
			Faulted: page.Summary.Faulted,
		},
		AvailableRoles: roles,
		Sessions:       sessions,
		TotalMatching:  page.TotalMatching,
		TotalGroups:    page.TotalGroups,
		HasMore:        page.HasMore,
	}, nil
}

// GetSessionDetail returns full session metadata and a projected transcript page.
func (s *Service) GetSessionDetail(
	ctx context.Context,
	req webapi.GetSessionDetailRequestObject,
) (webapi.GetSessionDetailResponseObject, error) {
	if req.Id == "" {
		return webapi.GetSessionDetail400JSONResponse{Error: "session id is required"}, nil
	}
	page, invalid := parseTimelinePage(req.Params.Before, req.Params.After, req.Params.Limit)
	if invalid != "" {
		return webapi.GetSessionDetail400JSONResponse{Error: invalid}, nil
	}
	detail, err := s.monitor.GetSessionDetail(ctx, SessionQuery{
		ID:   req.Id,
		Page: page,
	})
	if err != nil {
		if errors.Is(err, ErrUnknownSession) {
			return webapi.GetSessionDetail404JSONResponse{Error: err.Error()}, nil
		}
		return webapi.GetSessionDetail500JSONResponse{Error: err.Error()}, nil
	}
	roles := detail.SubagentRoles
	if roles == nil {
		roles = make(map[string]string)
	}
	return webapi.GetSessionDetail200JSONResponse{
		HomePath:      detail.HomePath.ToPointer(),
		Cursor:        detail.Cursor,
		History:       mapSessionHistory(detail.History),
		ProjectKey:    detail.ProjectKey,
		Session:       mapWebSessionDetail(&detail.Session),
		LastEventSeq:  detail.LastEventSeq,
		HasBefore:     detail.HasBefore,
		HasAfter:      detail.HasAfter,
		ActiveTurn:    detail.ActiveTurn.ToPointer(),
		SubagentRoles: roles,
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

// buildProjectSessionsQuery validates request parameters and builds a ProjectSessionsQuery.
func buildProjectSessionsQuery(req webapi.GetProjectSessionsRequestObject) (ProjectSessionsQuery, error) {
	if req.ProjectKey == "" {
		return ProjectSessionsQuery{}, errors.New("project key is required")
	}

	limit := defaultSessionsLimit
	if req.Params.Limit != nil {
		limit = *req.Params.Limit
		if limit < minSessionsLimit || limit > maxSessionsLimit {
			return ProjectSessionsQuery{}, fmt.Errorf(
				"limit must be between %d and %d", minSessionsLimit, maxSessionsLimit,
			)
		}
	}

	offset := 0
	if req.Params.Offset != nil {
		offset = *req.Params.Offset
		if offset < 0 {
			return ProjectSessionsQuery{}, errors.New("offset must be non-negative")
		}
	}

	var status mo.Option[execution.Status]
	if req.Params.Status != nil {
		parsed, ok := parseSessionStatus(string(*req.Params.Status))
		if !ok {
			return ProjectSessionsQuery{}, fmt.Errorf("invalid status filter %q", *req.Params.Status)
		}
		status = mo.Some(parsed)
	}

	var role mo.Option[string]
	if req.Params.Role != nil && *req.Params.Role != "" {
		role = mo.Some(*req.Params.Role)
	}

	var textQuery mo.Option[string]
	if req.Params.Q != nil && *req.Params.Q != "" {
		textQuery = mo.Some(*req.Params.Q)
	}

	return ProjectSessionsQuery{
		ProjectKey: req.ProjectKey,
		Status:     status,
		Role:       role,
		Query:      textQuery,
		Limit:      limit,
		Offset:     offset,
	}, nil
}

// parseSessionStatus validates a raw session status filter string.
func parseSessionStatus(raw string) (execution.Status, bool) {
	switch execution.Status(raw) {
	case execution.Starting, execution.Running, execution.Idle, execution.Suspended, execution.Error:
		return execution.Status(raw), true
	default:
		return "", false
	}
}
