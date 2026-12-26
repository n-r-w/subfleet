package activity

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// Managed appends a fact and its task reference under the same writer.
func Managed(
	ctx context.Context,
	tx *sql.Tx,
	owner string,
	kind execution.EventKind,
	item chat.Item,
	outcome execution.Outcome,
) error {
	var args []byte
	if item.ToolArgs != nil {
		data, err := json.Marshal(item.ToolArgs)
		if err != nil {
			return err
		}
		args = data
	}
	const insert = `INSERT INTO managed_events(owner,attempt_id,kind,item_id,body,tool,delta,diagnostic,outcome,
 tool_id,tool_subject,tool_args,tool_failed,interrupted_answer_id,tool_server,tool_output,tool_background)
 VALUES(?,nullif(?,0),?,?,nullif(?,''),nullif(?,''),?,nullif(?,''),nullif(?,''),
 nullif(?,''),nullif(?,''),?,?,?,nullif(?,''),nullif(?,''),?)
 RETURNING id`
	var event int64
	if err := tx.QueryRowContext(
		ctx,
		insert,
		owner,
		item.AttemptID,
		kind,
		item.ID,
		item.Text,
		item.Tool,
		item.Delta,
		item.Diagnostic,
		outcome,
		item.ToolID,
		item.ToolSubject,
		args,
		item.ToolFailed,
		item.InterruptedAnswerID,
		item.ToolServer,
		item.ToolOutput,
		item.ToolBackground,
	).
		Scan(&event); err != nil {
		return err
	}
	const reference = `INSERT INTO session_activity(task_id,caller_id,created_at_ms,managed_event) VALUES(?,?,?,?)`
	_, err := tx.ExecContext(ctx, reference, owner, owner, time.Now().UnixMilli(), event)
	return err
}
