package activity

import (
	"context"
	"database/sql"
	"time"

	"github.com/n-r-w/subfleet/internal/repository/taskroot"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
)

// Effect links only the verified invocation still owned by the active
// epoch and original managed attempt. A stale call rolls back the effect itself.
func Effect(ctx context.Context, tx *sql.Tx, callID mo.Option[string], owner, target string) error {
	id, ok := callID.Get()
	if !ok {
		return nil
	}
	const link = `UPDATE managed_calls AS t SET target_id=?,
 target_attempt=(SELECT attempt_id FROM sessions WHERE id=? AND orchestrator_id=t.owner)
 WHERE t.id=? AND t.owner=? AND EXISTS(
 SELECT 1 FROM orchestrators o LEFT JOIN managed_conversations c ON c.owner=o.id
 WHERE o.id=t.owner AND coalesce(o.managed_epoch,0)=t.epoch AND o.token_hash IS NOT NULL AND
 (c.owner IS NULL OR (c.status=? AND c.attempt_id=t.attempt_id)))`
	result, err := tx.ExecContext(ctx, link, target, target, id, owner, chat.Working)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return mcp.ErrStaleCall
	}
	return Call(ctx, tx, id, delegation.ToolEffect, "")
}

// insertCall attributes a managed call to its task.
const insertCall = `INSERT INTO session_activity(task_id,caller_id,created_at_ms,call_id,phase,diagnostic)
 SELECT CASE WHEN t.caller_session IS NULL THEN t.owner ELSE
 (WITH RECURSIVE owner_seed(id) AS (SELECT t.owner), ` + taskroot.OwnerLineageCTE + `
 SELECT id FROM lineage WHERE parent IS NULL) END,t.owner,?,t.id,?,nullif(?,'')
 FROM managed_calls t WHERE t.id=?`

// Call appends an ordered reference without advancing execution state.
// Updates resolve the same registration lineage, even if its caller has since settled.
func Call(ctx context.Context, tx *sql.Tx, id string, kind execution.EventKind, diagnostic string) error {
	_, err := tx.ExecContext(ctx, insertCall, time.Now().UnixMilli(), kind, diagnostic, id)
	return err
}
