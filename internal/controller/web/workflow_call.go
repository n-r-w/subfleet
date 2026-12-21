package web

import (
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
)

// WorkflowCall describes a projected workflow read invocation.
type WorkflowCall struct {
	Op, State                                string                   // Canonical operation and observed lifecycle state.
	RunID, WorkflowID, StageID, StageSummary string                   // Reported workflow and stage information.
	Revision                                 mo.Option[int64]         // Current run revision, if reported.
	RunStatus, Reason, SuccessorID, CWD      string                   // Reported run state and context.
	Runs                                     []WorkflowCallRun        // Returned runs; nil denotes an unavailable list.
	Workflows                                []WorkflowCallDefinition // Definitions; nil when unavailable.
	ErrorText, RawResult                     string                   // Diagnostic and successful fallback, respectively.
}

// WorkflowCallRun describes a result from workflow_find.
type WorkflowCallRun struct {
	RunID, WorkflowID, StageID, CWD, Description string               // Run identity, location and authored description.
	UpdatedAt                                    mo.Option[time.Time] // Last update, if reported.
}

// WorkflowCallDefinition describes an available workflow definition.
type WorkflowCallDefinition struct {
	ID, Description string // Workflow identity and authored description.
}

// mapWorkflowCall preserves empty result lists and omits unavailable lists.
func mapWorkflowCall(value mo.Option[WorkflowCall]) *webapi.WorkflowCall {
	c, ok := value.Get()
	if !ok {
		return nil
	}
	var runs *[]webapi.WorkflowCallRun
	if c.Runs != nil {
		list := make([]webapi.WorkflowCallRun, 0, len(c.Runs))
		for _, run := range c.Runs {
			list = append(list, webapi.WorkflowCallRun{
				RunId:       run.RunID,
				WorkflowId:  run.WorkflowID,
				StageId:     run.StageID,
				Cwd:         run.CWD,
				Description: optionalStringPtr(run.Description),
				UpdatedAt:   run.UpdatedAt.ToPointer(),
			})
		}
		runs = &list
	}
	var workflows *[]webapi.WorkflowCallDefinition
	if c.Workflows != nil {
		list := make([]webapi.WorkflowCallDefinition, 0, len(c.Workflows))
		for _, def := range c.Workflows {
			list = append(list, webapi.WorkflowCallDefinition{
				Id:          def.ID,
				Description: optionalStringPtr(def.Description),
			})
		}
		workflows = &list
	}
	return &webapi.WorkflowCall{
		Op:           webapi.WorkflowCallOp(c.Op),
		State:        webapi.WorkflowCallState(c.State),
		RunId:        optionalStringPtr(c.RunID),
		WorkflowId:   optionalStringPtr(c.WorkflowID),
		StageId:      optionalStringPtr(c.StageID),
		StageSummary: optionalStringPtr(c.StageSummary),
		Revision:     c.Revision.ToPointer(),
		RunStatus:    optionalStringPtr(c.RunStatus),
		Reason:       optionalStringPtr(c.Reason),
		SuccessorId:  optionalStringPtr(c.SuccessorID),
		Cwd:          optionalStringPtr(c.CWD),
		Runs:         runs,
		Workflows:    workflows,
		ErrorText:    optionalStringPtr(c.ErrorText),
		RawResult:    optionalStringPtr(c.RawResult),
	}
}
