//go:build integration

package execution_test

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
	store "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/lifecycle"
	uc "github.com/n-r-w/subfleet/internal/usecase/lifecycle"
)

// TestArchivedDeletionRechecksAfterDrain checks both archive-wide and project-scoped deletion against restores.
func TestArchivedDeletionRechecksAfterDrain(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, project string }{
		{name: "empty archive", project: ""},
		{name: "archived project", project: projectid.Key("", "/main")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange three archived tasks in one project and restore one using the public repository operation.
			const seed = `INSERT INTO workflow_runs(id,workflow_id,initiator,cwd,physical_cwd,definition_json,route_json,
 visited_json,stage_id,revision,status,created_at_ms,updated_at_ms,archived_at_ms) VALUES
 ('restored-before','check','orchestrator','/main','/main','{}','[]','{}','work',1,'active',1,1,200),
 ('restored-during','check','orchestrator','/main','/main','{}','[]','{}','work',1,'active',1,1,200),
 ('still-archived','check','orchestrator','/main','/main','{}','[]','{}','work',1,'active',1,1,200)`
			db := withDeleteDB(t, seed)
			repo := lifecycle.New(db, store.New(db, nil))
			ctx := t.Context()
			before := uc.Selection{
				Task:         "restored-before",
				Project:      "",
				RestoringIDs: mo.None[[]string](),
			}
			during := uc.Selection{
				Task:         "restored-during",
				Project:      "",
				RestoringIDs: mo.None[[]string](),
			}
			restored, err := repo.Restore(ctx, before)
			require.NoError(t, err)
			require.Equal(t, []string{before.Task}, restored)

			// Act by admitting the delete and attempting a public restore while its guards are held.
			admitted, err := repo.AdmitDelete(ctx, uc.Selection{
				Task:         "",
				Project:      tc.project,
				RestoringIDs: mo.None[[]string](),
			}, true, false, false)
			require.NoError(t, err)
			_, err = repo.Restore(ctx, during)

			// Assert admission skipped the already-restored task and the public restore during drain was fenced.
			require.ErrorIs(t, err, branch.ErrFenced)
			require.Equal(t, []string{"restored-during", "still-archived"}, admitted.IDs)

			// Act by clearing the timestamp through SQLite alone and running writer-side finalization.
			writeDeleteFixture(t, db, `UPDATE workflow_runs SET archived_at_ms=NULL WHERE id='restored-during'`)
			deleted, err := repo.FinalizeDelete(ctx, admitted, true)

			// Assert exact deletion only of the still-archived task, and no stranded guard on the restored root.
			require.NoError(t, err)
			require.Equal(t, []string{"still-archived"}, deleted.TaskIDs)
			var active int
			require.NoError(
				t,
				db.Reader.QueryRowContext(ctx, `SELECT count(*) FROM workflow_runs WHERE archived_at_ms IS NULL`).
					Scan(&active),
			)
			require.Equal(t, 2, active)
			restored, err = repo.Restore(ctx, during)
			require.NoError(t, err)
			require.Empty(t, restored)
		})
	}
}
