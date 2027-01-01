//go:build integration

package activity

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"

	"github.com/n-r-w/subfleet/internal/testutil/lineagetest"
)

// TestActivityLineage checks indexed ancestry and root resolution across two delegations.
func TestActivityLineage(t *testing.T) {
	t.Parallel()
	// Arrange a migrated writer with a nested caller.
	ctx := t.Context()
	lineagetest.Writer(t, func(tx *sql.Tx) {
		lineagetest.Plan(t, tx, insertExecution, []string{"sessions", "orchestrators"}, "s2", 3)
		lineagetest.Plan(t, tx, insertWorkflow, []string{"sessions", "orchestrators"}, "s2", 3, "run", 1, 1, 1, 0)
		lineagetest.Exec(t, tx, `INSERT INTO managed_calls(id,owner,epoch,tool,caller_session)
 VALUES('direct','root',0,'other',NULL),('nested','leaf',0,'other','s2')`)
		for id, owner := range map[string]string{"direct": "root", "nested": "leaf"} {
			// Act on each caller shape.
			kind := execution.EventKind(execution.ToolCall)
			lineagetest.Plan(t, tx, insertCall, []string{"managed_calls", "orchestrators"}, 1, kind, "", id)
			require.NoError(t, Call(ctx, tx, id, kind, ""))
			// Assert the root attribution retains the immediate caller.
			var task, caller string
			require.NoError(
				t,
				tx.QueryRowContext(ctx, "SELECT task_id,caller_id FROM session_activity WHERE call_id=?", id).
					Scan(&task, &caller),
			)
			require.Equal(t, "root", task)
			require.Equal(t, owner, caller)
		}
	})
}
