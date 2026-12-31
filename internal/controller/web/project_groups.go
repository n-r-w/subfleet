package web

import (
	"context"
	"errors"
	"strings"

	"github.com/samber/lo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
)

// ungroupedFilterToken is the wire query token selecting projects with zero assigned groups.
const ungroupedFilterToken = "ungrouped"

// decodeGroupFilter parses repeated group query parameters into a canonical project group filter.
func decodeGroupFilter(values []string) (projectgroup.Filter, error) {
	var filter projectgroup.Filter
	if len(values) == 0 {
		return filter, nil
	}
	rawIDs := make([]string, 0, len(values))
	for _, value := range values {
		if strings.TrimSpace(value) == "" {
			return projectgroup.Filter{}, projectgroup.ErrInvalidGroupID
		}
		if value == ungroupedFilterToken {
			filter.IncludeUngrouped = true
			continue
		}
		rawIDs = append(rawIDs, value)
	}
	if len(rawIDs) > 0 {
		ids, err := projectgroup.NormalizeIDs(rawIDs)
		if err != nil {
			return projectgroup.Filter{}, err
		}
		filter.GroupIDs = ids
	}
	return filter, nil
}

// GetProjectGroups lists the durable project-group catalog and workspace ungrouped counts.
func (s *Service) GetProjectGroups(
	ctx context.Context,
	_ webapi.GetProjectGroupsRequestObject,
) (webapi.GetProjectGroupsResponseObject, error) {
	catalog, err := s.projectGroups.ListProjectGroups(ctx)
	if err != nil {
		//nolint:nilerr // Errors are returned in the generated HTTP response.
		return webapi.GetProjectGroups500JSONResponse{Error: err.Error()}, nil
	}
	return webapi.GetProjectGroups200JSONResponse{
		Groups:            lo.Map(catalog.Groups, mapProjectGroupSummary),
		UngroupedCount:    catalog.UngroupedCount,
		TotalProjectCount: catalog.TotalProjectCount,
	}, nil
}

// CreateProjectGroup creates a uniquely named project group.
func (s *Service) CreateProjectGroup(
	ctx context.Context,
	req webapi.CreateProjectGroupRequestObject,
) (webapi.CreateProjectGroupResponseObject, error) {
	group, err := s.projectGroups.CreateProjectGroup(ctx, req.Body.Name)
	switch {
	case err == nil:
		return webapi.CreateProjectGroup201JSONResponse(mapProjectGroupSummary(group, 0)), nil
	case errors.Is(err, projectgroup.ErrInvalidName):
		return webapi.CreateProjectGroup400JSONResponse{Error: err.Error()}, nil
	case errors.Is(err, projectgroup.ErrDuplicateName):
		return webapi.CreateProjectGroup409JSONResponse{Error: err.Error()}, nil
	default:
		return webapi.CreateProjectGroup500JSONResponse{Error: err.Error()}, nil
	}
}

// UpdateProjectGroup renames an existing project group.
func (s *Service) UpdateProjectGroup(
	ctx context.Context,
	req webapi.UpdateProjectGroupRequestObject,
) (webapi.UpdateProjectGroupResponseObject, error) {
	group, err := s.projectGroups.UpdateProjectGroup(ctx, req.Id, req.Body.Name)
	switch {
	case err == nil:
		return webapi.UpdateProjectGroup200JSONResponse(mapProjectGroupSummary(group, 0)), nil
	case errors.Is(err, projectgroup.ErrInvalidName):
		return webapi.UpdateProjectGroup400JSONResponse{Error: err.Error()}, nil
	case errors.Is(err, projectgroup.ErrNotFound):
		return webapi.UpdateProjectGroup404JSONResponse{Error: err.Error()}, nil
	case errors.Is(err, projectgroup.ErrDuplicateName):
		return webapi.UpdateProjectGroup409JSONResponse{Error: err.Error()}, nil
	default:
		return webapi.UpdateProjectGroup500JSONResponse{Error: err.Error()}, nil
	}
}

// DeleteProjectGroup deletes a project group and clears only its project memberships.
func (s *Service) DeleteProjectGroup(
	ctx context.Context,
	req webapi.DeleteProjectGroupRequestObject,
) (webapi.DeleteProjectGroupResponseObject, error) {
	result, err := s.projectGroups.DeleteProjectGroup(ctx, req.Id)
	switch {
	case err == nil:
		return webapi.DeleteProjectGroup200JSONResponse{
			DeletedId:    result.DeletedID,
			ClearedCount: result.ClearedCount,
		}, nil
	case errors.Is(err, projectgroup.ErrNotFound):
		return webapi.DeleteProjectGroup404JSONResponse{Error: err.Error()}, nil
	default:
		return webapi.DeleteProjectGroup500JSONResponse{Error: err.Error()}, nil
	}
}

// mapProjectGroupSummary encodes catalog metadata and assigned project names.
func mapProjectGroupSummary(summary ProjectGroupSummary, _ int) webapi.WebProjectGroup {
	var names *[]string
	if len(summary.ProjectNames) > 0 {
		copied := summary.ProjectNames
		names = &copied
	}
	return webapi.WebProjectGroup{
		Id:           summary.Group.ID,
		Name:         summary.Group.Name,
		ProjectCount: summary.ProjectCount,
		ProjectNames: names,
	}
}
