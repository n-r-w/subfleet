package workflow

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// insertEvent appends one structured lifecycle event inside the run's write transaction.
func insertEvent(ctx context.Context, tx *sql.Tx, event workflow.Event) error {
	const query = `INSERT INTO workflow_events(
 run_id,revision,kind,workflow_id,
 from_stage_id,from_stage_summary,to_stage_id,to_stage_summary,
 ground,basis,reason,
 successor_id,successor_workflow_id,successor_stage_id,successor_stage_summary,
 created_at_ms)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`
	fromID, fromSummary := splitStageRef(event.From)
	toID, toSummary := splitStageRef(event.To)
	succStageID, succStageSummary := splitStageRef(event.SuccessorStage)
	_, err := tx.ExecContext(
		ctx,
		query,
		event.RunID,
		event.Revision,
		string(event.Kind),
		event.WorkflowID,
		fromID,
		fromSummary,
		toID,
		toSummary,
		event.Ground.ToPointer(),
		event.Basis.ToPointer(),
		event.Reason.ToPointer(),
		event.SuccessorID.ToPointer(),
		event.SuccessorWorkflow.ToPointer(),
		succStageID,
		succStageSummary,
		event.CreatedAt.UnixMilli(),
	)
	if err != nil {
		return fmt.Errorf("insert workflow event %s@r%d: %w", event.RunID, event.Revision, err)
	}
	return nil
}

// loadRunEvents reads chronological events for all selected runs in one query.
func (s *Service) loadRunEvents(
	ctx context.Context,
	runIDs []string,
) (_ map[string][]workflow.Event, err error) {
	if len(runIDs) == 0 {
		return map[string][]workflow.Event{}, nil
	}
	const query = `SELECT run_id,revision,kind,workflow_id,
 from_stage_id,from_stage_summary,to_stage_id,to_stage_summary,
 ground,basis,reason,
 successor_id,successor_workflow_id,successor_stage_id,successor_stage_summary,
 created_at_ms
 FROM workflow_events WHERE run_id IN (SELECT value FROM json_each(?)) ORDER BY run_id,revision ASC`
	encodedIDs, err := json.Marshal(runIDs)
	if err != nil {
		return nil, fmt.Errorf("encode workflow run IDs: %w", err)
	}
	rows, err := s.db.Reader.QueryContext(ctx, query, string(encodedIDs))
	if err != nil {
		return nil, fmt.Errorf("query workflow events: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	byRun := make(map[string][]workflow.Event, len(runIDs))
	for rows.Next() {
		var (
			ev                                         workflow.Event
			kind                                       string
			fromID, fromSummary, toID, toSummary       *string
			ground, basis, reason                      *string
			succID, succWorkflow, succStage, succDescr *string
			createdMs                                  int64
		)
		if err = rows.Scan(
			&ev.RunID,
			&ev.Revision,
			&kind,
			&ev.WorkflowID,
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
		); err != nil {
			return nil, fmt.Errorf("read workflow event: %w", err)
		}
		ev.Kind = workflow.EventKind(kind)
		ev.From = combineStageRef(fromID, fromSummary)
		ev.To = combineStageRef(toID, toSummary)
		ev.Ground = mo.PointerToOption(ground)
		ev.Basis = mo.PointerToOption(basis)
		ev.Reason = mo.PointerToOption(reason)
		ev.SuccessorID = mo.PointerToOption(succID)
		ev.SuccessorWorkflow = mo.PointerToOption(succWorkflow)
		ev.SuccessorStage = combineStageRef(succStage, succDescr)
		ev.CreatedAt = time.UnixMilli(createdMs).UTC()
		byRun[ev.RunID] = append(byRun[ev.RunID], ev)
	}
	return byRun, rows.Err()
}

func splitStageRef(stage mo.Option[workflow.StageRef]) (id, summary *string) {
	ref, ok := stage.Get()
	if !ok {
		return nil, nil
	}
	return &ref.ID, &ref.Summary
}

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

// currentStageSummary derives the current stage's summary from the latest recorded event.
func currentStageSummary(events []workflow.Event) mo.Option[string] {
	if len(events) == 0 {
		return mo.None[string]()
	}
	last := events[len(events)-1]
	if to, ok := last.To.Get(); ok && to.Summary != "" {
		return mo.Some(to.Summary)
	}
	if from, ok := last.From.Get(); ok && from.Summary != "" {
		return mo.Some(from.Summary)
	}
	return mo.None[string]()
}
