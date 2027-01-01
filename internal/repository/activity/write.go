// Package activity orders references to execution and workflow facts in their originating transaction.
package activity

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/n-r-w/subfleet/internal/repository/taskroot"

	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// sessionIdentity selects the root task owner, caller orchestrator, session ID, and sequence for an activity row.
const sessionIdentity = `(SELECT id FROM lineage WHERE parent IS NULL),
 (SELECT orchestrator_id FROM sessions WHERE id=?1),?1,?2`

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

// insertExecution records a session event reference.
const insertExecution = `WITH RECURSIVE ` + taskroot.SessionLineageCTE + `
 INSERT INTO session_activity(task_id,caller_id,session_id,seq)
 VALUES(` + sessionIdentity + `)`

// Execution reserves a reference for the execution fact that must exist by commit.
func Execution(ctx context.Context, tx *sql.Tx, id string, ms int64) (int64, error) {
	seq, _, err := advance(ctx, tx, id, ms, true)
	if err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, insertExecution, id, seq); err != nil {
		return 0, fmt.Errorf("reference execution event %d for %s: %w", seq, id, err)
	}
	return seq, nil
}

// Standalone references a root workflow without allocating session history.
func Standalone(ctx context.Context, tx *sql.Tx, owner string, event workflow.Event) error {
	const reference = `INSERT INTO session_activity(task_id,caller_id,run_id,revision,created_at_ms,workflow_subms_ns)
 VALUES(?,?,?,?,?,?)`
	_, err := tx.ExecContext(ctx, reference, owner, owner, event.RunID, event.Revision, event.CreatedAt.UnixMilli(),
		event.CreatedAt.Nanosecond()%int(time.Millisecond))
	if err != nil {
		return fmt.Errorf("reference standalone workflow %s@r%d: %w", event.RunID, event.Revision, err)
	}
	return nil
}

// insertWorkflow records a workflow event reference.
const insertWorkflow = `WITH RECURSIVE ` + taskroot.SessionLineageCTE + `
 INSERT INTO session_activity(
 task_id,caller_id,session_id,seq,run_id,revision,prompt_number,created_at_ms,workflow_subms_ns)
 VALUES(` + sessionIdentity + `,?3,?4,?5,?6,?7)`

// Workflow references a selected canonical event, retaining the session envelope and the finer event clock.
func Workflow(
	ctx context.Context,
	tx *sql.Tx,
	id string,
	event workflow.Event,
	at time.Time,
	active bool,
) (int64, error) {
	seq, prompt, err := advance(ctx, tx, id, at.UnixMilli(), active)
	if err != nil {
		return 0, err
	}
	subms := event.CreatedAt.Nanosecond() % int(time.Millisecond)
	_, err = tx.ExecContext(ctx, insertWorkflow, id, seq, event.RunID, event.Revision, prompt, at.UnixMilli(), subms)
	if err != nil {
		return 0, fmt.Errorf("reference workflow %s@r%d for %s: %w", event.RunID, event.Revision, id, err)
	}
	return seq, nil
}
