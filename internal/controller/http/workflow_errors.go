package http

import (
	"context"
	"net/http"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator"
)

// GetWorkflowErrors returns the daemon's scoped recent failure view even when storage is unavailable.
func (s *Service) GetWorkflowErrors(
	ctx context.Context,
	req operator.GetWorkflowErrorsRequestObject,
) (operator.GetWorkflowErrorsResponseObject, error) {
	failures, err := s.inspection.WorkflowErrors(ctx, SessionSelection{
		Initiator:    mo.PointerToOption(req.Params.Agent),
		Project:      mo.PointerToOption(req.Params.Project),
		GitCommonDir: mo.PointerToOption(req.Params.GitCommonDir),
	})
	if err != nil {
		detail := operator.ErrorDetail{Error: err.Error()}
		if inspectionStatus(err) == http.StatusBadRequest {
			return operator.GetWorkflowErrors400JSONResponse(detail), nil
		}
		return operator.GetWorkflowErrors500JSONResponse(detail), nil
	}
	result := make([]operator.WorkflowError, 0, len(failures))
	for i := range failures {
		f := &failures[i]
		result = append(result, operator.WorkflowError{
			Message:     f.Message,
			Operation:   f.Operation,
			OccurredAt:  f.OccurredAt,
			Initiator:   f.Initiator.ToPointer(),
			PhysicalCwd: f.PhysicalCWD.ToPointer(),
			RunId:       f.RunID.ToPointer(),
			SessionId:   f.SessionID.ToPointer(),
		})
	}
	return operator.GetWorkflowErrors200JSONResponse{Errors: result}, nil
}
