// Package eventrow reads canonical workflow facts for run and conversation histories.
package eventrow

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// Columns projects a workflow_events row joined under alias e.
const Columns = `e.run_id,e.revision,e.kind,e.workflow_id,
 e.from_stage_id,e.from_stage_summary,e.to_stage_id,e.to_stage_summary,
 e.ground,e.basis,e.reason,
 e.successor_id,e.successor_workflow_id,e.successor_stage_id,e.successor_stage_summary,
 e.created_at_ms`

// Scan reads the selected event after any leading columns. An outer join with
// no event leaves all its columns NULL, unlike the required fields of a match.
func Scan(rows *sql.Rows, prefix ...any) (mo.Option[workflow.Event], error) {
	var (
		runID                                      *string
		revision, createdMs                        *int64
		workflowID, kind                           *string
		fromID, fromSummary, toID, toSummary       *string
		ground, basis, reason                      *string
		succID, succWorkflow, succStage, succDescr *string
	)
	if err := rows.Scan(append(prefix,
		&runID,
		&revision,
		&kind,
		&workflowID,
		&fromID,
		&fromSummary,
		&toID,
		&toSummary,
		&ground,
		&basis,
		&reason,
		&succID,
		&succWorkflow,
		&succStage,
		&succDescr,
		&createdMs,
	)...); err != nil {
		return mo.None[workflow.Event](), fmt.Errorf("read workflow event: %w", err)
	}
	if runID == nil {
		return mo.None[workflow.Event](), nil
	}
	return mo.Some(workflow.Event{
		RunID:             *runID,
		WorkflowID:        *workflowID,
		Revision:          *revision,
		Kind:              workflow.EventKind(*kind),
		From:              combineStageRef(fromID, fromSummary),
		To:                combineStageRef(toID, toSummary),
		Ground:            mo.PointerToOption(ground),
		Basis:             mo.PointerToOption(basis),
		Reason:            mo.PointerToOption(reason),
		SuccessorID:       mo.PointerToOption(succID),
		SuccessorWorkflow: mo.PointerToOption(succWorkflow),
		SuccessorStage:    combineStageRef(succStage, succDescr),
		CreatedAt:         time.UnixMilli(*createdMs).UTC(),
	}), nil
}

// combineStageRef constructs an optional StageRef from nullable ID and summary columns.
func combineStageRef(id, summary *string) mo.Option[workflow.StageRef] {
	if id == nil {
		return mo.None[workflow.StageRef]()
	}
	text := ""
	if summary != nil {
		text = *summary
	}
	return mo.Some(workflow.StageRef{
		ID:      *id,
		Summary: text,
	})
}
