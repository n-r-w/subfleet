package web

import (
	"context"
	"fmt"

	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/workstage"
)

// Limits for an initial board view across all projects or within one project.
const (
	defaultBoardCellLimit   = 20
	defaultFocusedCellLimit = 100
	defaultBoardLaneLimit   = 30
	minBoardLimit           = 1
	maxBoardLimit           = 200
	invalidBoardBounds      = "expected cell_limit and lane_limit between 1 and 200 and non-negative lane_offset"
)

// GetBoard returns a bounded overview of matching active tasks.
func (s *Service) GetBoard(
	ctx context.Context,
	req webapi.GetBoardRequestObject,
) (webapi.GetBoardResponseObject, error) {
	p := req.Params
	sort := lo.FromPtrOr(p.ProjectSort, webapi.WebProjectSortLatestChat)
	if !sort.Valid() {
		return webapi.GetBoard400JSONResponse{Error: fmt.Sprintf(invalidProjectSort, sort)}, nil
	}
	groupFilter, groupErr := decodeGroupFilter(lo.FromPtr(p.Group))
	if groupErr != nil {
		//nolint:nilerr // Validation errors are returned in the generated HTTP response.
		return webapi.GetBoard400JSONResponse{Error: groupErr.Error()}, nil
	}
	project := mo.EmptyableToOption(lo.FromPtr(p.Project))
	defaultCells := defaultBoardCellLimit
	if project.IsSome() {
		defaultCells = defaultFocusedCellLimit
	}
	cellLimit := lo.FromPtrOr(p.CellLimit, defaultCells)
	laneLimit := lo.FromPtrOr(p.LaneLimit, defaultBoardLaneLimit)
	offset := lo.FromPtr(p.LaneOffset)
	if cellLimit < minBoardLimit || cellLimit > maxBoardLimit || laneLimit < minBoardLimit ||
		laneLimit > maxBoardLimit ||
		offset < 0 {
		return webapi.GetBoard400JSONResponse{Error: invalidBoardBounds}, nil
	}
	view, err := s.monitor.GetBoard(ctx, BoardQuery{
		Search:          mo.EmptyableToOption(lo.FromPtr(p.Q)),
		Project:         project,
		GroupFilter:     groupFilter,
		ProjectSort:     ProjectSort(sort),
		IncludeUnstaged: lo.FromPtrOr(p.IncludeUnstaged, true),
		CellLimit:       cellLimit,
		LaneLimit:       laneLimit,
		LaneOffset:      offset,
	})
	if err != nil {
		//nolint:nilerr // Errors are returned in the generated HTTP response.
		return webapi.GetBoard500JSONResponse{Error: err.Error()}, nil
	}
	memoryEnabled := s.memoryEnabled()
	return webapi.GetBoard200JSONResponse{
		HomePath: view.HomePath.ToPointer(),
		Counts:   mapBoardCounts(view.Counts),
		Projects: lo.Map(
			view.Projects,
			func(project TaskProject, _ int) webapi.WebTaskProject { return mapTaskProject(project) },
		),
		Lanes: lo.Map(
			view.Lanes,
			func(lane BoardLane, _ int) webapi.WebBoardLane { return mapBoardLane(lane, memoryEnabled) },
		),
		TotalLanes:   view.TotalLanes,
		HasMoreLanes: view.HasMoreLanes,
	}, nil
}

// mapBoardCounts converts exact per-category match counts to the wire model.
func mapBoardCounts(counts BoardCategoryCounts) webapi.WebBoardCategoryCounts {
	return webapi.WebBoardCategoryCounts{
		Research: counts.Staged[workstage.CategoryResearch],
		Active:   counts.Staged[workstage.CategoryActive],
		Waiting:  counts.Staged[workstage.CategoryWaiting],
		OnHold:   counts.Staged[workstage.CategoryOnHold],
		Unstaged: counts.Unstaged,
	}
}

// mapBoardLane emits the optional unstaged cell only when included by the projection.
func mapBoardLane(lane BoardLane, memoryEnabled bool) webapi.WebBoardLane {
	var unstaged *webapi.WebBoardCell
	if cell, present := lane.Unstaged.Get(); present {
		unstaged = new(mapBoardCell(cell, memoryEnabled))
	}
	return webapi.WebBoardLane{
		Project:  mapTaskProject(lane.Project),
		Counts:   mapBoardCounts(lane.Counts),
		Unstaged: unstaged,
		Research: mapBoardCell(lane.Staged[workstage.CategoryResearch], memoryEnabled),
		Active:   mapBoardCell(lane.Staged[workstage.CategoryActive], memoryEnabled),
		Waiting:  mapBoardCell(lane.Staged[workstage.CategoryWaiting], memoryEnabled),
		OnHold:   mapBoardCell(lane.Staged[workstage.CategoryOnHold], memoryEnabled),
	}
}

// mapBoardCell emits an empty task array for cells without matches.
func mapBoardCell(cell BoardCell, memoryEnabled bool) webapi.WebBoardCell {
	return webapi.WebBoardCell{
		Tasks:   lo.Map(cell.Tasks, func(task Task, _ int) webapi.WebTask { return mapTask(&task, memoryEnabled) }),
		Total:   cell.Total,
		HasMore: cell.HasMore,
	}
}
