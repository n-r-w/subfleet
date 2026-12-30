//go:build integration

package inspection

import (
	"database/sql"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// TestSteeringContinuation reads bounded saved bodies while counting all pending corrections at the cut.
func TestSteeringContinuation(t *testing.T) {
	t.Parallel()
	// Arrange an older attempt and an active attempt with finished, withdrawn, and still pending corrections.
	db, err := sqlite.New(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	const fixture = `
 INSERT INTO orchestrators(id,initialized_at_ms,physical_cwd) VALUES ('owner',1,'/project');
 INSERT INTO managed_chats(orchestrator_id,configuration) VALUES ('owner','Review');
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES ('owner','{}',1,2,'working');
 INSERT INTO managed_attempts(owner,id,delivery,outcome) VALUES
 ('owner',1,'acknowledged','completed'),('owner',2,'acknowledged',NULL);
 WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<56)
 INSERT INTO managed_operations(id,kind,target,digest,owner,epoch,attempt_id,disposition,input,accepted_at_ms)
 SELECT 'c'||i,'steer','owner','','owner',1,2,CASE i WHEN 2 THEN 'done' WHEN 3 THEN 'withdrawn' ELSE 'admitted' END,
 'saved '||i,100+i FROM n;
 INSERT INTO managed_events(owner,attempt_id,kind,item_id)
 SELECT owner,attempt_id,'steer_admitted',id FROM managed_operations ORDER BY rowid;
 INSERT INTO managed_events(owner,attempt_id,kind,item_id) VALUES ('owner',2,'steer_posted','c2');
 INSERT INTO session_activity(task_id,created_at_ms,managed_event,visibility)
 SELECT owner,1000,id,CASE WHEN kind='steer_admitted' THEN 2 ELSE 0 END FROM managed_events ORDER BY id;
 WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<1000)
 INSERT INTO managed_operations(id,kind,target,digest,owner,epoch,attempt_id,disposition,input)
 SELECT 'old'||i,'steer','owner','','owner',1,1,'done','old' FROM n;
 INSERT INTO managed_events(owner,attempt_id,kind,item_id)
 SELECT owner,attempt_id,'steer_admitted',id FROM managed_operations WHERE attempt_id=1 ORDER BY rowid;
 INSERT INTO managed_events(owner,attempt_id,kind,item_id)
 SELECT owner,attempt_id,'steer_posted',id FROM managed_operations WHERE attempt_id=1 ORDER BY rowid;
 INSERT INTO session_activity(task_id,created_at_ms,managed_event,visibility)
 SELECT owner,1000,id,CASE WHEN kind='steer_admitted' THEN 2 ELSE 0 END
 FROM managed_events WHERE attempt_id=1 ORDER BY id;
 ANALYZE;`
	db.Reader.SetMaxIdleConns(0)
	require.NoError(t, db.Transact(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), fixture)
		return err
	}))
	repo := New(db.Reader)
	// Act by reading the first page and its continuation in one snapshot.
	require.NoError(t, repo.WithReadSnapshot(t.Context(), func(read webmonitor.SessionReadSnapshot) error {
		first, err := read.ReadSteering(t.Context(), "owner", 2, 0, 50)
		require.NoError(t, err)
		// Assert that admission ordering, body hydration and the exact total survive posted and withdrawn holes.
		require.EqualValues(t, 54, first.Total)
		require.True(t, first.HasMore)
		require.Len(t, first.Items, 50)
		require.Equal(t, "c1", first.Items[0].Correction.ID)
		require.Equal(t, "c4", first.Items[1].Correction.ID)
		require.Equal(t, time.UnixMilli(104).UTC(), first.Items[1].AcceptedAt.MustGet())
		require.Equal(t, "c52", first.Items[49].Correction.ID)

		// Act by continuing strictly after the last admission cursor.
		next, err := read.ReadSteering(t.Context(), "owner", 2, first.Items[49].AdmissionCursor, 50)
		require.NoError(t, err)
		// Assert there is no overlap or loss and the continuation reports the same total.
		require.Equal(t, first.Total, next.Total)
		require.False(t, next.HasMore)
		require.Len(t, next.Items, 4)
		require.Equal(t, "saved 53", next.Items[0].Correction.Text)
		require.Equal(t, "c56", next.Items[3].Correction.ID)
		return nil
	}))

	// Act by explaining the same query after collecting statistics on the mixed history.
	plan := explainTaskQuery(t, db, readSteeringSQL, "owner", 2, 0, 50)
	// Assert the candidate path uses the owner/attempt index and the page hydrates by operation rowid.
	require.Contains(t, plan, "SEARCH op USING INDEX managed_operation_attempt (owner=? AND attempt_id=?)")
	require.Contains(t, plan, "SEARCH op USING INTEGER PRIMARY KEY (rowid=?) LEFT-JOIN")
}
