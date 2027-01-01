package inspection

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// targetAdmissionJoin links managed call t to its accepted or steered event and activity cursor.
const targetAdmissionJoin = `
 LEFT JOIN execution_attempts p ON p.session_id=t.target_id AND p.attempt_id=t.target_attempt
 LEFT JOIN session_events x ON x.session_id=p.session_id AND x.seq=p.evidence_seq
 AND x.kind IN ('` + string(execution.TurnAccepted) + `','` + string(execution.TurnSteered) + `')
 LEFT JOIN session_activity h ON h.session_id=x.session_id AND h.seq=x.seq`

// verifiedToolsSQL adapts the closed domain list to an SQL IN predicate.
func verifiedToolsSQL() string {
	return `('` + strings.Join(delegation.VerifiedTools(), `','`) + `')`
}

// visibleDiagnosticTool excludes private observations from failed action projections.
const visibleDiagnosticTool = `t.tool<>'` + delegation.AutomaticWait + `'`

// outstandingWait matches a manual wait tool invocation that does not yet have a recorded tool_result row.
const outstandingWait = `w.tool='` + delegation.Wait + `' AND NOT EXISTS (
 SELECT 1 FROM session_activity r WHERE r.call_id=w.id AND r.phase='tool_result')`

// Load each call once for the slice, including targets in request order.
// A snapshot folds updates at invocation; a stream emits them at their own cursors.
func projectActions(ctx context.Context, tx dbtx, page []webmonitor.ActivityRow, streamPhases bool) error {
	var ids []string
	for i := range page {
		if id := page[i].Chat.OrEmpty().CallID; id != "" {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	encoded, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	const selected = `SELECT DISTINCT value FROM json_each(?)`
	actions, err := readActions(ctx, tx, selected, string(encoded))
	if err != nil {
		return err
	}
	byID := make(map[string]delegation.Action, len(actions))
	for i := range actions {
		byID[actions[i].ID] = actions[i]
	}
	for i := range page {
		item := &page[i]
		fact := item.Chat.OrEmpty()
		action, ok := byID[fact.CallID]
		if !ok {
			continue
		}
		if streamPhases {
			action = actionAt(action, item.Cursor)
		}
		item.Action = mo.Some(action)
		item.SessionID = action.TargetID
		item.PromptNumber = action.CallerPrompt
		if fact.AttemptID == 0 {
			item.Chat = mo.None[chat.Item]()
		} else {
			fact.TargetID = action.TargetID.OrEmpty()
			fact.Diagnostic = action.Diagnostic.OrEmpty()
			item.Chat = mo.Some(fact)
		}
	}
	return nil
}

// Coalesced wakes can return several phases together. Do not leak later facts
// into an earlier stream event, including a result arriving before its effect.
func actionAt(action delegation.Action, cursor int64) delegation.Action {
	if action.Effect.OrEmpty() > cursor {
		action.Effect = mo.None[int64]()
		action.TargetID = mo.None[string]()
		action.TargetLocalID = mo.None[string]()
		action.TargetAttempt = mo.None[int64]()
	}
	if action.TargetCursor.OrEmpty() > cursor {
		action.TargetPrompt = mo.None[int64]()
		action.TargetSeq = mo.None[int64]()
		action.TargetCursor = mo.None[int64]()
	}
	if action.Returned.OrEmpty() > cursor {
		action.Returned = mo.None[int64]()
		action.ReturnedAt = mo.None[time.Time]()
		action.Diagnostic = mo.None[string]()
		action.TimedOut = mo.None[bool]()
		action.Canceled = false
		action.Targets = slices.Clone(action.Targets)
		for i := range action.Targets {
			target := &action.Targets[i]
			target.Attempt = mo.None[int64]()
			target.Outcome = mo.None[execution.Outcome]()
			target.Inactive = false
			target.StoppedBy = mo.None[string]()
			target.Diagnostic = mo.None[string]()
		}
	}
	return action
}

// selected is a fixed ID lookup, either the current page or the acting session.
func readActions(ctx context.Context, tx dbtx, selected string, args ...any) (_ []delegation.Action, err error) {
	query := `SELECT t.id,t.owner,t.tool,t.caller_session,coalesce(t.caller_attempt,t.attempt_id),t.caller_prompt,
 i.cursor,i.created_at_ms,e.cursor,r.cursor,r.created_at_ms,t.target_id,s.local_session_id,t.target_attempt,
 x.prompt_number,x.seq,h.cursor,
 t.timeout_ns,t.timed_out,t.canceled,r.diagnostic,
 g.local_id,g.session_id,g.attempt,g.outcome,g.stopped_by,g.diagnostic,coalesce(g.inactive,0)
 FROM managed_calls t JOIN session_activity i ON i.call_id=t.id AND i.phase='tool_call'
 LEFT JOIN session_activity e ON e.call_id=t.id AND e.phase='tool_effect'
 LEFT JOIN session_activity r ON r.call_id=t.id AND r.phase='tool_result'
 LEFT JOIN sessions s ON s.id=t.target_id` + targetAdmissionJoin + `
 LEFT JOIN call_targets g ON g.call_id=t.id
 WHERE t.tool IN ` + verifiedToolsSQL() + ` AND t.id IN (`
	const order = `) ORDER BY i.cursor,g.ordinal`
	rows, err := tx.QueryContext(ctx, query+selected+order, args...)
	if err != nil {
		return nil, fmt.Errorf("query verified actions: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var actions []delegation.Action
	for rows.Next() {
		var a delegation.Action
		var target delegation.Target
		var local mo.Option[string]
		var ms int64
		var returnedMS sql.NullInt64
		if err = rows.Scan(
			&a.ID,
			&a.Owner,
			&a.Tool,
			&a.CallerSessionID,
			&a.CallerAttempt,
			&a.CallerPrompt,
			&a.Invoked,
			&ms,
			&a.Effect,
			&a.Returned,
			&returnedMS,
			&a.TargetID,
			&a.TargetLocalID,
			&a.TargetAttempt,
			&a.TargetPrompt,
			&a.TargetSeq,
			&a.TargetCursor,
			&a.Timeout,
			&a.TimedOut,
			&a.Canceled,
			&a.Diagnostic,
			&local,
			&target.SessionID,
			&target.Attempt,
			&target.Outcome,
			&target.StoppedBy,
			&target.Diagnostic,
			&target.Inactive,
		); err != nil {
			return nil, fmt.Errorf("scan verified action: %w", err)
		}
		if len(actions) == 0 || actions[len(actions)-1].ID != a.ID {
			a.InvokedAt = time.UnixMilli(ms).UTC()
			a.ReturnedAt = mo.TupleToOption(time.UnixMilli(returnedMS.Int64).UTC(), returnedMS.Valid)
			actions = append(actions, a)
		}
		if id, ok := local.Get(); ok {
			target.LocalID = id
			last := &actions[len(actions)-1]
			last.Targets = append(last.Targets, target)
		}
	}
	return actions, rows.Err()
}
