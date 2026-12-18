package inspection

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/repository/execution/viewrow"
	"github.com/n-r-w/subfleet/internal/repository/workflow/eventrow"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

const (
	settlementKinds = `('` + string(execution.TurnFinished) + `','` +
		string(execution.SteeringFailed) + `','` + string(execution.SubmissionFailed) + `')`
	settlementOutcome = `CASE WHEN json_extract(x.payload_json,'$.outcome')='stopped' THEN 'stopped'
 WHEN x.kind IN ('` + string(execution.SubmissionFailed) + `','` +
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
 UNION ALL
 SELECT a.task_id,a.cursor,m.outcome FROM managed_events m JOIN session_activity a ON a.managed_event=m.id
 WHERE m.outcome IS NOT NULL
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
	return taskSlice(ctx, tx, q.ID, q.Before.OrElse(math.MaxInt64), q.Limit, false)
}

// ReadTaskActivity drains committed facts after a task-local high-water mark.
// A cursor from a different task cannot silently skip this task's messages.
func (s *Service) ReadTaskActivity(
	ctx context.Context,
	id string,
	after int64,
	limit int,
) (_ []webmonitor.ActivityRow, _ bool, err error) {
	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{
		Isolation: sql.LevelDefault,
		ReadOnly:  true,
	})
	if err != nil {
		return nil, false, err
	}
	defer func() {
		if rb := tx.Rollback(); rb != nil && !errors.Is(rb, sql.ErrTxDone) {
			err = errors.Join(err, rb)
		}
	}()
	if after != 0 {
		const check = `SELECT EXISTS(SELECT 1 FROM session_activity WHERE task_id=? AND cursor=?)`
		var valid bool
		if err = tx.QueryRowContext(ctx, check, id, after).Scan(&valid); err != nil || !valid {
			return nil, !valid, err
		}
	}
	rows, _, err := taskSlice(ctx, tx, id, after, limit, true)
	return rows, false, err
}

func taskSlice(
	ctx context.Context,
	tx *sql.Tx,
	id string,
	boundary int64,
	limit int,
	forward bool,
) (_ []webmonitor.ActivityRow, _ bool, err error) {
	const query = `SELECT a.cursor,a.session_id,coalesce(x.prompt_number,a.prompt_number),
 coalesce(m.kind,x.kind,'` + string(execution.WorkflowEvent) + `'),coalesce(x.created_at_ms,a.created_at_ms),
 ` + "coalesce(m.outcome," + settlementOutcome + `),
 case when m.outcome='stopped' then 'user' else json_extract(x.payload_json,'$.stopped_by') end,
 m.id,coalesce(m.attempt_id,0),coalesce(m.item_id,''),
 coalesce(CASE WHEN m.kind='input_sent' THEN msg.body ELSE m.body END,''),
 CASE WHEN m.kind='input_sent' THEN msg.id ELSE 0 END,
 CASE WHEN m.kind='input_sent' THEN msg.images ELSE op.images END,
 coalesce(i.delivery,''),coalesce(m.delta,0),coalesce(m.call_id,''),coalesce(t.tool,m.tool,''),
 coalesce(t.target_id,''),coalesce(m.diagnostic,''),` + eventrow.Columns + `
 FROM session_activity a
 LEFT JOIN session_events x ON x.session_id=a.session_id AND x.seq=a.execution_seq
 LEFT JOIN workflow_events e ON e.run_id=a.run_id AND e.revision=a.revision
 LEFT JOIN managed_events m ON m.id=a.managed_event
 LEFT JOIN managed_attempts i ON i.owner=m.owner AND i.id=m.attempt_id
 LEFT JOIN managed_operations op ON m.kind='` + string(execution.TurnSteered) + `'
 AND op.id=m.item_id AND op.owner=m.owner
 LEFT JOIN managed_messages msg ON msg.owner=i.owner AND msg.id=i.message_id
 LEFT JOIN managed_calls t ON t.id=m.call_id
 WHERE a.task_id=? AND (m.id IS NOT NULL OR a.run_id IS NOT NULL OR x.kind IN ` + settlementKinds + `
 OR x.kind IN ('` + string(execution.SessionCreated) + `','` + string(execution.TurnAccepted) + `',
 '` + string(execution.TurnSteered) + `'))
 `
	const previous = " AND a.cursor<? ORDER BY a.cursor DESC LIMIT ?"
	const following = " AND a.cursor>? ORDER BY a.cursor LIMIT ?"
	order := previous
	if forward {
		order = following
	}
	rows, err := tx.QueryContext(ctx, query+order, id, boundary, limit+1)
	if err != nil {
		return nil, false, fmt.Errorf("query task timeline: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var timeline []webmonitor.ActivityRow
	more := false
	for rows.Next() {
		if len(timeline) == limit {
			more = true
			break
		}
		var item webmonitor.ActivityRow
		var fact chat.Item
		var images []byte
		var eventID mo.Option[int64]
		var ms int64
		event, scanErr := eventrow.Scan(
			rows,
			&item.Cursor,
			&item.SessionID,
			&item.PromptNumber,
			&item.Kind,
			&ms,
			&item.Outcome, &item.StoppedBy,
			&eventID,
			&fact.AttemptID,
			&fact.ID,
			&fact.Text, &fact.MessageID, &images,
			&fact.Delivery,
			&fact.Delta,
			&fact.CallID,
			&fact.Tool,
			&fact.TargetID,
			&fact.Diagnostic,
		)
		if scanErr != nil {
			return nil, false, fmt.Errorf("scan task activity: %w", scanErr)
		}
		item.CreatedAt = time.UnixMilli(ms).UTC()
		item.Workflow = event
		if len(images) > 0 {
			if decodeErr := json.Unmarshal(images, &fact.Images); decodeErr != nil {
				return nil, false, decodeErr
			}
		}
		item.Chat = mo.TupleToOption(fact, eventID.IsSome())
		timeline = append(timeline, item)
	}
	if !forward {
		slices.Reverse(timeline)
	}
	return timeline, more, rows.Err()
}
