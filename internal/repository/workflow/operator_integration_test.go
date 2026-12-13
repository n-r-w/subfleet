//go:build integration

package workflow

import (
	"database/sql"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	"github.com/n-r-w/subfleet/internal/usecase/operator"
)

// TestRunWindow checks the cutoff and tie order without loading private payloads or applying the session cap.
func TestRunWindow(t *testing.T) {
	t.Parallel()
	// Arrange an older active run, tied changes, 21 recent closures and neighboring projects.
	db, err := sqlite.New(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	const seed = `WITH RECURSIVE ids(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM ids WHERE i<21)
 INSERT INTO workflow_runs(id,workflow_id,agent,initiator,cwd,physical_cwd,definition_json,route_json,visited_json,
 stage_id,revision,status,created_at_ms,updated_at_ms)
 SELECT key,'test','main','main',path,path,'invalid','invalid','invalid','stage',1,state,0,changed FROM (
 SELECT 'old' key,'/p' path,'active' state,0 changed
 UNION ALL SELECT 'b','/p','active',1 UNION ALL SELECT 'a','/p/sub','active',1
 UNION ALL SELECT 'expired','/p','exited',99 UNION ALL SELECT 'neighbor','/p2','active',101
 UNION ALL SELECT printf('recent%02d',i),'/p','exited',99+i FROM ids)`
	require.NoError(t, db.Transact(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), seed)
		return err
	}))
	var scope operator.Scope
	scope.Root = mo.Some("/p")
	// Act with a fixed cutoff at the oldest included closure.
	runs, err := New(db).ListOperatorRuns(t.Context(), scope, time.UnixMilli(100))
	// Assert active first, then all eligible closures in descending change order.
	require.NoError(t, err)
	require.Len(t, runs, 24)
	require.Equal(t, "a", runs[0].RunID)
	require.Equal(t, "b", runs[1].RunID)
	require.Equal(t, "old", runs[2].RunID)
	require.Equal(t, "recent21", runs[3].RunID)
	require.Equal(t, "recent01", runs[23].RunID)
}
