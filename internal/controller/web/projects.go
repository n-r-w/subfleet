package web

import (
	"context"
	"errors"
	"net/http"

	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// UpdateProjectMemory saves the indexing policy of an existing project.
func (s *Service) UpdateProjectMemory(
	ctx context.Context,
	req webapi.UpdateProjectMemoryRequestObject,
) (webapi.UpdateProjectMemoryResponseObject, error) {
	excluded, ok := req.Body.Excluded.Get()
	if !ok {
		const required = "excluded is required"
		return webapi.UpdateProjectMemory400JSONResponse{Error: required}, nil
	}
	receipt, err := s.projects.UpdateProjectMemory(ctx, req.ProjectKey, excluded)
	if err == nil {
		return webapi.UpdateProjectMemory200JSONResponse{
			ProjectKey:     receipt.ProjectKey,
			Excluded:       receipt.Excluded,
			IndexingQueued: receipt.IndexingQueued,
		}, nil
	}
	detail, code := workspaceProblem(err)
	switch code {
	case http.StatusNotFound:
		return webapi.UpdateProjectMemory404JSONResponse{Error: detail.Error}, nil
	case http.StatusConflict:
		return webapi.UpdateProjectMemory409JSONResponse{Error: detail.Error}, nil
	case http.StatusBadRequest:
		return webapi.UpdateProjectMemory400JSONResponse{Error: detail.Error}, nil
	default:
		return webapi.UpdateProjectMemory500JSONResponse{Error: detail.Error}, nil
	}
}

// GetProjects lists compact project records without setup script bodies.
func (s *Service) GetProjects(
	ctx context.Context,
	_ webapi.GetProjectsRequestObject,
) (webapi.GetProjectsResponseObject, error) {
	values, err := s.projects.ListProjects(ctx)
	if err == nil {
		return webapi.GetProjects200JSONResponse(
			lo.Map(values, func(p ProjectSummary, _ int) webapi.WebProject { return mapProject(p) }),
		), nil
	}
	detail, _ := workspaceProblem(err)
	return webapi.GetProjects500JSONResponse(detail), nil
}

// InspectProjectPath reports a directory's canonical project without registering it.
func (s *Service) InspectProjectPath(
	ctx context.Context,
	req webapi.InspectProjectPathRequestObject,
) (webapi.InspectProjectPathResponseObject, error) {
	value, err := s.projects.InspectPath(ctx, req.Body.Path)
	if err == nil {
		return webapi.InspectProjectPath200JSONResponse(mapInspection(value)), nil
	}
	detail, status := workspaceProblem(err)
	switch status {
	case http.StatusBadRequest:
		return webapi.InspectProjectPath400JSONResponse(detail), nil
	case http.StatusUnprocessableEntity:
		return webapi.InspectProjectPath422JSONResponse(detail), nil
	case http.StatusForbidden:
		return webapi.InspectProjectPath403JSONResponse(detail), nil
	default:
		return webapi.InspectProjectPath500JSONResponse(detail), nil
	}
}

// CreateProject admits creation and registration of a project in a new directory.
func (s *Service) CreateProject(
	ctx context.Context,
	req webapi.CreateProjectRequestObject,
) (webapi.CreateProjectResponseObject, error) {
	body := req.Body
	value, err := s.projects.StartProject(ctx, CreateProjectRequest{
		OperationID:   body.OperationId,
		ParentPath:    body.ParentPath,
		FolderName:    body.FolderName,
		DisplayName:   lo.FromPtr(body.DisplayName),
		InitializeGit: lo.FromPtr(body.InitializeGit),
		RepositoryURL: mo.PointerToOption(body.RepositoryUrl),
		GroupIDs:      lo.FromPtr(body.GroupIds),
	})
	if err == nil {
		return webapi.CreateProject202JSONResponse(mapProvision(value)), nil
	}
	detail, status := workspaceProblem(err)
	switch status {
	case http.StatusBadRequest:
		return webapi.CreateProject400JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.CreateProject409JSONResponse(detail), nil
	case http.StatusServiceUnavailable:
		return webapi.CreateProject503JSONResponse(detail), nil
	default:
		return webapi.CreateProject500JSONResponse(detail), nil
	}
}

// AddProject registers an explicitly selected directory.
func (s *Service) AddProject(
	ctx context.Context,
	req webapi.AddProjectRequestObject,
) (webapi.AddProjectResponseObject, error) {
	value, err := s.projects.AddProject(
		ctx,
		req.Body.Path,
		lo.FromPtr(req.Body.DisplayName),
		lo.FromPtr(req.Body.GroupIds),
	)
	if err == nil {
		return webapi.AddProject201JSONResponse(mapProject(value)), nil
	}
	detail, status := workspaceProblem(err)
	if errors.Is(err, workspace.ErrProjectAlreadyExists) && value.Project.Key != "" {
		detail.ExistingProject = new(mapProject(value))
	}
	switch status {
	case http.StatusBadRequest:
		return webapi.AddProject400JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.AddProject409JSONResponse(detail), nil
	case http.StatusUnprocessableEntity:
		return webapi.AddProject422JSONResponse(detail), nil
	case http.StatusForbidden:
		return webapi.AddProject403JSONResponse(detail), nil
	default:
		return webapi.AddProject500JSONResponse(detail), nil
	}
}

// GetProject returns the detailed project record and setup script.
func (s *Service) GetProject(
	ctx context.Context,
	req webapi.GetProjectRequestObject,
) (webapi.GetProjectResponseObject, error) {
	value, err := s.projects.GetProject(ctx, req.ProjectKey)
	if err == nil {
		return webapi.GetProject200JSONResponse(mapProjectDetail(value)), nil
	}
	detail, status := workspaceProblem(err)
	switch status {
	case http.StatusNotFound:
		return webapi.GetProject404JSONResponse(detail), nil
	default:
		return webapi.GetProject500JSONResponse(detail), nil
	}
}

// UpdateProjectName saves or clears the project display name via the shared General update owner.
func (s *Service) UpdateProjectName(
	ctx context.Context,
	req webapi.UpdateProjectNameRequestObject,
) (webapi.UpdateProjectNameResponseObject, error) {
	name, ok := req.Body.DisplayName.Get()
	if !ok {
		detail, _ := workspaceProblem(errors.Join(workspace.ErrInvalidRequest, errors.New("display_name is required")))
		return webapi.UpdateProjectName400JSONResponse(detail), nil
	}
	value, err := s.projects.UpdateProjectGeneral(ctx, req.ProjectKey, UpdateProjectGeneralRequest{
		DisplayName: mo.Some(name),
		GroupIDs:    mo.None[[]string](),
	})
	if err == nil {
		return webapi.UpdateProjectName200JSONResponse(mapProjectDetail(value)), nil
	}
	return projectNameFailure(err), nil
}

// UpdateProjectGeneral atomically saves a project's display name, group memberships, or both.
func (s *Service) UpdateProjectGeneral(
	ctx context.Context,
	req webapi.UpdateProjectGeneralRequestObject,
) (webapi.UpdateProjectGeneralResponseObject, error) {
	update := UpdateProjectGeneralRequest{
		DisplayName: mo.PointerToOption(req.Body.DisplayName),
		GroupIDs:    mo.PointerToOption(req.Body.GroupIds),
	}
	if update.DisplayName.IsNone() && update.GroupIDs.IsNone() {
		detail, _ := workspaceProblem(
			errors.Join(workspace.ErrInvalidRequest, errors.New("display_name or group_ids is required")),
		)
		return webapi.UpdateProjectGeneral400JSONResponse(detail), nil
	}
	value, err := s.projects.UpdateProjectGeneral(ctx, req.ProjectKey, update)
	if err == nil {
		return webapi.UpdateProjectGeneral200JSONResponse(mapProjectDetail(value)), nil
	}
	detail, status := workspaceProblem(err)
	switch status {
	case http.StatusBadRequest:
		return webapi.UpdateProjectGeneral400JSONResponse(detail), nil
	case http.StatusNotFound:
		return webapi.UpdateProjectGeneral404JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.UpdateProjectGeneral409JSONResponse(detail), nil
	case http.StatusUnprocessableEntity:
		return webapi.UpdateProjectGeneral422JSONResponse(detail), nil
	default:
		return webapi.UpdateProjectGeneral500JSONResponse(detail), nil
	}
}

// projectNameFailure maps registry and checkout failures to the rename endpoint.
func projectNameFailure(err error) webapi.UpdateProjectNameResponseObject {
	detail, status := workspaceProblem(err)
	switch status {
	case http.StatusNotFound:
		return webapi.UpdateProjectName404JSONResponse(detail)
	case http.StatusConflict:
		return webapi.UpdateProjectName409JSONResponse(detail)
	case http.StatusUnprocessableEntity:
		return webapi.UpdateProjectName422JSONResponse(detail)
	default:
		return webapi.UpdateProjectName500JSONResponse(detail)
	}
}

// UpdateProjectSetupScript saves or clears the project's setup script.
func (s *Service) UpdateProjectSetupScript(
	ctx context.Context,
	req webapi.UpdateProjectSetupScriptRequestObject,
) (webapi.UpdateProjectSetupScriptResponseObject, error) {
	script, ok := req.Body.SetupScript.Get()
	if !ok {
		detail, _ := workspaceProblem(errors.Join(workspace.ErrInvalidRequest, errors.New("setup_script is required")))
		return webapi.UpdateProjectSetupScript400JSONResponse(detail), nil
	}
	value, err := s.projects.UpdateSetupScript(ctx, req.ProjectKey, script)
	if err == nil {
		return webapi.UpdateProjectSetupScript200JSONResponse(mapProjectDetail(value)), nil
	}
	detail, status := workspaceProblem(err)
	switch status {
	case http.StatusNotFound:
		return webapi.UpdateProjectSetupScript404JSONResponse(detail), nil
	case http.StatusConflict:
		return webapi.UpdateProjectSetupScript409JSONResponse(detail), nil
	case http.StatusUnprocessableEntity:
		return webapi.UpdateProjectSetupScript422JSONResponse(detail), nil
	default:
		return webapi.UpdateProjectSetupScript500JSONResponse(detail), nil
	}
}

// GetProjectGitRefs lists cached Git branches for a known project.
func (s *Service) GetProjectGitRefs(
	ctx context.Context,
	req webapi.GetProjectGitRefsRequestObject,
) (webapi.GetProjectGitRefsResponseObject, error) {
	value, err := s.projects.ProjectRefs(ctx, req.ProjectKey)
	if err == nil {
		return webapi.GetProjectGitRefs200JSONResponse(mapProjectRefs(value)), nil
	}
	detail, status := workspaceProblem(err)
	switch status {
	case http.StatusNotFound:
		return webapi.GetProjectGitRefs404JSONResponse(detail), nil
	case http.StatusUnprocessableEntity:
		return webapi.GetProjectGitRefs422JSONResponse(detail), nil
	default:
		return webapi.GetProjectGitRefs500JSONResponse(detail), nil
	}
}

// FetchProjectGitRefs refreshes a known repository without discarding cached choices on failure.
func (s *Service) FetchProjectGitRefs(
	ctx context.Context,
	req webapi.FetchProjectGitRefsRequestObject,
) (webapi.FetchProjectGitRefsResponseObject, error) {
	value, err := s.projects.FetchProjectRefs(ctx, req.ProjectKey, mo.PointerToOption(req.Body.Remote))
	if err == nil {
		return webapi.FetchProjectGitRefs200JSONResponse(mapProjectRefs(value)), nil
	}
	if failure, ok := errors.AsType[*GitFetchError](err); ok {
		return webapi.FetchProjectGitRefs502JSONResponse(mapGitFetchFailure(failure)), nil
	}
	detail, status := workspaceProblem(err)
	switch status {
	case http.StatusBadRequest:
		return webapi.FetchProjectGitRefs400JSONResponse(detail), nil
	case http.StatusNotFound:
		return webapi.FetchProjectGitRefs404JSONResponse(detail), nil
	case http.StatusUnprocessableEntity:
		return webapi.FetchProjectGitRefs422JSONResponse(detail), nil
	default:
		return webapi.FetchProjectGitRefs500JSONResponse(detail), nil
	}
}

// InspectGitRefsByPath lists Git branches without registering the browsed directory.
func (s *Service) InspectGitRefsByPath(
	ctx context.Context,
	req webapi.InspectGitRefsByPathRequestObject,
) (webapi.InspectGitRefsByPathResponseObject, error) {
	value, err := s.projects.PathRefs(ctx, req.Body.Path)
	if err == nil {
		return webapi.InspectGitRefsByPath200JSONResponse(mapProjectRefs(value)), nil
	}
	detail, status := workspaceProblem(err)
	switch status {
	case http.StatusBadRequest:
		return webapi.InspectGitRefsByPath400JSONResponse(detail), nil
	case http.StatusUnprocessableEntity:
		return webapi.InspectGitRefsByPath422JSONResponse(detail), nil
	case http.StatusForbidden:
		return webapi.InspectGitRefsByPath403JSONResponse(detail), nil
	default:
		return webapi.InspectGitRefsByPath500JSONResponse(detail), nil
	}
}

// FetchGitRefsByPath refreshes Git branches without registering the browsed directory.
func (s *Service) FetchGitRefsByPath(
	ctx context.Context,
	req webapi.FetchGitRefsByPathRequestObject,
) (webapi.FetchGitRefsByPathResponseObject, error) {
	value, err := s.projects.FetchPathRefs(ctx, req.Body.Path, mo.PointerToOption(req.Body.Remote))
	if err == nil {
		return webapi.FetchGitRefsByPath200JSONResponse(mapProjectRefs(value)), nil
	}
	if failure, ok := errors.AsType[*GitFetchError](err); ok {
		return webapi.FetchGitRefsByPath502JSONResponse(mapGitFetchFailure(failure)), nil
	}
	detail, status := workspaceProblem(err)
	switch status {
	case http.StatusBadRequest:
		return webapi.FetchGitRefsByPath400JSONResponse(detail), nil
	case http.StatusUnprocessableEntity:
		return webapi.FetchGitRefsByPath422JSONResponse(detail), nil
	case http.StatusForbidden:
		return webapi.FetchGitRefsByPath403JSONResponse(detail), nil
	default:
		return webapi.FetchGitRefsByPath500JSONResponse(detail), nil
	}
}
