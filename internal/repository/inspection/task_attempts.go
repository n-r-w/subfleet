package inspection

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/n-r-w/subfleet/internal/domain/client"
	"github.com/n-r-w/subfleet/internal/pkg/jsonopts"
	"github.com/n-r-w/subfleet/internal/repository/workflow/eventrow"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// nativeStartJoin recovers missing result fields from the same observation within its owning attempt.
const nativeStartJoin = `
 LEFT JOIN managed_events started ON started.id=(
 SELECT s.id FROM managed_events s WHERE m.kind='tool_result' AND m.tool_id IS NOT NULL
 AND (m.tool IS NULL OR m.tool_server IS NULL OR m.tool_subject IS NULL OR m.tool_args IS NULL)
 AND s.owner=m.owner AND s.attempt_id=m.attempt_id AND s.kind='tool_call' AND s.tool_id=m.tool_id
 ORDER BY s.id DESC LIMIT 1)`

// workflowEffectPosition relates a workflow event to its effect immediately before it in the writer transaction.
const workflowEffectPosition = `a.cursor=eff.cursor+1 AND a.task_id=eff.task_id`

// taskAttemptEvidence returns journal and native facts for attempts represented on the page.
func taskAttemptEvidence(
	ctx context.Context, tx *sql.Tx, owner string, page []webmonitor.ActivityRow,
) (map[int64]webmonitor.AttemptEvidence, error) {
	attempts := make(map[int64]webmonitor.AttemptEvidence)
	for i := range page {
		if id := page[i].AttemptID; id != 0 {
			attempts[id] = webmonitor.AttemptEvidence{}
		}
	}
	if len(attempts) == 0 {
		return attempts, nil
	}
	ids, err := json.Marshal(slices.Collect(maps.Keys(attempts)))
	if err != nil {
		return nil, err
	}
	if readErr := readNativeAttempts(ctx, tx, owner, string(ids), attempts); readErr != nil {
		return nil, readErr
	}
	const selected = `SELECT id FROM managed_calls WHERE owner=? AND attempt_id IN (SELECT value FROM json_each(?))`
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
	return attempts, readJournalAttempts(ctx, tx, owner, string(ids), attempts)
}

// readNativeAttempts reads native Subfleet call and result observations without matching them.
func readNativeAttempts(
	ctx context.Context, tx *sql.Tx, owner, ids string, attempts map[int64]webmonitor.AttemptEvidence,
) (err error) {
	const query = `SELECT a.cursor,m.kind,m.attempt_id,coalesce(m.tool_id,''),
 coalesce(m.tool,started.tool,''),coalesce(m.tool_server,started.tool_server,''),
 coalesce(m.tool_failed,0),coalesce(m.tool_args,started.tool_args),coalesce(m.body,''),
 coalesce(m.tool_output,''),coalesce(m.diagnostic,'')
 FROM managed_events m JOIN session_activity a ON a.managed_event=m.id` + nativeStartJoin + `
 WHERE m.owner=? AND m.attempt_id IN (SELECT value FROM json_each(?))
 AND m.kind IN ('tool_call','tool_result') AND coalesce(m.tool_server,started.tool_server)=?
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
		if scanErr := rows.Scan(&fact.Cursor, &fact.Kind, &item.AttemptID, &item.ToolID, &item.Tool, &item.ToolServer,
			&item.ToolFailed, &args, &item.Text, &item.ToolOutput, &item.Diagnostic); scanErr != nil {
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

// readJournalAttempts reads workflow effects and failed workflow completions.
func readJournalAttempts(
	ctx context.Context, tx *sql.Tx, owner, ids string, attempts map[int64]webmonitor.AttemptEvidence,
) (err error) {
	// The workflow writer appends the lifecycle activity immediately after the effect in the same transaction.
	const query = `SELECT t.attempt_id,t.id,t.tool,i.cursor,eff.cursor IS NOT NULL,
 CASE WHEN eff.cursor IS NULL THEN coalesce(r.diagnostic,'') ELSE '' END,` + eventrow.Columns + `
 FROM managed_calls t JOIN session_activity i ON i.call_id=t.id AND i.phase='tool_call'
 LEFT JOIN session_activity eff ON eff.call_id=t.id AND eff.phase='tool_effect'
 LEFT JOIN session_activity r ON r.call_id=t.id AND r.phase='tool_result'
 LEFT JOIN session_activity a ON ` + workflowEffectPosition + ` AND a.run_id=t.target_id
 LEFT JOIN workflow_events e ON e.run_id=a.run_id AND e.revision=a.revision
 WHERE t.owner=? AND t.attempt_id IN (SELECT value FROM json_each(?))
 AND t.tool NOT IN ` + verifiedTools + ` AND (eff.cursor IS NOT NULL OR coalesce(r.diagnostic,'')!='')
 ORDER BY i.cursor`
	rows, err := tx.QueryContext(ctx, query, owner, ids)
	if err != nil {
		return fmt.Errorf("query journal attempt evidence: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var attempt int64
		var fact webmonitor.AttemptCall
		effect, scanErr := eventrow.Scan(
			rows,
			&attempt,
			&fact.ID,
			&fact.Tool,
			&fact.Admission,
			&fact.Committed,
			&fact.Diagnostic,
		)
		if scanErr != nil {
			return fmt.Errorf("scan journal attempt evidence: %w", scanErr)
		}
		fact.Effect = effect
		a := attempts[attempt]
		a.Calls = append(a.Calls, fact)
		attempts[attempt] = a
	}
	return rows.Err()
}
