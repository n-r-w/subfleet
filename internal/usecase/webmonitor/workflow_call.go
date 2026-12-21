package webmonitor

import (
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
)

// mapWorkflowCall adapts pure projection facts to the web controller contract.
func mapWorkflowCall(value mo.Option[subfleetmcp.WorkflowCall]) mo.Option[web.WorkflowCall] {
	c, ok := value.Get()
	if !ok {
		return mo.None[web.WorkflowCall]()
	}
	var runs []web.WorkflowCallRun
	if c.Runs != nil {
		runs = make([]web.WorkflowCallRun, 0, len(c.Runs))
		for _, run := range c.Runs {
			updated, err := time.Parse(time.RFC3339, run.UpdatedAt)
			runs = append(runs, web.WorkflowCallRun{
				RunID:       run.RunID,
				WorkflowID:  run.WorkflowID,
				StageID:     run.StageID,
				CWD:         run.CWD,
				Description: run.Description,
				UpdatedAt:   mo.TupleToOption(updated, err == nil),
			})
		}
	}
	var definitions []web.WorkflowCallDefinition
	if c.Workflows != nil {
		definitions = make([]web.WorkflowCallDefinition, 0, len(c.Workflows))
		for _, def := range c.Workflows {
			definitions = append(definitions, web.WorkflowCallDefinition{
				ID:          def.ID,
				Description: def.Description,
			})
		}
	}
	return mo.Some(web.WorkflowCall{
		Op:           string(c.Op),
		State:        string(c.State),
		RunID:        c.RunID,
		WorkflowID:   c.WorkflowID,
		StageID:      c.StageID,
		StageSummary: c.StageSummary,
		Revision:     c.Revision,
		RunStatus:    c.RunStatus,
		Reason:       c.Reason,
		SuccessorID:  c.SuccessorID,
		CWD:          c.CWD,
		Runs:         runs,
		Workflows:    definitions,
		ErrorText:    c.ErrorText,
		RawResult:    c.RawResult,
	})
}
