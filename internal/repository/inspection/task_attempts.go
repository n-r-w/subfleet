package inspection

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/n-r-w/subfleet/internal/domain/client"
	"github.com/n-r-w/subfleet/internal/pkg/jsonopts"
	"github.com/n-r-w/subfleet/internal/repository/workflow/eventrow"
	"github.com/n-r-w/subfleet/internal/usecase/memory"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// nativeStartJoin finds the original call before a result or child observation.
const nativeStartJoin = `
 LEFT JOIN managed_events started ON started.id=(
 SELECT s.id FROM managed_events s WHERE (m.kind='tool_result' OR m.nested_tools IS NOT NULL)
 AND m.tool_id IS NOT NULL AND m.tool_id<>''
 AND s.id < m.id
 AND s.owner=m.owner AND s.attempt_id=m.attempt_id AND s.kind='tool_call'
 AND s.tool_id IS NOT NULL AND s.tool_id=m.tool_id
 ORDER BY s.id ASC LIMIT 1)`

// Workflow events and effects are adjacent within a task. Each direction keeps the lookup key bare.
const (
	workflowEffectBeforeEvent = `eff.cursor=a.cursor-1 AND eff.task_id=a.task_id`
	workflowEventAfterEffect  = `a.cursor=eff.cursor+1 AND a.task_id=eff.task_id`
)

// taskAttemptEvidence returns journal and native facts for attempts represented on the page.
func taskAttemptEvidence(
	ctx context.Context,
	tx dbtx,
	owner string,
	page []webmonitor.ActivityRow,
	cache map[int64]webmonitor.AttemptEvidence,
) (map[int64]webmonitor.AttemptEvidence, error) {
	attempts := make(map[int64]webmonitor.AttemptEvidence)
	out := make(map[int64]webmonitor.AttemptEvidence)
	for i := range page {
		if id := page[i].AttemptID; id != 0 {
			if evidence, ok := cache[id]; ok {
				out[id] = evidence
			} else {
				attempts[id] = webmonitor.AttemptEvidence{}
			}
		}
	}
	if len(attempts) == 0 {
		return out, nil
	}
	ids, err := json.Marshal(slices.Collect(maps.Keys(attempts)))
	if err != nil {
		return nil, err
	}
	if readErr := readNativeAttempts(ctx, tx, owner, string(ids), attempts); readErr != nil {
		return nil, readErr
	}
	const selected = `SELECT id FROM managed_calls WHERE owner=? AND caller_session IS NULL
 AND attempt_id IN (SELECT value FROM json_each(?))`
	actions, err := readActions(ctx, tx, selected, owner, string(ids))
	if err != nil {
		return nil, err
	}
	for i := range actions {
		id := actions[i].CallerAttempt.OrEmpty()
		attempt := attempts[id]
		attempt.Delegations = append(attempt.Delegations, actions[i])
		attempts[id] = attempt
	}
	if readErr := readJournalAttempts(
		ctx,
		tx,
		owner,
		string(ids),
		func(attempt int64, call memory.ManagedWorkflowCall) {
			a := attempts[attempt]
			a.Calls = append(a.Calls, webmonitor.AttemptCall{
				ID:         call.ID,
				Tool:       call.Tool,
				Admission:  call.Admission,
				Committed:  call.Committed,
				Diagnostic: call.Diagnostic,
				Effect:     call.Effect,
			})
			attempts[attempt] = a
		},
	); readErr != nil {
		return nil, readErr
	}
	if cache != nil {
		maps.Copy(cache, attempts)
	}
	maps.Copy(out, attempts)
	return out, nil
}

// readNativeAttempts reads native Subfleet call and result observations without matching them.
func readNativeAttempts(
	ctx context.Context, tx dbtx, owner, ids string, attempts map[int64]webmonitor.AttemptEvidence,
) (err error) {
	// Narrow candidates through tool_server before joining started calls so unrelated tools are never scanned.
	const query = `WITH target_attempts(attempt_id) AS (SELECT value FROM json_each(?2)),
 direct_rows(id) AS (
  SELECT id FROM managed_events
  WHERE owner=?1 AND attempt_id IN (SELECT attempt_id FROM target_attempts)
  AND tool_server IS NOT NULL AND tool_server=?3 AND kind IN ('tool_call','tool_result')
 ),
 inherited_rows(id) AS (
  SELECT r.id FROM managed_events c
  JOIN managed_events r
   ON r.owner=c.owner AND r.attempt_id=c.attempt_id AND r.tool_id IS NOT NULL AND r.tool_id=c.tool_id
   AND r.kind='tool_result' AND r.id>c.id AND r.tool_server IS NULL
  WHERE c.owner=?1 AND c.attempt_id IN (SELECT attempt_id FROM target_attempts)
  AND c.tool_server IS NOT NULL AND c.tool_server=?3 AND c.kind='tool_call' AND c.tool_id IS NOT NULL
 ),
 matched_ids(id) AS (
  SELECT id FROM direct_rows
  UNION
  SELECT id FROM inherited_rows
 )
 SELECT a.cursor,m.kind,m.attempt_id,coalesce(m.tool_id,''),
 coalesce(m.tool,started.tool,''),coalesce(m.tool_server,started.tool_server,''),
 coalesce(m.tool_failed,0),coalesce(m.tool_background,0),coalesce(m.tool_args,started.tool_args),coalesce(m.body,''),
 coalesce(m.tool_output,''),coalesce(m.diagnostic,'')
 FROM matched_ids k
 JOIN managed_events m ON m.id=k.id
 JOIN session_activity a ON a.managed_event=m.id` + nativeStartJoin + `
 WHERE coalesce(m.tool_server,started.tool_server)=?3
 ORDER BY a.cursor`
	rows, err := tx.QueryContext(ctx, query, owner, ids, client.SubfleetServerKey)
	if err != nil {
		return fmt.Errorf("query native attempt evidence: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var fact webmonitor.AttemptNativeTool
		var args []byte
		item := &fact.Item
		if scanErr := rows.Scan(
			&fact.Cursor,
			&fact.Kind,
			&item.AttemptID,
			&item.ToolID,
			&item.Tool,
			&item.ToolServer,
			&item.ToolFailed,
			&item.ToolBackground,
			&args,
			&item.Text,
			&item.ToolOutput,
			&item.Diagnostic,
		); scanErr != nil {
			return fmt.Errorf("scan native attempt evidence: %w", scanErr)
		}
		if len(args) > 0 {
			if decodeErr := json.Unmarshal(args, &item.ToolArgs, jsonopts.PreserveNumbers()); decodeErr != nil {
				return fmt.Errorf("decode native attempt tool arguments: %w", decodeErr)
			}
		}
		a := attempts[item.AttemptID]
		a.Native = append(a.Native, fact)
		attempts[item.AttemptID] = a
	}
	return rows.Err()
}

// readJournalAttempts supplies the same workflow evidence to every managed timeline reader.
func readJournalAttempts(
	ctx context.Context, tx dbtx, owner, ids string, accept func(int64, memory.ManagedWorkflowCall),
) (err error) {
	// The workflow writer appends the lifecycle activity immediately after the effect in the same transaction.
	query := `SELECT t.attempt_id,t.id,t.tool,i.cursor,a.cursor,eff.cursor IS NOT NULL,
 CASE WHEN eff.cursor IS NULL THEN coalesce(r.diagnostic,'') ELSE '' END,` + eventrow.Columns + `
 FROM managed_calls t JOIN session_activity i ON i.call_id=t.id AND i.phase='tool_call'
 LEFT JOIN session_activity eff ON eff.call_id=t.id AND eff.phase='tool_effect'
 LEFT JOIN session_activity r ON r.call_id=t.id AND r.phase='tool_result'
 LEFT JOIN session_activity a ON ` + workflowEventAfterEffect + ` AND a.run_id=t.target_id
 LEFT JOIN workflow_events e ON e.run_id=a.run_id AND e.revision=a.revision
 WHERE t.owner=? AND t.attempt_id IN (SELECT value FROM json_each(?))
 AND t.caller_session IS NULL AND ` + visibleDiagnosticTool + ` AND t.tool NOT IN ` + verifiedToolsSQL() + `
 AND (eff.cursor IS NOT NULL OR coalesce(r.diagnostic,'')!='')
 ORDER BY i.cursor`
	rows, err := tx.QueryContext(ctx, query, owner, ids)
	if err != nil {
		return fmt.Errorf("query journal attempt evidence: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var attempt int64
		var fact memory.ManagedWorkflowCall
		effect, scanErr := eventrow.Scan(
			rows,
			&attempt,
			&fact.ID,
			&fact.Tool,
			&fact.Admission,
			&fact.EffectCursor,
			&fact.Committed,
			&fact.Diagnostic,
		)
		if scanErr != nil {
			return fmt.Errorf("scan journal attempt evidence: %w", scanErr)
		}
		fact.Effect = effect
		accept(attempt, fact)
	}
	return rows.Err()
}
