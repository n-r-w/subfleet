//go:build integration

package viewrow

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
)

// TestHeadCorrectionPlan selects the oldest admission without scanning a long reply's output.
func TestHeadCorrectionPlan(t *testing.T) {
	t.Parallel()
	// Arrange a migrated database with a long reply and no corrections.
	ctx := t.Context()
	db, err := sqlite.New(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	const owner, attempt = "task", 1
	const seed = `INSERT INTO orchestrators(id,initialized_at_ms,last_local_seq) VALUES('task',1,0);
 INSERT INTO managed_chats(orchestrator_id,configuration) VALUES('task','Review');
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES('task','{}',1,1,'working');
 INSERT INTO managed_attempts(owner,id,delivery) VALUES('task',1,'acknowledged');
 WITH RECURSIVE seq(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM seq WHERE n<20000)
 INSERT INTO managed_events(owner,attempt_id,kind,item_id,body) SELECT 'task',1,'text','answer','delta' FROM seq;`
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, seed); err != nil {
			return err
		}
		// Act on the long attempt without any admitted correction.
		empty, err := HeadCorrection(ctx, tx, owner, attempt)
		// Assert the history is not mistaken for a correction.
		require.NoError(t, err)
		require.True(t, empty.IsNone())
		return nil
	}))

	// Arrange two corrections whose operation ID and row insertion order differ from admission order.
	const admit = `INSERT INTO managed_operations(id,kind,target,digest,owner,epoch,attempt_id,disposition)
 VALUES ('alpha','steer','task','alpha','task',1,1,'admitted'),('zulu','steer','task','zulu','task',1,1,'admitted');
 INSERT INTO managed_events(owner,attempt_id,kind,item_id) VALUES
 ('task',1,'steer_admitted','zulu'),('task',1,'steer_admitted','alpha');
 INSERT INTO session_activity(task_id,created_at_ms,managed_event,visibility)
 SELECT 'task',1,id,2 FROM managed_events WHERE kind='steer_admitted' ORDER BY id;`
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, admit); err != nil {
			return err
		}
		// Act by reading the head and explaining its bound lookup.
		head, err := HeadCorrection(ctx, tx, owner, attempt)
		require.NoError(t, err)
		rows, err := tx.QueryContext(ctx, "EXPLAIN QUERY PLAN "+headCorrectionQuery,
			execution.SteerAdmitted, owner, attempt, chat.Admitted, chat.Steer)
		require.NoError(t, err)
		defer func() { require.NoError(t, rows.Close()) }()
		var plan []string
		for rows.Next() {
			var id, parent, auxiliary int
			var detail string
			require.NoError(t, rows.Scan(&id, &parent, &auxiliary, &detail))
			plan = append(plan, detail)
		}
		// Assert admission order wins and the engine probes matching event identities from indexed operations.
		require.NoError(t, rows.Err())
		require.Equal(t, "zulu", head.MustGet().ID)
		probes := strings.Join(plan, "\n")
		require.Contains(t, probes, "managed_operation_attempt (owner=? AND attempt_id=? AND disposition=?)")
		require.Contains(t, probes, "managed_items (owner=? AND attempt_id=? AND item_id=?)")
		return nil
	}))
}
