package workflow

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/repository/visibility"
	"github.com/n-r-w/subfleet/internal/usecase/operator"
)

// ListOperatorRuns selects active and recently closed progress independently of session activity.
func (s *Service) ListOperatorRuns(
	ctx context.Context,
	scope operator.Scope,
	closedSince time.Time,
) (_ []operator.RunRecord, err error) {
	const active = "s.status='" + workflow.Active + "'"
	const query = `SELECT s.id,s.workflow_id,s.stage_id,s.status,s.revision,s.orchestrator_id,s.description,
 executor.agent,s.session_id,s.successor_id,
 s.initiator,s.cwd,s.physical_cwd,s.git_common_dir,s.created_at_ms,s.updated_at_ms
 FROM workflow_runs s LEFT JOIN sessions executor ON executor.id=s.session_id
 WHERE %s AND (coalesce(s.session_id,s.orchestrator_id) IS NOT NULL OR s.archived_at_ms IS NULL)
 AND (` + active + ` OR s.updated_at_ms>=?)
 ORDER BY (` + active + `) DESC,s.updated_at_ms DESC,s.id`
	filter, args := visibility.RunVisibilityFilter(scope)
	filter += ` AND ` + visibility.UnarchivedOwner(`coalesce(executor.orchestrator_id,s.orchestrator_id)`)
	rows, err := s.db.Reader.QueryContext(ctx, fmt.Sprintf(query, filter), append(args, closedSince.UnixMilli())...)
	if err != nil {
		return nil, fmt.Errorf("query Operator runs: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var runs []operator.RunRecord
	for rows.Next() {
		var run operator.RunRecord
		var desc string
		var created, updated int64
		origin := &run.Origin
		if err = rows.Scan(
			&run.RunID,
			&run.WorkflowID,
			&run.StageID,
			&run.Status,
			&run.Revision,
			&run.OrchestratorID,
			&desc,
			&run.Agent,
			&run.SessionID,
			&run.SuccessorID,
			&origin.Initiator,
			&origin.CWD,
			&origin.PhysicalCWD,
			&origin.GitCommonDir,
			&created,
			&updated,
		); err != nil {
			return nil, fmt.Errorf("read Operator run: %w", err)
		}
		if desc != "" {
			run.Description = mo.Some(desc)
		}
		run.CreatedAt, run.UpdatedAt = time.UnixMilli(created).UTC(), time.UnixMilli(updated).UTC()
		runs = append(runs, run)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}
	ids := make([]string, len(runs))
	for i := range runs {
		ids[i] = runs[i].RunID
	}
	eventsByRun, err := s.loadRunEvents(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i := range runs {
		events := eventsByRun[runs[i].RunID]
		runs[i].Events = events
		runs[i].StageSummary = currentStageSummary(events)
	}
	return runs, nil
}
