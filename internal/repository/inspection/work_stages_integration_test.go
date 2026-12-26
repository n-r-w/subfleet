//go:build integration

package inspection_test

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/workstage"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// TestTaskStageProjection reads the same nullable catalog metadata in list and detail snapshots.
func TestTaskStageProjection(t *testing.T) {
	t.Parallel()
	// Arrange a staged orchestrator, an archived staged standalone run, and an unstaged standalone run.
	ctx := t.Context()
	db, err := sqlite.New(ctx, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		const fixture = `INSERT INTO orchestrators(id,token_hash,initialized_at_ms,work_stage_id)
 VALUES ('external','external',1,'research');
 INSERT INTO workflow_runs(id,workflow_id,initiator,cwd,physical_cwd,definition_json,route_json,visited_json,
 stage_id,revision,status,created_at_ms,updated_at_ms,orchestrator_id,archived_at_ms,work_stage_id)
 VALUES ('child','flow','','','','{}','[]','[]','start',1,'finished',1,1,'external',NULL,NULL),
 ('standalone','flow','','','','{}','[]','[]','start',1,'finished',1,1,NULL,2,'waiting_review'),
 ('unstaged','flow','','','','{}','[]','[]','start',1,'finished',1,1,NULL,NULL,NULL);
 UPDATE work_stages SET name='Review patch',sort_order=1 WHERE id='waiting_review'`
		_, err := tx.ExecContext(ctx, fixture)
		return err
	}))
	repo := inspection.New(db.Reader)

	// Act and assert the list projection joins the current catalog for both root types.
	navigation, err := repo.ListTaskRows(ctx, nil)
	require.NoError(t, err)
	require.Len(t, navigation.Tasks, 3)
	for _, row := range navigation.Tasks {
		switch row.ID {
		case "external":
			require.Equal(t, workstage.Stage{
				ID:        "research",
				Name:      "Research",
				Category:  workstage.CategoryResearch,
				SortOrder: 0,
			}, row.WorkStage.OrEmpty())
		case "standalone":
			require.True(t, row.ArchivedAt.IsSome())
			require.Equal(t, workstage.Stage{
				ID:        "waiting_review",
				Name:      "Review patch",
				Category:  workstage.CategoryWaiting,
				SortOrder: 1,
			}, row.WorkStage.OrEmpty())
		default:
			require.Equal(t, "unstaged", row.ID)
			require.True(t, row.WorkStage.IsNone())
		}

		// Act through the task detail reader and assert it projects the same stage.
		require.NoError(t, repo.WithReadSnapshot(ctx, func(snapshot webmonitor.SessionReadSnapshot) error {
			detail, found, err := snapshot.ReadTask(ctx, webmonitor.TaskRead{
				ID:     row.ID,
				Faults: nil,
			})
			require.NoError(t, err)
			require.True(t, found)
			require.Equal(t, row.WorkStage, detail.Task.WorkStage)
			return nil
		}))
	}
}
