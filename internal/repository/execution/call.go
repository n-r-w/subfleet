package execution

import (
	"context"
	"database/sql"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/repository/activity"
)

// BeginCall takes attribution from the current writer snapshot, never the caller's parameters.
func (s *Service) BeginCall(
	ctx context.Context,
	b delegation.ManagedBinding,
	id, tool string,
) (delegation.Origin, error) {
	var origin delegation.Origin
	origin.Initiator = config.Orchestrator
	err := s.db.Transact(ctx, func(tx *sql.Tx) error {
		const lookup = `SELECT o.physical_cwd,o.git_common_dir,
 CASE WHEN c.status=? AND a.delivery IN (?,?) THEN c.attempt_id ELSE 0 END
 FROM orchestrators o LEFT JOIN managed_conversations c ON c.owner=o.id
 LEFT JOIN managed_attempts a ON a.owner=c.owner AND a.id=c.attempt_id
 WHERE o.id=? AND o.managed_epoch=? AND o.token_hash IS NOT NULL`
		var attempt int64
		if err := tx.QueryRowContext(ctx, lookup, chat.Working, execution.Dispatching, execution.Acknowledged,
			b.Owner, b.Epoch).
			Scan(&origin.PhysicalCWD, &origin.GitCommonDir, &attempt); err != nil {
			return err
		}
		origin.CWD = origin.PhysicalCWD
		const insert = `INSERT INTO managed_calls(id,owner,epoch,attempt_id,tool) VALUES(?,?,?,nullif(?,0),?)`
		if _, err := tx.ExecContext(ctx, insert, id, b.Owner, b.Epoch, attempt, tool); err != nil {
			return err
		}
		if attempt == 0 {
			return nil
		}
		return activity.Call(ctx, tx, b.Owner, attempt, id, execution.EventKind(execution.ToolCall), "")
	})
	return origin, err
}

// FinishCall records the reply separately from any committed tool effect.
func (s *Service) FinishCall(ctx context.Context, id string, cause error) error {
	return s.db.Transact(ctx, func(tx *sql.Tx) error {
		const lookup = `SELECT owner,coalesce(attempt_id,0) FROM managed_calls WHERE id=?`
		var owner string
		var attempt int64
		if err := tx.QueryRowContext(ctx, lookup, id).Scan(&owner, &attempt); err != nil {
			return err
		}
		if attempt == 0 {
			return nil
		}
		var diagnostic string
		if cause != nil {
			diagnostic = cause.Error()
		}
		return activity.Call(ctx, tx, owner, attempt, id, execution.EventKind(execution.ToolResult), diagnostic)
	})
}
