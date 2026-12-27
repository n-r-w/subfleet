package inspection

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"slices"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/usecase/operator"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// ReadSessionWindow loads the metadata and the lightweight replay positions without reading event bodies.
func (s *readSnapshot) ReadSessionWindow(
	ctx context.Context,
	id string,
) (window webmonitor.SessionWindow, found bool, err error) {
	rows, err := s.tx.QueryContext(ctx, webSessionQuery(), id, id)
	window.Record, found, err = readWebSession(id, rows, err)
	if err != nil || !found {
		return window, false, err
	}
	const boundary = `SELECT coalesce(max(cursor),0) FROM session_activity WHERE task_id=?`
	if readErr := s.tx.QueryRowContext(ctx, boundary, window.Record.RootOrchestratorID).
		Scan(&window.Cursor); readErr != nil {
		return window, false, readErr
	}
	if window.Record.View.Status == execution.Running {
		const active = `SELECT (SELECT a.prompt_number FROM session_events a
 WHERE a.session_id=?1 AND a.kind='` + string(execution.TurnAccepted) + `'
 AND NOT EXISTS (SELECT 1 FROM session_events f WHERE f.session_id=a.session_id
 AND f.seq>a.seq AND f.kind='` + string(execution.TurnFinished) + `') ORDER BY a.seq DESC LIMIT 1)`
		if readErr := s.tx.QueryRowContext(ctx, active, id).Scan(&window.ActiveTurn); readErr != nil {
			return window, false, readErr
		}
	}
	window.Roles, err = readChildRoles(ctx, s.tx, id)
	if err != nil {
		return window, false, err
	}
	window.Prompts, err = readPromptSpans(ctx, s.tx, id, window.Record.View.LastSeq)
	if err != nil {
		return window, false, err
	}
	window.Points, err = readSessionPoints(ctx, s.tx, id)
	if err != nil {
		return window, false, err
	}
	window.Cursors, err = readSessionCursors(ctx, s.tx, id, window.Record.View.LastSeq, window.Points)
	return window, err == nil, err
}

// readChildRoles omits caller-local IDs whose registrations disagree about the role.
func readChildRoles(ctx context.Context, tx dbtx, id string) (_ map[string]string, err error) {
	const statement = `SELECT child.local_session_id,min(child.agent)
 FROM orchestrators o CROSS JOIN sessions child ON child.orchestrator_id=o.id
 WHERE o.parent_session_id=? GROUP BY child.local_session_id HAVING min(child.agent)=max(child.agent)`
	rows, err := tx.QueryContext(ctx, statement, id)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	roles := make(map[string]string)
	for rows.Next() {
		var local, role string
		if scanErr := rows.Scan(&local, &role); scanErr != nil {
			return nil, scanErr
		}
		roles[local] = role
	}
	return roles, rows.Err()
}

// sessionNativeScope is the shared header range for a committed native transcript.
const sessionNativeScope = ` WHERE a.session_id=?1 AND a.seq<=?2`

// readSessionCursors combines native positions with the same independent points used for replay.
func readSessionCursors(
	ctx context.Context, tx dbtx, id string, upper int64, points []webmonitor.SessionPoint,
) ([]int64, error) {
	const native = `SELECT a.cursor FROM session_activity a` + sessionNativeScope
	cursors, err := readHistoryCursors(ctx, tx, native, id, upper)
	if err != nil {
		return nil, err
	}
	for _, point := range points {
		cursors = append(cursors, point.Cursor)
	}
	slices.Sort(cursors)
	return slices.Compact(cursors), nil
}

// Native prompt grouping also covers non-turn events at prompt zero.
const (
	nativePrompt     = `coalesce(x.prompt_number,a.prompt_number,0)`
	promptSpanSelect = `SELECT ` + nativePrompt + `,min(a.seq),max(a.seq),min(a.cursor),max(a.cursor)`
	promptSpanSource = ` FROM session_activity a
 LEFT JOIN session_events x ON x.session_id=a.session_id AND x.seq=a.execution_seq`
	promptSpanOrder = ` GROUP BY 1 ORDER BY min(a.seq)`
)

// readPromptSpans groups native event positions for the ordinary transcript.
func readPromptSpans(ctx context.Context, tx *sql.Tx, id string, upper int64) ([]webmonitor.PromptSpan, error) {
	const statement = promptSpanSelect + promptSpanSource + sessionNativeScope + promptSpanOrder
	return readCheckoutRows(ctx, tx, statement, scanPromptSpan, id, upper)
}

// scanPromptSpan reads one source sequence and activity cursor interval.
func scanPromptSpan(row *sql.Rows) (webmonitor.PromptSpan, error) {
	var span webmonitor.PromptSpan
	err := row.Scan(&span.Prompt, &span.First, &span.Last, &span.Cursor.First, &span.Cursor.Last)
	return span, err
}

// readSessionPoints enumerates journal invocations and immediate child settlements without hydrating them.
func readSessionPoints(ctx context.Context, tx dbtx, id string) (_ []webmonitor.SessionPoint, err error) {
	statement := `SELECT i.cursor,c.id,0,i.created_at_ms,i.phase FROM managed_calls c
 JOIN session_activity i ON i.call_id=c.id AND i.phase='tool_call'
 WHERE c.caller_session=?1 AND c.tool IN ` + verifiedToolsSQL() + `
 UNION ALL SELECT a.cursor,child.id,x.seq,x.created_at_ms,x.kind ` + directChildEvents + `
 WHERE child_owner.parent_session_id=?1 ORDER BY 1`
	rows, err := tx.QueryContext(ctx, statement, id)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var points []webmonitor.SessionPoint
	for rows.Next() {
		var point webmonitor.SessionPoint
		var ms int64
		if scanErr := rows.Scan(&point.Cursor, &point.ID, &point.Seq, &ms, &point.Kind); scanErr != nil {
			return nil, scanErr
		}
		point.CreatedAt = time.UnixMilli(ms).UTC()
		points = append(points, point)
	}
	return points, rows.Err()
}

// ReadWebEventPage shares the immutable event decoder with standalone SSE and raw inspection.
func (s *readSnapshot) ReadWebEventPage(
	ctx context.Context,
	q webmonitor.WebEventQuery,
) ([]execution.HistoryEvent, error) {
	return readEventPage(ctx, s.tx, operator.EventQuery(q))
}

// ReadPositions loads activity positions for exactly the replayed sequence range.
func (s *readSnapshot) ReadPositions(
	ctx context.Context,
	id string,
	after, upper int64,
) (map[int64]webmonitor.SessionPosition, error) {
	return readPositions(ctx, s.tx, id, after, upper)
}

// ReadCorrelationActions loads only target and operation identity needed for native echo matching.
func (s *readSnapshot) ReadCorrelationActions(
	ctx context.Context, id string, prompts []int64,
) (_ []delegation.Action, err error) {
	encoded, err := json.Marshal(prompts)
	if err != nil {
		return nil, err
	}
	//nolint:gosec // G202: The query adds only the closed list of delegation tools.
	statement := `SELECT c.id,c.tool,c.caller_prompt,target.local_session_id,g.local_id
 FROM managed_calls c JOIN session_activity i ON i.call_id=c.id AND i.phase='tool_call'
 LEFT JOIN sessions target ON target.id=c.target_id LEFT JOIN call_targets g ON g.call_id=c.id
 WHERE c.caller_session=? AND c.tool IN ` + verifiedToolsSQL() + `
 AND c.caller_prompt IN (SELECT value FROM json_each(?))
 ORDER BY i.cursor,g.ordinal`
	rows, err := s.tx.QueryContext(ctx, statement, id, string(encoded))
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var actions []delegation.Action
	for rows.Next() {
		var action delegation.Action
		var local mo.Option[string]
		if scanErr := rows.Scan(
			&action.ID,
			&action.Tool,
			&action.CallerPrompt,
			&action.TargetLocalID,
			&local,
		); scanErr != nil {
			return nil, scanErr
		}
		if len(actions) == 0 || actions[len(actions)-1].ID != action.ID {
			actions = append(actions, action)
		}
		if localID, ok := local.Get(); ok {
			last := &actions[len(actions)-1]
			last.Targets = append(last.Targets, delegation.Target{
				LocalID:    localID,
				SessionID:  mo.None[string](),
				Attempt:    mo.None[int64](),
				Outcome:    mo.None[execution.Outcome](),
				Inactive:   false,
				StoppedBy:  mo.None[string](),
				Diagnostic: mo.None[string](),
			})
		}
	}
	return actions, rows.Err()
}

// ReadSessionActions hydrates only emitted call IDs and the exact results returned by selected waits.
func (s *readSnapshot) ReadSessionActions(
	ctx context.Context,
	ids []string,
) ([]delegation.Action, map[webmonitor.WaitTargetKey]string, error) {
	encoded, err := json.Marshal(ids)
	if err != nil {
		return nil, nil, err
	}
	const selected = `SELECT value FROM json_each(?)`
	actions, err := readActions(ctx, s.tx, selected, string(encoded))
	if err != nil {
		return nil, nil, err
	}
	for i := range actions {
		if actions[i].Tool == delegation.Wait {
			responses, readErr := readWaitResponses(ctx, s.tx, `c.id IN (`+selected+`)`, string(encoded))
			return actions, responses, readErr
		}
	}
	return actions, nil, nil
}
