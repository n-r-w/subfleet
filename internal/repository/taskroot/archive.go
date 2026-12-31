package taskroot

import (
	"context"
	"database/sql"
)

// Archive records an archive timestamp and clears any prior restore marker on an active root.
// It reports only committed transitions once the caller's transaction commits.
func Archive(ctx context.Context, tx *sql.Tx, id string, standalone bool, at int64) (bool, error) {
	const orchestrator = `UPDATE orchestrators SET archived_at_ms=?1, restored_at_ms=NULL
 WHERE id=?2 AND parent_session_id IS NULL AND archived_at_ms IS NULL`
	const workflow = `UPDATE workflow_runs SET archived_at_ms=?1, restored_at_ms=NULL
 WHERE id=?2 AND orchestrator_id IS NULL AND session_id IS NULL AND archived_at_ms IS NULL`
	return execArchiveTransition(ctx, tx, orchestrator, workflow, id, standalone, at)
}

// Restore clears archive state and records a fresh restore timestamp on an archived root.
// It reports only committed transitions once the caller's transaction commits.
func Restore(ctx context.Context, tx *sql.Tx, id string, standalone bool, at int64) (bool, error) {
	const orchestrator = `UPDATE orchestrators SET archived_at_ms=NULL, restored_at_ms=?1
 WHERE id=?2 AND parent_session_id IS NULL AND archived_at_ms IS NOT NULL`
	const workflow = `UPDATE workflow_runs SET archived_at_ms=NULL, restored_at_ms=?1
 WHERE id=?2 AND orchestrator_id IS NULL AND session_id IS NULL AND archived_at_ms IS NOT NULL`
	return execArchiveTransition(ctx, tx, orchestrator, workflow, id, standalone, at)
}

// execArchiveTransition runs the selected root update and reports whether the row transitioned.
func execArchiveTransition(
	ctx context.Context, tx *sql.Tx, orchestratorQuery, workflowQuery, id string, standalone bool, at int64,
) (bool, error) {
	query := orchestratorQuery
	if standalone {
		query = workflowQuery
	}
	result, err := tx.ExecContext(ctx, query, at, id)
	if err != nil {
		return false, err
	}
	changed, err := result.RowsAffected()
	return changed != 0, err
}
