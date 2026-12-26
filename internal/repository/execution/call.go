package execution

import (
	"context"
	"database/sql"

	"github.com/samber/lo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/repository/activity"
	"github.com/n-r-w/subfleet/internal/repository/execution/viewrow"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
)

// BeginCall takes attribution from the current writer snapshot, never the caller's parameters.
func (s *Service) BeginCall(
	ctx context.Context, b mcp.CallOwner, id string, call mcp.Invocation,
) (delegation.Origin, error) {
	var origin delegation.Origin
	origin.Initiator = config.Orchestrator
	err := s.db.Transact(ctx, func(tx *sql.Tx) error {
		const insert = `INSERT INTO managed_calls(id,owner,epoch,attempt_id,tool,caller_session,caller_attempt,
 caller_prompt,timeout_ns)
 SELECT ?,o.id,coalesce(o.managed_epoch,0),
 CASE WHEN c.status=? AND a.delivery IN (?,?) THEN c.attempt_id END,?,
 o.parent_session_id,
 CASE WHEN s.turn_started_at_ms IS NOT NULL THEN ` + viewrow.PromptAttempt + ` END,s.prompt_number,?
 FROM orchestrators o LEFT JOIN managed_conversations c ON c.owner=o.id
 LEFT JOIN managed_attempts a ON a.owner=c.owner AND a.id=c.attempt_id
 LEFT JOIN sessions s ON s.id=o.parent_session_id
 WHERE o.id=? AND o.managed_epoch IS ? AND o.token_hash IS NOT NULL`
		result, err := tx.ExecContext(ctx, insert, id, chat.Working, execution.Dispatching, execution.Acknowledged,
			call.Tool, call.Timeout, b.Owner, b.Epoch)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count == 0 {
			return mcp.ErrStaleCall
		}
		if b.Epoch.IsSome() {
			const originQuery = `SELECT physical_cwd,git_common_dir FROM orchestrators WHERE id=?`
			if readErr := tx.QueryRowContext(ctx, originQuery, b.Owner).
				Scan(&origin.PhysicalCWD, &origin.GitCommonDir); readErr != nil {
				return readErr
			}
			origin.CWD = origin.PhysicalCWD
		}
		const target = `INSERT INTO call_targets(call_id,ordinal,local_id,session_id)
 VALUES(?,?,?,(SELECT id FROM sessions WHERE orchestrator_id=? AND local_session_id=?))`
		for i, local := range lo.Uniq(call.LocalIDs) {
			if _, writeErr := tx.ExecContext(ctx, target, id, i, local, b.Owner, local); writeErr != nil {
				return writeErr
			}
		}
		if call.Tool == delegation.Stop {
			// Stop identifies a session, not a new accepted attempt or tool effect.
			const bind = `UPDATE managed_calls SET target_id=(
 SELECT session_id FROM call_targets WHERE call_id=? AND ordinal=0) WHERE id=?`
			if _, writeErr := tx.ExecContext(ctx, bind, id, id); writeErr != nil {
				return writeErr
			}
		}
		return activity.Call(ctx, tx, id, execution.EventKind(execution.ToolCall), "")
	})
	return origin, err
}

// FinishCall records the terminal disposition and the returned or inactive targets.
// It never consults a newer turn or copies result bodies from session history.
func (s *Service) FinishCall(ctx context.Context, id string, completion mcp.CallCompletion) error {
	return s.db.Transact(ctx, func(tx *sql.Tx) error {
		diagnostic := completion.Diagnostic
		result, waited := completion.Wait.Get()
		switch {
		case completion.Canceled:
			const canceled = `UPDATE managed_calls SET canceled=1 WHERE id=?`
			if _, err := tx.ExecContext(ctx, canceled, id); err != nil {
				return err
			}
			diagnostic = ""
		case diagnostic == "" && waited:
			const timeout = `UPDATE managed_calls SET timed_out=? WHERE id=? AND tool IN (?,?)`
			if _, err := tx.ExecContext(
				ctx, timeout, result.TimedOut, id, delegation.Wait, delegation.AutomaticWait,
			); err != nil {
				return err
			}
			const inactive = "UPDATE call_targets SET inactive=1 WHERE call_id=? AND local_id=?"
			for _, localID := range result.InactiveLocalIDs {
				if _, err := tx.ExecContext(ctx, inactive, id, localID); err != nil {
					return err
				}
			}
			const returned = `UPDATE call_targets SET attempt=?,outcome=?,stopped_by=?,diagnostic=nullif(?,'')
 WHERE call_id=? AND session_id=?`
			for i := range result.Results {
				v := &result.Results[i]
				var detail string
				if failure, ok := v.Failure.Get(); ok {
					detail = failure.Error()
				}
				if _, err := tx.ExecContext(
					ctx,
					returned,
					v.ResultAttempt,
					v.Outcome,
					v.StoppedBy,
					detail,
					id,
					v.ID,
				); err != nil {
					return err
				}
			}
		}
		return activity.Call(ctx, tx, id, execution.EventKind(execution.ToolResult), diagnostic)
	})
}
