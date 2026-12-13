package http

import (
	"context"
	"net/http"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator"
)

// GetWorkflowRuns returns public progress for the selected workspace and initiator.
func (s *Service) GetWorkflowRuns(
	ctx context.Context,
	req operator.GetWorkflowRunsRequestObject,
) (operator.GetWorkflowRunsResponseObject, error) {
	runs, err := s.inspection.ListWorkflowRuns(ctx, SessionSelection{
		Initiator:    mo.PointerToOption(req.Params.Agent),
		Project:      mo.PointerToOption(req.Params.Project),
		GitCommonDir: mo.PointerToOption(req.Params.GitCommonDir),
	})
	if err != nil {
		detail := operator.ErrorDetail{Error: err.Error()}
		if inspectionStatus(err) == http.StatusBadRequest {
			return operator.GetWorkflowRuns400JSONResponse(detail), nil
		}
		return operator.GetWorkflowRuns500JSONResponse(detail), nil
	}
	result := make([]operator.WorkflowRun, 0, len(runs))
	for i := range runs {
		run := &runs[i]
		result = append(result, operator.WorkflowRun{
			RunId:        run.RunID,
			WorkflowId:   run.WorkflowID,
			StageId:      run.StageID,
			Status:       operator.WorkflowRunStatus(run.Status),
			Revision:     run.Revision,
			Agent:        run.Agent,
			SessionId:    run.SessionID.ToPointer(),
			SuccessorId:  run.SuccessorID.ToPointer(),
			Initiator:    run.Initiator,
			Cwd:          run.CWD,
			PhysicalCwd:  run.PhysicalCWD,
			GitCommonDir: run.GitCommonDir.ToPointer(),
			CreatedAt:    run.CreatedAt,
			UpdatedAt:    run.UpdatedAt,
		})
	}
	return operator.GetWorkflowRuns200JSONResponse{Runs: result}, nil
}
