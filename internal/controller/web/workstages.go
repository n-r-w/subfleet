package web

import (
	"context"
	"errors"

	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/workstage"
)

// GetWorkStages lists the work-stage catalog.
func (s *Service) GetWorkStages(
	ctx context.Context,
	_ webapi.GetWorkStagesRequestObject,
) (webapi.GetWorkStagesResponseObject, error) {
	stages, err := s.workStages.ListWorkStages(ctx)
	if err != nil {
		//nolint:nilerr // Errors are returned in the generated HTTP response.
		return webapi.GetWorkStages500JSONResponse{Error: err.Error()}, nil
	}
	return webapi.GetWorkStages200JSONResponse{Stages: lo.Map(stages, mapWorkStageSummary)}, nil
}

// CreateWorkStage appends a stage to the requested category.
func (s *Service) CreateWorkStage(
	ctx context.Context,
	req webapi.CreateWorkStageRequestObject,
) (webapi.CreateWorkStageResponseObject, error) {
	stage, err := s.workStages.CreateWorkStage(ctx, CreateWorkStageRequest{
		Name:     req.Body.Name,
		Category: workstage.Category(req.Body.Category),
	})
	switch {
	case err == nil:
		return webapi.CreateWorkStage201JSONResponse(mapWorkStageSummary(stage, 0)), nil
	case errors.Is(err, workstage.ErrInvalidName), errors.Is(err, workstage.ErrInvalidCategory):
		return webapi.CreateWorkStage400JSONResponse{Error: err.Error()}, nil
	case errors.Is(err, workstage.ErrDuplicateName):
		return webapi.CreateWorkStage409JSONResponse{Error: err.Error()}, nil
	default:
		return webapi.CreateWorkStage500JSONResponse{Error: err.Error()}, nil
	}
}

// UpdateWorkStage applies a partial catalog entry update.
func (s *Service) UpdateWorkStage(
	ctx context.Context,
	req webapi.UpdateWorkStageRequestObject,
) (webapi.UpdateWorkStageResponseObject, error) {
	stage, err := s.workStages.UpdateWorkStage(ctx, UpdateWorkStageRequest{
		ID:       req.Id,
		Name:     mo.PointerToOption(req.Body.Name),
		Category: mo.TupleToOption(workstage.Category(lo.FromPtr(req.Body.Category)), req.Body.Category != nil),
	})
	switch {
	case err == nil:
		return webapi.UpdateWorkStage200JSONResponse(mapWorkStageSummary(stage, 0)), nil
	case errors.Is(err, workstage.ErrInvalidName),
		errors.Is(err, workstage.ErrInvalidCategory),
		errors.Is(err, ErrEmptyWorkStageUpdate):
		return webapi.UpdateWorkStage400JSONResponse{Error: err.Error()}, nil
	case errors.Is(err, workstage.ErrUnknownStage):
		return webapi.UpdateWorkStage404JSONResponse{Error: err.Error()}, nil
	case errors.Is(err, workstage.ErrDuplicateName):
		return webapi.UpdateWorkStage409JSONResponse{Error: err.Error()}, nil
	default:
		return webapi.UpdateWorkStage500JSONResponse{Error: err.Error()}, nil
	}
}

// ReorderWorkStages stores a new ordering for one category.
func (s *Service) ReorderWorkStages(
	ctx context.Context,
	req webapi.ReorderWorkStagesRequestObject,
) (webapi.ReorderWorkStagesResponseObject, error) {
	stages, err := s.workStages.ReorderWorkStages(ctx, ReorderWorkStagesRequest{
		Category: workstage.Category(req.Body.Category),
		StageIDs: req.Body.StageIds,
	})
	switch {
	case err == nil:
		return webapi.ReorderWorkStages200JSONResponse{Stages: lo.Map(stages, mapWorkStageSummary)}, nil
	case errors.Is(err, workstage.ErrInvalidCategory):
		return webapi.ReorderWorkStages400JSONResponse{Error: err.Error()}, nil
	case errors.Is(err, workstage.ErrOrderMismatch):
		return webapi.ReorderWorkStages409JSONResponse{Error: err.Error()}, nil
	default:
		return webapi.ReorderWorkStages500JSONResponse{Error: err.Error()}, nil
	}
}

// DeleteWorkStage removes an entry and clears associated assignments.
func (s *Service) DeleteWorkStage(
	ctx context.Context,
	req webapi.DeleteWorkStageRequestObject,
) (webapi.DeleteWorkStageResponseObject, error) {
	result, err := s.workStages.DeleteWorkStage(ctx, req.Id)
	switch {
	case err == nil:
		return webapi.DeleteWorkStage200JSONResponse{
			DeletedId:    result.DeletedID,
			ClearedCount: result.ClearedCount,
		}, nil
	case errors.Is(err, workstage.ErrUnknownStage):
		return webapi.DeleteWorkStage404JSONResponse{Error: err.Error()}, nil
	default:
		return webapi.DeleteWorkStage500JSONResponse{Error: err.Error()}, nil
	}
}

// SetTaskWorkStage changes or clears the assignment of an active root.
func (s *Service) SetTaskWorkStage(
	ctx context.Context,
	req webapi.SetTaskWorkStageRequestObject,
) (webapi.SetTaskWorkStageResponseObject, error) {
	result, err := s.workStages.SetTaskWorkStage(ctx, req.Id, mo.EmptyableToOption(lo.FromPtr(req.Body.StageId)))
	switch {
	case err == nil:
		return webapi.SetTaskWorkStage200JSONResponse{
			TaskId:    result.TaskID,
			WorkStage: mapTaskWorkStage(result.WorkStage),
		}, nil
	case errors.Is(err, ErrUnknownTask), errors.Is(err, workstage.ErrUnknownStage):
		return webapi.SetTaskWorkStage404JSONResponse{Error: err.Error()}, nil
	case errors.Is(err, ErrWorkStageTaskArchived), errors.Is(err, branch.ErrFenced):
		return webapi.SetTaskWorkStage409JSONResponse{Error: err.Error()}, nil
	default:
		return webapi.SetTaskWorkStage500JSONResponse{Error: err.Error()}, nil
	}
}

// mapWorkStageSummary encodes catalog metadata and its usage totals.
func mapWorkStageSummary(summary WorkStageSummary, _ int) webapi.WebWorkStage {
	return webapi.WebWorkStage{
		Id:                summary.Stage.ID,
		Name:              summary.Stage.Name,
		Category:          webapi.WebWorkStageCategory(summary.Stage.Category),
		SortOrder:         summary.Stage.SortOrder,
		ActiveTaskCount:   summary.ActiveTaskCount,
		ArchivedTaskCount: summary.ArchivedTaskCount,
	}
}

// mapTaskWorkStage omits the assignment if the task is unstaged.
func mapTaskWorkStage(assignment mo.Option[workstage.Stage]) *webapi.WebTaskWorkStage {
	stage, ok := assignment.Get()
	if !ok {
		return nil
	}
	return &webapi.WebTaskWorkStage{
		Id:        stage.ID,
		Name:      stage.Name,
		Category:  webapi.WebWorkStageCategory(stage.Category),
		SortOrder: stage.SortOrder,
	}
}
