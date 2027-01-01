//go:build integration

package execution_test

import (
	"database/sql"
	"testing"

	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"

	store "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	"github.com/n-r-w/subfleet/internal/repository/lifecycle"
	uc "github.com/n-r-w/subfleet/internal/usecase/lifecycle"
)

// TestDeleteStandaloneLinks checks that either side of an unowned workflow replacement can be deleted independently.
func TestDeleteStandaloneLinks(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name         string
		task         string
		archivedOnly bool
		deleted      []string
		remaining    []string
	}{
		{name: "successor", task: "B", archivedOnly: false, deleted: []string{"B"}, remaining: []string{"A"}},
		{name: "predecessor", task: "A", archivedOnly: false, deleted: []string{"A"}, remaining: []string{"B"}},
		{name: "both", task: "", archivedOnly: false, deleted: []string{"A", "B"}, remaining: []string{}},
		{name: "archive", task: "", archivedOnly: true, deleted: []string{"B"}, remaining: []string{"A"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange an active predecessor and archived successor with no owning session or orchestrator.
			ctx := t.Context()
			db := store.OpenSeededTestDB(t, t.TempDir())
			require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
				const seed = `INSERT INTO workflow_runs(id,workflow_id,initiator,cwd,physical_cwd,definition_json,route_json,
 visited_json,stage_id,revision,status,created_at_ms,updated_at_ms,successor_id,archived_at_ms) VALUES
 ('A','check','orchestrator','/main','/main','{}','[]','{}','work',1,'active',1,1,'B',NULL),
 ('B','check','orchestrator','/main','/main','{}','[]','{}','work',1,'active',1,1,NULL,200);`
				_, err := tx.ExecContext(ctx, seed)
				return err
			}))
			repo := lifecycle.New(db, store.New(db, nil))

			// Act by admitting and finalizing the requested deletion.
			project := ""
			if tc.task == "" && !tc.archivedOnly {
				project = projectid.Key("", "/main")
			}
			admitted, err := uc.AdmitDelete(ctx, repo, uc.Selection{
				Task:             tc.task,
				Project:          project,
				RestoringIDs:     mo.None[[]string](),
				Groups:           projectgroup.Filter{},
				ScopeFingerprint: mo.None[string](),
			}, tc.archivedOnly, false, false)
			require.NoError(t, err)
			result, err := uc.FinalizeDelete(ctx, repo, admitted, tc.archivedOnly)

			// Assert exact deletion, retained history and cleared live successor references.
			require.NoError(t, err)
			require.Equal(t, tc.deleted, result.TaskIDs)
			require.Equal(t, tc.deleted, result.RunIDs)
			require.Empty(t, result.SessionIDs)
			page, status, err := inspection.New(db.Reader).ReadTaskActivity(ctx, tc.deleted[0], 0, 10, 200)
			require.NoError(t, err)
			require.Empty(t, page.Rows)
			require.Equal(t, webmonitor.TaskActivityMissing, status)
			rows, err := db.Reader.QueryContext(ctx, `SELECT id,successor_id IS NULL FROM workflow_runs ORDER BY id`)
			require.NoError(t, err)
			defer func() { require.NoError(t, rows.Close()) }()
			ids := make([]string, 0, len(tc.remaining))
			for rows.Next() {
				var id string
				var cleared bool
				require.NoError(t, rows.Scan(&id, &cleared))
				require.True(t, cleared)
				ids = append(ids, id)
			}
			require.NoError(t, rows.Err())
			require.Equal(t, tc.remaining, ids)
			violations, err := db.Reader.QueryContext(ctx, `PRAGMA foreign_key_check`)
			require.NoError(t, err)
			defer func() { require.NoError(t, violations.Close()) }()
			require.False(t, violations.Next())
			require.NoError(t, violations.Err())
		})
	}
}
