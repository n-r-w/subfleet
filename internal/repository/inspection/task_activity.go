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
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
	"github.com/n-r-w/subfleet/internal/repository/execution/viewrow"
	"github.com/n-r-w/subfleet/internal/repository/taskroot"
	"github.com/n-r-w/subfleet/internal/repository/workflow/eventrow"
	"github.com/n-r-w/subfleet/internal/repository/workspace/workspacetx"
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

// outcomeWhitespace matches strings.TrimSpace's Unicode set; SQLite's default trim removes only ASCII spaces.
const outcomeWhitespace = "\t\n\v\f\r \u0085\u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005" +
	"\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000"

// taskOutcomeQuery builds the SQL projection for freshness, quiet attention, and managed root work facts.
func taskOutcomeQuery() string {
	return `WITH ` + taskroot.NavigationCTE + `,
 delegated AS (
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
   max(cursor) FILTER (WHERE attention AND outcome='` + string(execution.Failed) + `') AS failure,
   coalesce(max(cursor) FILTER (WHERE attention AND outcome='` + string(execution.Stopped) + `'),0) AS stopped,
   coalesce(max(cursor) FILTER (WHERE attention AND outcome IN (
     '` + string(execution.Completed) + `','` + string(execution.Failed) + `'
   )),0) AS terminal
 FROM eligible GROUP BY task_id,managed
 ), marks AS MATERIALIZED (
 SELECT settlements.task_id,settlements.managed,settlements.freshness,settlements.failure,
   settlements.stopped,settlements.terminal,
   coalesce(CASE WHEN settlements.managed THEN (
     SELECT a.cursor FROM session_activity a JOIN managed_events m ON m.id=a.managed_event
     WHERE a.task_id=settlements.task_id AND a.cursor>settlements.attention AND m.owner=settlements.task_id
     AND m.kind='` + string(execution.Text) + `' AND trim(m.body,?)<>''
     ORDER BY a.cursor DESC LIMIT 1
   ) END, settlements.attention) AS attention
 FROM settlements
 ) SELECT m.task_id,m.freshness,m.attention,m.failure,m.managed,m.terminal,m.stopped,
          coalesce(conv.status,''),
          ` + admittedOperationIDSubquery("m.task_id", chat.Compact) + `,
          ` + admittedOperationIDSubquery("m.task_id", chat.Native) + `,
          coalesce(n.origin_git_common_dir,''),coalesce(n.origin_physical_cwd,'')
 FROM marks m
 LEFT JOIN managed_conversations conv ON conv.owner=m.task_id
 LEFT JOIN navigation_roots n ON n.id=m.task_id
 WHERE m.freshness>0 OR m.attention>0 ORDER BY max(m.freshness,m.attention) DESC`
}

// ListOutcomeRows projects checkout freshness, quiet attention, and terminal alerts on the same activity sequence.
func (s *Service) ListOutcomeRows(ctx context.Context) ([]webmonitor.OutcomeRow, error) {
	var marks []webmonitor.OutcomeRow
	err := s.withReadSnapshot(ctx, func(read *readSnapshot) (readErr error) {
		memberships, err := workspacetx.LoadProjectGroupMembershipsTx(ctx, read.tx)
		if err != nil {
			return err
		}
		rows, err := read.tx.QueryContext(ctx, taskOutcomeQuery(), outcomeWhitespace)
		if err != nil {
			return fmt.Errorf("query task outcomes: %w", err)
		}
		defer func() { readErr = errors.Join(readErr, rows.Close()) }()
		for rows.Next() {
			var mark webmonitor.OutcomeRow
			var managed bool
			var terminal, stopped int64
			var chatState chat.State
			var nativeID mo.Option[string]
			var gitCommonDir, physicalCWD string
			if scanErr := rows.Scan(
				&mark.ID,
				&mark.Cursor,
				&mark.AttentionCursor,
				&mark.FailureCursor,
				&managed,
				&terminal,
				&stopped,
				&chatState.Status,
				&chatState.Compaction,
				&nativeID,
				&gitCommonDir,
				&physicalCWD,
			); scanErr != nil {
				return fmt.Errorf("scan task outcome: %w", scanErr)
			}
			// Reuse chat.State.HasWork as the single owner deciding whether managed root work is still active.
			attachActiveNative(&chatState, nativeID)
			if !managed {
				mark.AlertCursor = mo.TupleToOption(mark.AttentionCursor, mark.AttentionCursor > 0)
			} else if !chatState.HasWork() && terminal > stopped {
				mark.AlertCursor = mo.Some(terminal)
			}
			mark.ProjectKey = projectid.Key(gitCommonDir, physicalCWD)
			mark.GroupIDs = slices.Clone(memberships[mark.ProjectKey])
			marks = append(marks, mark)
		}
		return rows.Err()
	})
	return marks, err
}

// taskSessionsQuery walks only the requested task, retaining each direct session's project identity.
func taskSessionsQuery() string {
	return `WITH RECURSIVE task_session_tree(session_id,root_orchestrator_id,project_git_dir,project_dir) AS (
 SELECT s.id,o.id,coalesce(s.git_common_dir,''),
        CASE WHEN coalesce(s.git_common_dir,'')<>'' THEN '' ELSE s.physical_cwd END
 FROM orchestrators o JOIN sessions s ON s.orchestrator_id=o.id
 WHERE o.id=? AND o.parent_session_id IS NULL
 UNION
 SELECT child_s.id,t.root_orchestrator_id,t.project_git_dir,t.project_dir
 FROM task_session_tree t JOIN orchestrators child_o ON child_o.parent_session_id=t.session_id
 JOIN sessions child_s ON child_s.orchestrator_id=child_o.id
 )
 SELECT ` + webSessionBaseColumns() + webSessionLaunchColumns + viewrow.CurrentResult + `
 JOIN task_session_tree rt ON rt.session_id=s.id
 JOIN orchestrators so ON so.id=s.orchestrator_id
 ORDER BY s.rowid`
}

// taskSessions loads all sessions belonging to the task rooted at id in creation order.
func (s *readSnapshot) taskSessions(ctx context.Context, id string) ([]webmonitor.SessionRecord, error) {
	sessions, err := readCheckoutRows(ctx, s.tx, taskSessionsQuery(), scanWebSession, id)
	if err != nil {
		return nil, fmt.Errorf("read task sessions: %w", err)
	}
	if len(sessions) == 0 {
		return sessions, nil
	}
	eligible, err := s.sessionMemoryEligible(ctx, id)
	if err != nil {
		return nil, err
	}
	for i := range sessions {
		sessions[i].MemoryEligible = eligible
	}
	return sessions, nil
}

// ReadTaskBatch reads snapshot activity without replaying individual journal phases.
func (s *readSnapshot) ReadTaskBatch(ctx context.Context, batch webmonitor.TaskBatch) (webmonitor.ActivityPage, error) {
	return taskSlice(ctx, s.tx, batch, false)
}

// taskRootExists checks scoped membership without loading workflow or origin projections.
func taskRootExists(ctx context.Context, tx dbtx, id string) (exists bool, err error) {
	const query = `WITH ` + taskroot.RootSeedCTE + `, ` + taskroot.ScopedVisibleRootsCTE +
		` SELECT EXISTS(SELECT 1 FROM roots)`
	err = tx.QueryRowContext(ctx, query, id).Scan(&exists)
	return exists, err
}

// ReadTaskActivity validates and drains a task's committed eligible backlog in one read snapshot.
func (s *Service) ReadTaskActivity(
	ctx context.Context, id string, after int64, limit, maxGap int,
) (page webmonitor.ActivityPage, status webmonitor.TaskActivityStatus, err error) {
	err = s.withReadSnapshot(ctx, func(read *readSnapshot) error {
		var readErr error
		status, readErr = taskActivityContinuity(ctx, read.tx, id, after, maxGap)
		if readErr != nil || status != webmonitor.TaskActivityOK || limit == 0 {
			return readErr
		}
		page, readErr = taskSlice(ctx, read.tx, webmonitor.TaskBatch{
			ID:        id,
			Boundary:  after,
			Through:   math.MaxInt64,
			Limit:     limit,
			Direction: webmonitor.Forward,
			Evidence:  nil,
		}, true)
		return readErr
	})
	return page, status, err
}

// taskActivityContinuity validates the source cursor before counting only replayable facts.
func taskActivityContinuity(
	ctx context.Context, tx dbtx, id string, after int64, maxGap int,
) (webmonitor.TaskActivityStatus, error) {
	exists, err := taskRootExists(ctx, tx, id)
	if err != nil || !exists {
		return webmonitor.TaskActivityMissing, err
	}
	if after != 0 {
		const validCursor = `SELECT EXISTS(SELECT 1 FROM session_activity WHERE task_id=? AND cursor=?)`
		if err = tx.QueryRowContext(ctx, validCursor, id, after).Scan(&exists); err != nil || !exists {
			return webmonitor.TaskActivityGap, err
		}
	}
	query := `SELECT count(*) FROM (` + taskCursorCandidates(` AND a.cursor>?3`) + ` LIMIT ?4)`
	var count int
	if countErr := tx.QueryRowContext(ctx, query, id, true, after, maxGap+1).Scan(&count); countErr != nil {
		return webmonitor.TaskActivityGap, countErr
	}
	if count > maxGap {
		return webmonitor.TaskActivityGap, nil
	}
	return webmonitor.TaskActivityOK, nil
}

// Candidate joins are shared between the body projection and cursor ranking.
const (
	taskActivitySource = ` FROM session_activity a`
	taskExecutionJoins = `
 LEFT JOIN session_events x ON x.session_id=a.session_id AND x.seq=a.execution_seq
 LEFT JOIN sessions cs ON cs.id=a.session_id AND cs.orchestrator_id=a.task_id`
	taskCallJoin = `
 LEFT JOIN managed_calls t ON t.id=a.call_id
 `
	taskCandidateSource = taskActivitySource + taskExecutionJoins + `
 LEFT JOIN managed_events m ON m.id=a.managed_event` + taskCallJoin
)

// Task candidates are partitioned by the mutually exclusive activity source enforced by SQLite.
const (
	taskDirectCandidate = `a.visibility <= CASE WHEN ?2 THEN 1 ELSE 0 END
 AND (a.managed_event IS NOT NULL OR (a.run_id IS NOT NULL AND a.session_id IS NULL))`
	taskExecutionCandidate = `(a.execution_seq IS NOT NULL AND ((` + directChildSettlement + `)
 OR (cs.id IS NOT NULL AND x.kind IN ('` + string(execution.SessionCreated) + `',
 '` + string(execution.TurnAccepted) + `','` + string(execution.TurnSteered) + `') AND NOT EXISTS (
 SELECT 1 FROM managed_calls c JOIN execution_attempts p
 ON p.session_id=c.target_id AND p.attempt_id=c.target_attempt
 WHERE c.target_id=x.session_id AND (p.evidence_seq=x.seq
 OR (x.kind='` + string(execution.SessionCreated) + `' AND c.tool='` + delegation.Start + `'))))))`
)

// taskCallCandidate includes visible call phases and unpaired diagnostics; ?2 enables live call phases.
func taskCallCandidate() string {
	return `(a.call_id IS NOT NULL AND t.caller_session IS NULL AND (
 (t.tool IN ` + verifiedToolsSQL() + ` AND (?2 OR a.phase='tool_call'))
 OR (` + visibleDiagnosticTool + `
 AND t.tool NOT IN ` + verifiedToolsSQL() + `
 AND a.phase='tool_result'
 AND a.diagnostic IS NOT NULL AND a.diagnostic!='' AND NOT EXISTS (
 SELECT 1 FROM session_activity effect WHERE effect.call_id=a.call_id AND effect.phase='tool_effect'))))`
}

// taskCursorCandidates ranks or counts eligible activity without probing managed payloads.
func taskCursorCandidates(cut string) string {
	const selectTaskCursor = `SELECT a.cursor` + taskActivitySource
	byTask := ` WHERE a.task_id=?1` + cut + ` AND `
	// Keep the direct arm scoped to one task even on databases dominated by that task.
	return selectTaskCursor + ` INDEXED BY task_cursor` + byTask + `(` + taskDirectCandidate + `)` +
		` UNION ALL ` + selectTaskCursor + taskCallJoin + byTask + taskCallCandidate() +
		` UNION ALL ` + selectTaskCursor + taskExecutionJoins + byTask + taskExecutionCandidate
}

// taskCursorsQuery ranks all eligible REST candidates in cursor order.
func taskCursorsQuery() string {
	return taskCursorCandidates("") + ` ORDER BY cursor`
}

// ReadTaskCursors reads only the positions of eligible REST candidates from the committed snapshot.
func (s *readSnapshot) ReadTaskCursors(ctx context.Context, id string) ([]int64, error) {
	return readHistoryCursors(ctx, s.tx, taskCursorsQuery(), id, false)
}

// Managed delivery text and member lookups are shared by the timeline and text-only history readers.
const (
	managedOrdinaryKinds = `('ordinary_posted','input_sent')`
	managedSteerKinds    = `('steer_posted','turn_steered')`
	managedInputText     = `coalesce(CASE WHEN m.kind IN ` + managedOrdinaryKinds + ` THEN msg.body
 WHEN m.kind IN ` + managedSteerKinds + ` THEN coalesce(op.input,m.body) ELSE m.body END,'')`
	managedSteerOperation = `LEFT JOIN managed_operations op ON m.kind IN ` + managedSteerKinds + `
 AND op.id=m.item_id AND op.owner=m.owner AND op.kind='steer'`
	managedOrdinaryOrigin = `LEFT JOIN managed_operations original ON original.owner=msg.owner
 AND original.item_id=msg.id AND original.kind IN ('send','queue')`
	managedInputDelivery = `CASE WHEN m.kind IN ` + managedOrdinaryKinds + ` OR m.kind IN ('turn_accepted','turn_finished')
 THEN coalesce(i.delivery,'') ELSE '' END`
	managedInputMembers = `LEFT JOIN managed_members g ON m.kind IN ` + managedOrdinaryKinds + ` AND g.owner=m.owner
 AND g.attempt_id=m.attempt_id AND g.item_id=m.item_id
 LEFT JOIN managed_messages msg ON msg.owner=g.owner AND msg.id=g.message_id`
)

// taskSliceQuery selects the eligible facts and their workflow, tool and settlement context.
func taskSliceQuery(streamPhases bool) string {
	columns, joins := taskToolHistoryColumns, taskToolHistoryJoins
	if streamPhases {
		columns, joins = taskToolLiveColumns, nativeStartJoin
	}
	// Probe the unique journal start only for diagnostic results; a join can scan sparse call keys after ANALYZE.
	diagnosticCallStart := `CASE WHEN a.phase='tool_result' AND a.call_id IS NOT NULL AND t.tool NOT IN ` +
		verifiedToolsSQL() + ` THEN (SELECT call_start.created_at_ms FROM session_activity call_start
 WHERE call_start.call_id=a.call_id AND call_start.phase='tool_call') END`
	return `SELECT a.cursor,a.session_id,a.seq,coalesce(x.prompt_number,a.prompt_number),
 coalesce(a.phase,m.kind,x.kind,'` + string(execution.WorkflowEvent) + `'),coalesce(x.created_at_ms,a.created_at_ms),
 coalesce(started_act.created_at_ms,` + diagnosticCallStart + `),
 ` + "coalesce(m.outcome," + settlementOutcome + `),
 case when m.outcome='stopped' then 'user' else json_extract(x.payload_json,'$.stopped_by') end,
 m.id,coalesce(o.physical_cwd,''),coalesce(m.owner=a.task_id AND o.archived_at_ms IS NULL,0),
 coalesce(t.attempt_id,m.attempt_id,0),
 coalesce(a.call_id,m.item_id,''),coalesce(w.attempt_id,0),
 ` + managedInputText + `,
 coalesce(msg.id,0),coalesce(msg.images,op.images),
 ` + managedInputDelivery + `,
 coalesce(original.id,op.id,CASE WHEN m.kind IN ` + managedSteerKinds + ` THEN m.item_id END,''),
 coalesce(msg.accepted_at_ms,op.accepted_at_ms),
 coalesce(CASE WHEN m.kind IN ` + managedOrdinaryKinds + ` THEN i.queue_revision END,0),
 coalesce(m.kind IN ` + managedOrdinaryKinds + ` AND i.id IS NOT NULL AND i.outcome IS NULL,0),
 coalesce(op.disposition,''),coalesce(op.diagnostic,CASE WHEN m.kind IN ` + managedOrdinaryKinds + `
 AND i.delivery IN ('refused','canceled','uncertain') THEN (
 SELECT coalesce(json_extract(CASE WHEN terminal.kind='outgoing_change' THEN terminal.body END,
 '$.exception.diagnostic'),terminal.diagnostic)
 FROM managed_events terminal WHERE terminal.owner=m.owner AND terminal.attempt_id=m.attempt_id
 AND (terminal.kind='outgoing_change' AND terminal.item_id='' OR
 terminal.outcome IS NOT NULL AND terminal.diagnostic IS NOT NULL)
 ORDER BY (terminal.kind='outgoing_change') DESC,terminal.id DESC LIMIT 1) END,''),
 coalesce(m.delta,0),coalesce(a.call_id,''),coalesce(t.tool,m.tool,started.tool,''),
 coalesce(t.target_id,''),coalesce(a.diagnostic,m.diagnostic,''),
 coalesce(m.tool_id,''),coalesce(m.tool_subject,CASE WHEN m.tool_args IS NULL THEN started.tool_subject END,''),
 coalesce(m.tool_args,started.tool_args),coalesce(m.tool_failed,0),
 m.interrupted_answer_id,coalesce(m.tool_server,started.tool_server,''),coalesce(m.tool_output,''),
 ` + columns + `,
 ` + childSettlementColumns + `,
 ` + eventrow.Columns + `
 ` + taskCandidateSource + childSettlementResult + `
 LEFT JOIN workflow_events e ON e.run_id=a.run_id AND e.revision=a.revision
 ` + joins + taskToolTerminalJoins + `
 LEFT JOIN session_activity started_act ON started_act.managed_event=started.id
 LEFT JOIN orchestrators o ON o.id=m.owner
 LEFT JOIN managed_attempts i ON i.owner=m.owner AND i.id=m.attempt_id
 ` + managedSteerOperation + `
 ` + managedInputMembers + `
 ` + managedOrdinaryOrigin + `
 LEFT JOIN session_activity eff ON ` + workflowEffectBeforeEvent + `
 AND a.run_id IS NOT NULL AND eff.phase='tool_effect'
 LEFT JOIN managed_calls w ON w.id=eff.call_id AND w.target_id=a.run_id AND w.owner=a.task_id
 WHERE a.task_id=?1 AND ((` + taskDirectCandidate + `)
 OR ` + taskCallCandidate() + ` OR ` + taskExecutionCandidate + `)`
}

// Paging clauses order each bounded candidate read by the corresponding timeline direction.
const (
	taskSlicePrevious  = ` AND a.cursor<?3 ORDER BY a.cursor DESC LIMIT ?4`
	taskSliceFollowing = ` AND a.cursor>?3 AND a.cursor<=?4 ORDER BY a.cursor LIMIT ?5`
)

// taskSlice reads one bounded page of task activity before or after boundary and enriches verified delegation actions.
func taskSlice(
	ctx context.Context,
	tx dbtx,
	batch webmonitor.TaskBatch,
	streamPhases bool,
) (_ webmonitor.ActivityPage, err error) {
	order := taskSlicePrevious
	args := []any{batch.ID, streamPhases, batch.Boundary}
	if batch.Direction == webmonitor.Forward {
		order = taskSliceFollowing
		args = append(args, batch.Through)
	}
	return readTaskActivityRows(
		ctx,
		tx,
		batch,
		streamPhases,
		taskSliceQuery(streamPhases)+order,
		append(args, batch.Limit+1)...)
}

// readTaskActivityRows scans a selected relation, then enriches its action and attempt evidence.
func readTaskActivityRows(
	ctx context.Context, tx dbtx, batch webmonitor.TaskBatch, streamPhases bool, query string, args ...any,
) (_ webmonitor.ActivityPage, err error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return webmonitor.ActivityPage{}, fmt.Errorf("query task timeline: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var timeline []webmonitor.ActivityRow
	more := false
	for rows.Next() {
		if batch.Limit > 0 && len(timeline) == batch.Limit {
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
	if nestedErr := projectNestedTools(ctx, tx, timeline, streamPhases); nestedErr != nil {
		return webmonitor.ActivityPage{}, nestedErr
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
	var startedMS, terminalMS, acceptedMS sql.NullInt64
	event, scanErr := eventrow.Scan(
		rows,
		&item.Cursor,
		&item.SessionID,
		&item.Seq,
		&item.PromptNumber,
		&item.Kind,
		&ms,
		&startedMS,
		&item.Outcome,
		&item.StoppedBy,
		&eventID,
		&item.ManagedCWD,
		&item.ActiveManagedRoot,
		&fact.AttemptID,
		&fact.ID,
		&item.AttemptID,
		&fact.Text,
		&fact.MessageID,
		&images,
		&fact.Delivery,
		&item.Outgoing.OperationID,
		&acceptedMS,
		&item.Outgoing.QueueRevision,
		&item.Outgoing.Active,
		&item.Outgoing.Disposition,
		&item.Outgoing.Diagnostic,
		&fact.Delta,
		&fact.CallID,
		&fact.Tool,
		&fact.TargetID,
		&fact.Diagnostic,
		&fact.ToolID,
		&fact.ToolSubject,
		&toolArgs,
		&fact.ToolFailed,
		&fact.InterruptedAnswerID,
		&fact.ToolServer,
		&fact.ToolOutput,
		&fact.ToolBackground,
		&item.ToolFirstCursor,
		&item.ToolLastCursor,
		&terminalMS,
		&item.ToolResultFailed,
		&settlement.ID,
		&settlement.Agent,
		&settlement.Description,
		&settlement.Prompt,
		&settlement.Outcome,
		&settlement.Payload,
		&settlement.Response,
	)
	if scanErr != nil {
		return webmonitor.ActivityRow{}, fmt.Errorf("scan task activity: %w", scanErr)
	}
	item.CreatedAt, item.CompletedAt = taskActivityTiming(ms, startedMS)
	item.Outgoing.AcceptedAt = optionalTime(acceptedMS)
	if item.Kind == execution.OutgoingChange {
		change, err := decodeOutgoingChange(fact.Text)
		item.OutgoingChange = mo.Some(change)
		return item, err
	}
	if terminalMS.Valid {
		item.ToolCompletedAt = mo.Some(time.UnixMilli(terminalMS.Int64).UTC())
	}
	if item.Kind == execution.EventKind(execution.ToolCall) && item.ToolFirstCursor != 0 {
		// Later call markers keep the invocation time; only a terminal result sets completion.
		item.CompletedAt = mo.None[time.Time]()
	}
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
