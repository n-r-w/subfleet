// Package activity orders references to execution and workflow facts in their originating transaction.
package activity

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// advance allocates the next cursor from durable state, never from an actor snapshot.
func advance(ctx context.Context, tx *sql.Tx, id string, ms int64, active bool) (seq, prompt int64, err error) {
	const query = `UPDATE sessions SET last_event_seq=last_event_seq+1,updated_at_ms=?,
 last_activity_at_ms=CASE WHEN ? THEN ? ELSE last_activity_at_ms END WHERE id=?
 RETURNING last_event_seq,prompt_number`
	if err = tx.QueryRowContext(ctx, query, ms, active, ms, id).Scan(&seq, &prompt); err != nil {
		return 0, 0, fmt.Errorf("advance activity for %s: %w", id, err)
	}
	return seq, prompt, nil
}

// Execution reserves a reference for the execution fact that must exist by commit.
func Execution(ctx context.Context, tx *sql.Tx, id string, ms int64) (int64, error) {
	const reference = `INSERT INTO session_activity(session_id,seq) VALUES(?,?)`
	seq, _, err := advance(ctx, tx, id, ms, true)
	if err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, reference, id, seq); err != nil {
		return 0, fmt.Errorf("reference execution event %d for %s: %w", seq, id, err)
	}
	return seq, nil
}

// Workflow references a selected canonical event, retaining the session envelope and the finer event clock.
func Workflow(
	ctx context.Context,
	tx *sql.Tx,
	id string,
	event workflow.Event,
	at time.Time,
	active bool,
) (int64, error) {
	const reference = `INSERT INTO session_activity(
 session_id,seq,run_id,revision,prompt_number,created_at_ms,workflow_subms_ns)
 VALUES(?,?,?,?,?,?,?)`
	seq, prompt, err := advance(ctx, tx, id, at.UnixMilli(), active)
	if err != nil {
		return 0, err
	}
	subms := event.CreatedAt.Nanosecond() % int(time.Millisecond)
	_, err = tx.ExecContext(ctx, reference, id, seq, event.RunID, event.Revision, prompt, at.UnixMilli(), subms)
	if err != nil {
		return 0, fmt.Errorf("reference workflow %s@r%d for %s: %w", event.RunID, event.Revision, id, err)
	}
	return seq, nil
}
