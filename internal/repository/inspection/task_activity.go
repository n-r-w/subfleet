package inspection

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/repository/execution/viewrow"
	"github.com/n-r-w/subfleet/internal/repository/workflow/eventrow"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

const (
	settlementKinds = `('` + string(execution.TurnFinished) + `','` +
		string(execution.SteeringFailed) + `','` + string(execution.SubmissionFailed) + `')`
	settlementOutcome = `CASE WHEN x.kind IN ('` + string(execution.SubmissionFailed) + `','` +
		string(execution.SteeringFailed) + `') THEN '` + string(execution.Failed) + `'
 WHEN x.kind='` + string(execution.TurnFinished) + `' THEN json_extract(x.payload_json,'$.outcome') END`
)

// ListOutcomeRows compares only committed settlements and workflow exits. A new
// prompt, wait, release or arbitrary output cannot clear or manufacture a badge.
func (s *Service) ListOutcomeRows(ctx context.Context) (_ []webmonitor.OutcomeRow, err error) {
	const query = `WITH outcomes AS (
 SELECT a.task_id,a.cursor,` + settlementOutcome + ` AS outcome
 FROM session_events x JOIN session_activity a ON a.session_id=x.session_id AND a.seq=x.seq
 WHERE x.kind IN ` + settlementKinds + `
 UNION ALL
 SELECT a.task_id,a.cursor,NULL FROM workflow_events e
 JOIN session_activity a ON a.run_id=e.run_id AND a.revision=e.revision
 WHERE e.kind='` + string(workflow.EventExit) + `'
 ) SELECT task_id,max(cursor),max(cursor) FILTER (WHERE outcome='` + string(execution.Failed) + `')
 FROM outcomes GROUP BY task_id ORDER BY max(cursor) DESC`
	rows, err := s.reader.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("query task outcomes: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var marks []webmonitor.OutcomeRow
	for rows.Next() {
		var mark webmonitor.OutcomeRow
		if err = rows.Scan(&mark.ID, &mark.Cursor, &mark.FailureCursor); err != nil {
			return nil, fmt.Errorf("scan task outcome: %w", err)
		}
		marks = append(marks, mark)
	}
	return marks, rows.Err()
}

func taskSessions(ctx context.Context, tx *sql.Tx, id string) (_ []webmonitor.SessionRecord, err error) {
	const query = `WITH RECURSIVE ` + rootSessionsAllCTE + `
 SELECT ` + webSessionBaseColumns + `, 0, 1` + webSessionLaunchColumns + viewrow.CurrentResult + `
 JOIN roots rt ON rt.session_id=s.id
 JOIN orchestrators so ON so.id=s.orchestrator_id
 WHERE rt.root_orchestrator_id=? ORDER BY s.rowid`
	rows, err := tx.QueryContext(ctx, query, id)
	if err != nil {
		return nil, fmt.Errorf("query task sessions: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var sessions []webmonitor.SessionRecord
	for rows.Next() {
		record, _, scanErr := scanWebSession(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("scan task session: %w", scanErr)
		}
		sessions = append(sessions, record)
	}
	return sessions, rows.Err()
}

// Read observed delegation and workflow milestones only. Detailed session
// transcripts stay on the session endpoint, including all intermediate output.
func taskTimeline(
	ctx context.Context,
	tx *sql.Tx,
	q webmonitor.TaskRead,
) (_ []webmonitor.ActivityRow, _ bool, err error) {
	const query = `SELECT a.cursor,a.session_id,coalesce(x.prompt_number,a.prompt_number),
 coalesce(x.kind,'` + string(execution.WorkflowEvent) + `'),coalesce(x.created_at_ms,a.created_at_ms),
 ` + settlementOutcome + `,` + eventrow.Columns + `
 FROM session_activity a
 LEFT JOIN session_events x ON x.session_id=a.session_id AND x.seq=a.execution_seq
 LEFT JOIN workflow_events e ON e.run_id=a.run_id AND e.revision=a.revision
 WHERE a.task_id=? AND a.cursor<? AND (a.run_id IS NOT NULL OR x.kind IN ` + settlementKinds + `
 OR x.kind IN ('` + string(execution.SessionCreated) + `','` + string(execution.TurnAccepted) + `',
 '` + string(execution.TurnSteered) + `'))
 ORDER BY a.cursor DESC LIMIT ?`
	rows, err := tx.QueryContext(ctx, query, q.ID, q.Before.OrElse(math.MaxInt64), q.Limit+1)
	if err != nil {
		return nil, false, fmt.Errorf("query task timeline: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var timeline []webmonitor.ActivityRow
	more := false
	for rows.Next() {
		if len(timeline) == q.Limit {
			more = true
			break
		}
		var item webmonitor.ActivityRow
		var ms int64
		event, scanErr := eventrow.Scan(
			rows,
			&item.Cursor,
			&item.SessionID,
			&item.PromptNumber,
			&item.Kind,
			&ms,
			&item.Outcome,
		)
		if scanErr != nil {
			return nil, false, fmt.Errorf("scan task activity: %w", scanErr)
		}
		item.CreatedAt = time.UnixMilli(ms).UTC()
		item.Workflow = event
		timeline = append(timeline, item)
	}
	slices.Reverse(timeline)
	return timeline, more, rows.Err()
}
