// Package activity orders references to execution and workflow facts in their originating transaction.
package activity

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// Resolve the caller's top-level owner on the writer, following global parent
// sessions by primary key rather than scanning the fleet for each output chunk.
const sessionLineage = `WITH RECURSIVE lineage(id,parent) AS (
 SELECT o.id,o.parent_session_id FROM sessions s JOIN orchestrators o ON o.id=s.orchestrator_id WHERE s.id=?1
 UNION
 SELECT o.id,o.parent_session_id FROM lineage l JOIN sessions s ON s.id=l.parent
 JOIN orchestrators o ON o.id=s.orchestrator_id
)`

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

// Execution reserves a reference for the execution fact that must exist by commit.
func Execution(ctx context.Context, tx *sql.Tx, id string, ms int64) (int64, error) {
	const reference = sessionLineage + ` INSERT INTO session_activity(task_id,caller_id,session_id,seq)
 VALUES(` + sessionIdentity + `)`
	seq, _, err := advance(ctx, tx, id, ms, true)
	if err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, reference, id, seq); err != nil {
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

// Workflow references a selected canonical event, retaining the session envelope and the finer event clock.
func Workflow(
	ctx context.Context,
	tx *sql.Tx,
	id string,
	event workflow.Event,
	at time.Time,
	active bool,
) (int64, error) {
	const reference = sessionLineage + ` INSERT INTO session_activity(
 task_id,caller_id,session_id,seq,run_id,revision,prompt_number,created_at_ms,workflow_subms_ns)
 VALUES(` + sessionIdentity + `,?3,?4,?5,?6,?7)`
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
