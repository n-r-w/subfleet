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
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/pkg/jsonopts"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/repository/execution/viewrow"
	"github.com/n-r-w/subfleet/internal/repository/taskroot"
	"github.com/n-r-w/subfleet/internal/repository/workflow/eventrow"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// SQL expressions classifying terminal execution events and extracting their settlement outcomes.
const (
	settlementKinds = `('` + string(execution.TurnFinished) + `','` +
		string(execution.SteeringFailed) + `','` + string(execution.SubmissionFailed) + `')`
	directChildSettlement = `cs.id IS NOT NULL AND x.kind IN ` + settlementKinds
	settlementOutcome     = `CASE WHEN x.kind IN ` + settlementKinds + ` THEN
 CASE WHEN x.kind='` + string(execution.TurnFinished) + `' THEN json_extract(x.payload_json,'$.outcome')
 WHEN json_extract(x.payload_json,'$.outcome')='` + string(execution.Stopped) + `'
 THEN '` + string(execution.Stopped) + `'
 ELSE '` + string(execution.Failed) + `' END END`
)

// ListOutcomeRows projects checkout freshness and operator attention on the same committed activity sequence.
func (s *Service) ListOutcomeRows(ctx context.Context) (_ []webmonitor.OutcomeRow, err error) {
	// SQLite's default trim removes only ASCII spaces. Use Unicode White_Space, as Go's strings.TrimSpace does.
	const whitespace = "\t\n\v\f\r \u0085\u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005" +
		"\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000"
	// Include managed roots with no settlement, then probe backwards for text newer than their settled attention.
	const query = `WITH delegated AS (
 SELECT a.task_id,a.cursor,` + settlementOutcome + ` AS outcome
 FROM session_events x JOIN session_activity a ON a.session_id=x.session_id AND a.seq=x.seq
 WHERE x.kind IN ` + settlementKinds + `
 ), facts(task_id,cursor,managed_attention,external_attention,outcome) AS (
 SELECT task_id,cursor,0,outcome='` + string(execution.Failed) + `',outcome FROM delegated
 UNION ALL
 SELECT a.task_id,a.cursor,0,a.session_id IS NULL,NULL FROM workflow_events e
 JOIN session_activity a ON a.run_id=e.run_id AND a.revision=e.revision
 WHERE e.kind='` + string(workflow.EventExit) + `'
 UNION ALL
 SELECT a.task_id,a.cursor,m.owner=a.task_id,0,m.outcome FROM managed_events m
 JOIN session_activity a ON a.managed_event=m.id WHERE m.outcome IS NOT NULL
 UNION ALL
 SELECT orchestrator_id,NULL,0,0,NULL FROM managed_chats
 ), eligible AS (
 SELECT task_id,cursor,outcome,chat.orchestrator_id IS NOT NULL AS managed,
   CASE WHEN chat.orchestrator_id IS NOT NULL THEN managed_attention ELSE external_attention END AS attention
 FROM facts
 LEFT JOIN managed_chats chat ON chat.orchestrator_id=task_id
 LEFT JOIN orchestrators root ON root.id=task_id
 LEFT JOIN workflow_runs standalone ON standalone.id=task_id
   AND standalone.orchestrator_id IS NULL AND standalone.session_id IS NULL
 WHERE root.archived_at_ms IS NULL AND standalone.archived_at_ms IS NULL
 ), settlements AS (
 SELECT task_id,managed,coalesce(max(cursor),0) AS freshness,
   coalesce(max(cursor) FILTER (WHERE attention),0) AS attention,
   max(cursor) FILTER (WHERE attention AND outcome='` + string(execution.Failed) + `') AS failure
 FROM eligible GROUP BY task_id,managed
 ), marks AS MATERIALIZED (
 SELECT task_id,freshness,failure,coalesce(CASE WHEN managed THEN (
   SELECT a.cursor FROM session_activity a JOIN managed_events m ON m.id=a.managed_event
   WHERE a.task_id=settlements.task_id AND a.cursor>settlements.attention AND m.owner=settlements.task_id
   AND m.kind='` + string(execution.Text) + `' AND trim(m.body,?)<>''
   ORDER BY a.cursor DESC LIMIT 1
 ) END, attention) AS attention
 FROM settlements
 ) SELECT task_id,freshness,attention,failure FROM marks
 WHERE freshness>0 OR attention>0 ORDER BY max(freshness,attention) DESC`
	rows, err := s.reader.QueryContext(ctx, query, whitespace)
	if err != nil {
		return nil, fmt.Errorf("query task outcomes: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var marks []webmonitor.OutcomeRow
	for rows.Next() {
		var mark webmonitor.OutcomeRow
		if err = rows.Scan(&mark.ID, &mark.Cursor, &mark.AttentionCursor, &mark.FailureCursor); err != nil {
			return nil, fmt.Errorf("scan task outcome: %w", err)
		}
		marks = append(marks, mark)
	}
	return marks, rows.Err()
}

// taskSessions loads all sessions belonging to the task rooted at id in creation order.
func taskSessions(ctx context.Context, tx dbtx, id string) (_ []webmonitor.SessionRecord, err error) {
	query := `WITH RECURSIVE ` + rootSessionsAllCTE + `
 SELECT ` + webSessionBaseColumns() + webSessionLaunchColumns + viewrow.CurrentResult + `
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
		record, scanErr := scanWebSession(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("scan task session: %w", scanErr)
		}
		sessions = append(sessions, record)
	}
	return sessions, rows.Err()
}

// ReadTaskBatch reads snapshot activity without replaying individual journal phases.
func (s *readSnapshot) ReadTaskBatch(ctx context.Context, batch webmonitor.TaskBatch) (webmonitor.ActivityPage, error) {
	return taskSlice(ctx, s.tx, batch, false)
}

// ReadTaskActivity drains committed facts after a task-local high-water mark.
// A cursor from a different task cannot silently skip this task's messages.
func (s *Service) ReadTaskActivity(
	ctx context.Context,
	id string,
	after int64,
	limit int,
) (_ webmonitor.ActivityPage, _ bool, err error) {
	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{
		Isolation: sql.LevelDefault,
		ReadOnly:  true,
	})
	if err != nil {
		return webmonitor.ActivityPage{}, false, err
	}
	defer func() {
		if rb := tx.Rollback(); rb != nil && !errors.Is(rb, sql.ErrTxDone) {
			err = errors.Join(err, rb)
		}
	}()
	const check = `WITH ` + taskroot.NavigationCTE + `
 SELECT EXISTS(SELECT 1 FROM navigation_roots WHERE id=?1) AND
 (?2=0 OR EXISTS(SELECT 1 FROM session_activity WHERE task_id=?1 AND cursor=?2))`
	var valid bool
	if err = tx.QueryRowContext(ctx, check, id, after).Scan(&valid); err != nil || !valid {
		return webmonitor.ActivityPage{}, !valid, err
	}
	page, err := taskSlice(ctx, tx, webmonitor.TaskBatch{
		ID:        id,
		Boundary:  after,
		Through:   math.MaxInt64,
		Limit:     limit,
		Direction: webmonitor.Forward,
		Evidence:  nil,
	}, true)
	return page, false, err
}

// taskCandidateSource contains only the joins needed to decide membership in the task stream.
const taskCandidateSource = `
 FROM session_activity a
 LEFT JOIN session_events x ON x.session_id=a.session_id AND x.seq=a.execution_seq
 LEFT JOIN sessions cs ON cs.id=a.session_id AND cs.orchestrator_id=a.task_id
 LEFT JOIN managed_events m ON m.id=a.managed_event
 LEFT JOIN managed_calls t ON t.id=a.call_id
 `

// taskCandidateFilter is shared by body reads and header-only rank reads.
func taskCandidateFilter() string {
	return ` WHERE a.task_id=? AND (
 (a.call_id IS NOT NULL AND t.caller_session IS NULL AND t.tool IN ` + verifiedToolsSQL() + `
 AND (? OR a.phase='tool_call'))
 OR (a.call_id IS NOT NULL AND t.caller_session IS NULL AND ` + visibleDiagnosticTool + `
 AND t.tool NOT IN ` + verifiedToolsSQL() + `
 AND a.phase='tool_result'
 AND a.diagnostic IS NOT NULL AND a.diagnostic!='' AND NOT EXISTS (
 SELECT 1 FROM session_activity effect WHERE effect.call_id=a.call_id AND effect.phase='tool_effect'))
 OR m.id IS NOT NULL OR (a.run_id IS NOT NULL AND a.session_id IS NULL)
 OR (` + directChildSettlement + `)
 OR (cs.id IS NOT NULL AND x.kind IN ('` + string(execution.SessionCreated) + `',
 '` + string(execution.TurnAccepted) + `','` + string(execution.TurnSteered) + `') AND NOT EXISTS (
 SELECT 1 FROM managed_calls c JOIN execution_attempts p
 ON p.session_id=c.target_id AND p.attempt_id=c.target_attempt
 WHERE c.target_id=x.session_id AND (p.evidence_seq=x.seq
 OR (x.kind='` + string(execution.SessionCreated) + `' AND c.tool='` + delegation.Start + `')))))
 `
}

// ReadTaskCursors reads only the positions of eligible REST candidates from the committed snapshot.
func (s *readSnapshot) ReadTaskCursors(ctx context.Context, id string) ([]int64, error) {
	query := `SELECT a.cursor ` + taskCandidateSource + taskCandidateFilter() + ` ORDER BY a.cursor`
	return readHistoryCursors(ctx, s.tx, query, id, false)
}

// Managed delivery text and member lookups are shared by the timeline and text-only history readers.
const (
	managedInputText     = `coalesce(CASE WHEN m.kind='input_sent' THEN msg.body ELSE m.body END,'')`
	managedInputDelivery = `CASE WHEN m.kind='input_sent' AND EXISTS (
 SELECT 1 FROM managed_events u WHERE u.owner=m.owner AND u.attempt_id=m.attempt_id
 AND u.item_id=m.item_id AND u.kind='turn_accepted') THEN 'dispatching'
 WHEN m.kind IN ('input_sent','turn_accepted','turn_finished') THEN coalesce(i.delivery,'') ELSE '' END`
	managedInputMembers = `LEFT JOIN managed_members g ON m.kind='input_sent' AND g.owner=m.owner
 AND g.attempt_id=m.attempt_id AND g.item_id=m.item_id
 LEFT JOIN managed_messages msg ON msg.owner=g.owner AND msg.id=g.message_id`
)

// taskSlice reads one bounded page of task activity before or after boundary and enriches verified delegation actions.
func taskSlice(
	ctx context.Context,
	tx dbtx,
	batch webmonitor.TaskBatch,
	streamPhases bool,
) (_ webmonitor.ActivityPage, err error) {
	query := `SELECT a.cursor,a.session_id,a.seq,coalesce(x.prompt_number,a.prompt_number),
 coalesce(a.phase,m.kind,x.kind,'` + string(execution.WorkflowEvent) + `'),coalesce(x.created_at_ms,a.created_at_ms),
 coalesce(started_act.created_at_ms,call_start.created_at_ms),
 ` + "coalesce(m.outcome," + settlementOutcome + `),
 case when m.outcome='stopped' then 'user' else json_extract(x.payload_json,'$.stopped_by') end,
 m.id,coalesce(o.physical_cwd,''),coalesce(t.attempt_id,m.attempt_id,0),
 coalesce(a.call_id,m.item_id,''),coalesce(w.attempt_id,0),
 ` + managedInputText + `,
 CASE WHEN m.kind='input_sent' THEN msg.id ELSE 0 END,
 CASE WHEN m.kind='input_sent' THEN msg.images ELSE op.images END,
 ` + managedInputDelivery + `,coalesce(m.delta,0),coalesce(a.call_id,''),coalesce(t.tool,m.tool,started.tool,''),
 coalesce(t.target_id,''),coalesce(a.diagnostic,m.diagnostic,''),
 coalesce(m.tool_id,''),coalesce(m.tool_subject,CASE WHEN m.tool_args IS NULL THEN started.tool_subject END,''),
 coalesce(m.tool_args,started.tool_args),coalesce(m.tool_failed,0),coalesce(m.tool_background,0),
 m.interrupted_answer_id,coalesce(m.tool_server,started.tool_server,''),coalesce(m.tool_output,''),
 ` + childSettlementColumns + `,
 ` + eventrow.Columns + `
 ` + taskCandidateSource + childSettlementResult + `
 LEFT JOIN workflow_events e ON e.run_id=a.run_id AND e.revision=a.revision
 ` + nativeStartJoin + `
 LEFT JOIN session_activity started_act ON started_act.managed_event=started.id
 LEFT JOIN orchestrators o ON o.id=m.owner
 LEFT JOIN managed_attempts i ON i.owner=m.owner AND i.id=m.attempt_id
 LEFT JOIN managed_operations op ON m.kind='` + string(execution.TurnSteered) + `'
 AND op.id=m.item_id AND op.owner=m.owner
 ` + managedInputMembers + `
 LEFT JOIN session_activity call_start ON call_start.call_id=a.call_id AND call_start.phase='tool_call'
 AND a.phase='tool_result' AND t.tool NOT IN ` + verifiedToolsSQL() + `
 LEFT JOIN session_activity eff ON ` + workflowEffectPosition + ` AND eff.phase='tool_effect'
 LEFT JOIN managed_calls w ON w.id=eff.call_id AND w.target_id=a.run_id AND w.owner=a.task_id
 ` + taskCandidateFilter()
	const previous = " AND a.cursor<? ORDER BY a.cursor DESC LIMIT ?"
	const following = " AND a.cursor>? AND a.cursor<=? ORDER BY a.cursor LIMIT ?"
	order := previous
	args := []any{batch.ID, streamPhases, batch.Boundary}
	if batch.Direction == webmonitor.Forward {
		order = following
		args = append(args, batch.Through)
	}
	rows, err := tx.QueryContext(ctx, query+order, append(args, batch.Limit+1)...)
	if err != nil {
		return webmonitor.ActivityPage{}, fmt.Errorf("query task timeline: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var timeline []webmonitor.ActivityRow
	more := false
	for rows.Next() {
		if len(timeline) == batch.Limit {
			more = true
			break
		}
		item, scanErr := scanTaskActivity(rows)
		if scanErr != nil {
			return webmonitor.ActivityPage{}, scanErr
		}
		timeline = append(timeline, item)
	}
	if batch.Direction == webmonitor.Backward {
		slices.Reverse(timeline)
	}
	if readErr := errors.Join(rows.Err(), rows.Close()); readErr != nil {
		return webmonitor.ActivityPage{}, readErr
	}
	if actionErr := projectActions(ctx, tx, timeline, streamPhases); actionErr != nil {
		return webmonitor.ActivityPage{}, actionErr
	}
	attempts, err := taskAttemptEvidence(ctx, tx, batch.ID, timeline, batch.Evidence)
	return webmonitor.ActivityPage{
		Rows:     timeline,
		Attempts: attempts,
		More:     more,
	}, err
}

// scanTaskActivity decodes one fact without changing its position in the task stream.
func scanTaskActivity(rows *sql.Rows) (webmonitor.ActivityRow, error) {
	var item webmonitor.ActivityRow
	var fact chat.Item
	var settlement childSettlementRow
	var images, toolArgs []byte
	var eventID mo.Option[int64]
	var ms int64
	var startedMS sql.NullInt64
	event, scanErr := eventrow.Scan(
		rows,
		&item.Cursor,
		&item.SessionID, &item.Seq,
		&item.PromptNumber,
		&item.Kind,
		&ms, &startedMS,
		&item.Outcome, &item.StoppedBy,
		&eventID, &item.ManagedCWD,
		&fact.AttemptID,
		&fact.ID,
		&item.AttemptID,
		&fact.Text, &fact.MessageID, &images,
		&fact.Delivery,
		&fact.Delta,
		&fact.CallID,
		&fact.Tool,
		&fact.TargetID,
		&fact.Diagnostic, &fact.ToolID, &fact.ToolSubject, &toolArgs, &fact.ToolFailed, &fact.ToolBackground,
		&fact.InterruptedAnswerID, &fact.ToolServer, &fact.ToolOutput,
		&settlement.ID, &settlement.Agent, &settlement.Description, &settlement.Prompt,
		&settlement.Outcome, &settlement.Payload, &settlement.Response,
	)
	if scanErr != nil {
		return webmonitor.ActivityRow{}, fmt.Errorf("scan task activity: %w", scanErr)
	}
	item.CreatedAt, item.CompletedAt = taskActivityTiming(ms, startedMS)
	item.Workflow = event
	if settlement.ID.IsSome() && settlement.Payload != nil {
		value, decodeErr := decodeChildSettlement(&settlement)
		if decodeErr != nil {
			return webmonitor.ActivityRow{}, decodeErr
		}
		item.ChildSettlement = mo.Some(value)
	}
	if len(images) > 0 {
		if decodeErr := json.Unmarshal(images, &fact.Images); decodeErr != nil {
			return webmonitor.ActivityRow{}, decodeErr
		}
	}
	if len(toolArgs) > 0 {
		if decodeErr := json.Unmarshal(toolArgs, &fact.ToolArgs, jsonopts.PreserveNumbers()); decodeErr != nil {
			return webmonitor.ActivityRow{}, decodeErr
		}
	}
	if fact.AttemptID != 0 {
		item.AttemptID = fact.AttemptID
	}
	item.Chat = mo.TupleToOption(fact, eventID.IsSome() || fact.CallID != "")
	return item, nil
}

// taskActivityTiming returns an interval only for a result with an observed call start.
func taskActivityTiming(activityMS int64, startMS sql.NullInt64) (time.Time, mo.Option[time.Time]) {
	at := time.UnixMilli(activityMS).UTC()
	if startMS.Valid {
		return time.UnixMilli(startMS.Int64).UTC(), mo.Some(at)
	}
	return at, mo.None[time.Time]()
}
