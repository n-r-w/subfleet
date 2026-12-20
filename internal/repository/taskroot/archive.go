package taskroot

import (
	"context"
	"database/sql"

	"github.com/samber/mo"
)

// SetArchived writes a root archive timestamp, or clears it when absent.
// It reports only committed transitions once the caller's transaction commits.
func SetArchived(ctx context.Context, tx *sql.Tx, id string, standalone bool, at mo.Option[int64]) (bool, error) {
	const orchestrator = `UPDATE orchestrators SET archived_at_ms=?1 WHERE id=?2 AND parent_session_id IS NULL
 AND (archived_at_ms IS NULL) != (?1 IS NULL)`
	const workflow = `UPDATE workflow_runs SET archived_at_ms=?1
 WHERE id=?2 AND orchestrator_id IS NULL AND session_id IS NULL
 AND (archived_at_ms IS NULL) != (?1 IS NULL)`
	query := orchestrator
	if standalone {
		query = workflow
	}
	result, err := tx.ExecContext(ctx, query, at, id)
	if err != nil {
		return false, err
	}
	changed, err := result.RowsAffected()
	return changed != 0, err
}
