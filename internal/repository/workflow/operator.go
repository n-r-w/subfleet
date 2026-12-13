package workflow

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	"github.com/n-r-w/subfleet/internal/usecase/operator"
)

// ListOperatorRuns selects active and recently closed progress independently of session activity.
func (s *Service) ListOperatorRuns(
	ctx context.Context,
	scope operator.Scope,
	closedSince time.Time,
) (_ []operator.RunRecord, err error) {
	const active = "s.status='" + workflow.Active + "'"
	const query = `SELECT id,workflow_id,stage_id,status,revision,agent,session_id,successor_id,
 initiator,cwd,physical_cwd,git_common_dir,created_at_ms,updated_at_ms FROM workflow_runs s
 WHERE %s AND (` + active + ` OR updated_at_ms>=?)
 ORDER BY (` + active + `) DESC,updated_at_ms DESC,id`
	filter, args := sqlite.VisibilityFilter(scope)
	rows, err := s.db.Reader.QueryContext(ctx, fmt.Sprintf(query, filter), append(args, closedSince.UnixMilli())...)
	if err != nil {
		return nil, fmt.Errorf("query Operator runs: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var runs []operator.RunRecord
	for rows.Next() {
		var run operator.RunRecord
		var created, updated int64
		origin := &run.Origin
		if err = rows.Scan(
			&run.RunID,
			&run.WorkflowID,
			&run.StageID,
			&run.Status,
			&run.Revision,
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
		run.CreatedAt, run.UpdatedAt = time.UnixMilli(created).UTC(), time.UnixMilli(updated).UTC()
		runs = append(runs, run)
	}
	return runs, rows.Err()
}
