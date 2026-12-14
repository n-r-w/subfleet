package operator

import (
	"context"
	"time"

	controller "github.com/n-r-w/subfleet/internal/controller/http"
)

// ListWorkflowRuns applies the inspection scope and time window without limiting the number of closures.
func (s *Service) ListWorkflowRuns(
	ctx context.Context,
	selection controller.SessionSelection,
) ([]controller.RunSummary, error) {
	scope, err := s.resolveScope(ctx, selection)
	if err != nil {
		return nil, err
	}
	rows, err := s.runs.ListOperatorRuns(ctx, scope, time.Now().Add(-inactiveWindow))
	if err != nil {
		return nil, err
	}
	summaries := make([]controller.RunSummary, 0, len(rows))
	for i := range rows {
		run := &rows[i]
		summaries = append(summaries, controller.RunSummary{
			RunID:          run.RunID,
			WorkflowID:     run.WorkflowID,
			StageID:        run.StageID,
			StageSummary:   run.StageSummary,
			Description:    run.Description,
			Status:         run.Status,
			Revision:       run.Revision,
			OrchestratorID: run.OrchestratorID,
			Agent:          run.Agent,
			SessionID:      run.SessionID,
			SuccessorID:    run.SuccessorID,
			Initiator:      run.Origin.Initiator,
			CWD:            run.Origin.CWD,
			PhysicalCWD:    run.Origin.PhysicalCWD,
			GitCommonDir:   run.Origin.GitCommonDir,
			CreatedAt:      run.CreatedAt,
			UpdatedAt:      run.UpdatedAt,
			Events:         run.Events,
		})
	}
	return summaries, nil
}
