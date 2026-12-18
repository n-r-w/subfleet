package activity

import (
	"context"
	"database/sql"
	"errors"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
)

// Effect links only the verified invocation still owned by the active
// epoch and original attempt. A stale call rolls back the effect itself.
func Effect(ctx context.Context, tx *sql.Tx, owner, target string) error {
	id := mcp.CallID(ctx)
	if id == "" {
		return nil
	}
	const link = `UPDATE managed_calls AS t SET effect=1,target_id=?,
 target_attempt=(SELECT attempt_id FROM sessions WHERE id=? AND orchestrator_id=t.owner)
 WHERE t.id=? AND t.owner=? AND EXISTS(
 SELECT 1 FROM orchestrators o LEFT JOIN managed_conversations c ON c.owner=o.id
 WHERE o.id=t.owner AND o.managed_epoch=t.epoch AND o.token_hash IS NOT NULL AND
 (c.owner IS NULL OR (c.status=? AND c.attempt_id=t.attempt_id)))
 RETURNING coalesce(attempt_id,0)`
	var attempt int64
	if err := tx.QueryRowContext(ctx, link, target, target, id, owner, chat.Working).Scan(&attempt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return mcp.ErrStaleCall
		}
		return err
	}
	if attempt == 0 {
		return nil
	}
	const effect execution.EventKind = "tool_effect"
	return Call(ctx, tx, owner, attempt, id, effect, "")
}

// Call appends an ordered reference without advancing execution state.
func Call(
	ctx context.Context,
	tx *sql.Tx,
	owner string,
	attempt int64,
	id string,
	kind execution.EventKind,
	diagnostic string,
) error {
	return Managed(ctx, tx, owner, kind, chat.Item{
		AttemptID:  attempt,
		MessageID:  0,
		Images:     nil,
		ID:         id,
		CallID:     id,
		Tool:       "",
		TargetID:   "",
		Text:       "",
		Delta:      false,
		Delivery:   "",
		Diagnostic: diagnostic,
	}, "")
}
