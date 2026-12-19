package http

import (
	"context"
	"net/http"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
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
		detail := inspectionError(err)
		if inspectionStatus(err) == http.StatusBadRequest {
			return operator.GetWorkflowRuns400JSONResponse(detail), nil
		}
		return operator.GetWorkflowRuns500JSONResponse(detail), nil
	}
	result := make([]operator.WorkflowRun, 0, len(runs))
	for i := range runs {
		run := &runs[i]
		events := make([]operator.WorkflowEvent, 0, len(run.Events))
		for j := range run.Events {
			events = append(events, encodeWorkflowEvent(&run.Events[j]))
		}
		result = append(result, operator.WorkflowRun{
			RunId:          run.RunID,
			WorkflowId:     run.WorkflowID,
			StageId:        run.StageID,
			StageSummary:   run.StageSummary.ToPointer(),
			Description:    run.Description.ToPointer(),
			Status:         operator.WorkflowRunStatus(run.Status),
			Revision:       run.Revision,
			OrchestratorId: run.OrchestratorID.ToPointer(),
			Agent:          run.Agent.ToPointer(),
			SessionId:      run.SessionID.ToPointer(),
			SuccessorId:    run.SuccessorID.ToPointer(),
			Initiator:      run.Initiator,
			Cwd:            run.CWD,
			PhysicalCwd:    run.PhysicalCWD,
			GitCommonDir:   run.GitCommonDir.ToPointer(),
			CreatedAt:      run.CreatedAt,
			UpdatedAt:      run.UpdatedAt,
			Events:         events,
		})
	}
	return operator.GetWorkflowRuns200JSONResponse{Runs: result}, nil
}

// encodeWorkflowEvent projects one server-recorded workflow mutation into the public Operator schema.
func encodeWorkflowEvent(event *workflow.Event) operator.WorkflowEvent {
	return operator.WorkflowEvent{
		RunId:               event.RunID,
		WorkflowId:          event.WorkflowID,
		Revision:            event.Revision,
		Kind:                operator.WorkflowEventKind(event.Kind),
		From:                encodeWorkflowStage(event.From),
		To:                  encodeWorkflowStage(event.To),
		Ground:              event.Ground.ToPointer(),
		Basis:               event.Basis.ToPointer(),
		Reason:              event.Reason.ToPointer(),
		SuccessorId:         event.SuccessorID.ToPointer(),
		SuccessorWorkflowId: event.SuccessorWorkflow.ToPointer(),
		SuccessorStage:      encodeWorkflowStage(event.SuccessorStage),
		CreatedAt:           event.CreatedAt,
	}
}

// encodeWorkflowStage projects an optional workflow stage reference into the Operator schema.
func encodeWorkflowStage(stage mo.Option[workflow.StageRef]) *operator.WorkflowStage {
	ref, ok := stage.Get()
	if !ok {
		return nil
	}
	return &operator.WorkflowStage{
		Id:      ref.ID,
		Summary: ref.Summary,
	}
}
