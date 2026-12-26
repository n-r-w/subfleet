//go:build integration

package workstage_test

import (
	"database/sql"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/workstage"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	"github.com/n-r-w/subfleet/internal/repository/taskroot"
	workstagerepo "github.com/n-r-w/subfleet/internal/repository/workstage"
	workstageuc "github.com/n-r-w/subfleet/internal/usecase/workstage"
)

// TestCatalogLifecycle verifies durable ordering, renaming, uniqueness, and category moves.
func TestCatalogLifecycle(t *testing.T) {
	t.Parallel()
	// Arrange a seeded SQLite catalog.
	ctx := t.Context()
	repo := workstagerepo.New(openDB(t))
	waiting, active := workstage.CategoryWaiting, workstage.CategoryActive
	catalog, err := repo.ListStages(ctx)
	require.NoError(t, err)
	require.Len(t, catalog, 4)
	for i, category := range workstage.AllCategories() {
		require.Equal(t, category, catalog[i].Stage.Category)
	}

	// Act and assert stage appends and case-folded duplicate detection across categories.
	first, err := repo.CreateStage(ctx, workstageuc.CreateStageInput{
		ID:       "qa",
		Name:     "Keep",
		Category: waiting,
	})
	require.NoError(t, err)
	require.Equal(t, 1, first.Stage.SortOrder)
	three, err := repo.CreateStage(ctx, workstageuc.CreateStageInput{
		ID:       "third",
		Name:     "Third",
		Category: waiting,
	})
	require.NoError(t, err)
	require.Equal(t, 2, three.Stage.SortOrder)
	_, err = repo.CreateStage(ctx, workstageuc.CreateStageInput{
		ID:       "duplicate",
		Name:     "keep",
		Category: active,
	})
	require.ErrorIs(t, err, workstage.ErrDuplicateName)

	// Act and assert a stale order fails and a full permutation reorders only the category.
	_, err = repo.ReorderStages(ctx, workstageuc.ReorderStagesInput{
		Category: waiting,
		StageIDs: []string{"qa", "third"},
	})
	require.ErrorIs(t, err, workstage.ErrOrderMismatch)
	catalog, err = repo.ReorderStages(ctx, workstageuc.ReorderStagesInput{
		Category: waiting,
		StageIDs: []string{"third", "qa", "waiting_review"},
	})
	require.NoError(t, err)
	require.Len(t, catalog, 6)
	for i, id := range []string{"third", "qa", "waiting_review"} {
		require.Equal(t, id, catalog[i+2].Stage.ID)
		require.Equal(t, i, catalog[i+2].Stage.SortOrder)
	}

	// Act and assert rename-to-self is valid and moving appends and compacts within categories.
	moved, err := repo.UpdateStage(ctx, workstageuc.UpdateStageInput{
		ID:       "qa",
		Name:     mo.Some("keep"),
		Category: mo.Some(active),
	})
	require.NoError(t, err)
	require.Equal(t, workstage.Stage{
		ID:        "qa",
		Name:      "keep",
		Category:  active,
		SortOrder: 1,
	}, moved.Stage)
	_, err = repo.UpdateStage(ctx, workstageuc.UpdateStageInput{
		ID:       "qa",
		Name:     mo.Some("Third"),
		Category: mo.None[workstage.Category](),
	})
	require.ErrorIs(t, err, workstage.ErrDuplicateName)
	_, err = repo.UpdateStage(ctx, workstageuc.UpdateStageInput{
		ID:       "absent",
		Name:     mo.Some("new"),
		Category: mo.None[workstage.Category](),
	})
	require.ErrorIs(t, err, workstage.ErrUnknownStage)
	catalog, err = repo.ListStages(ctx)
	require.NoError(t, err)
	require.Equal(t, "waiting_review", catalog[4].Stage.ID)
	require.Equal(t, 1, catalog[4].Stage.SortOrder)

	// Act by deleting at the start of the active category and assert the end is compacted.
	result, err := repo.DeleteStage(ctx, "in_progress")
	require.NoError(t, err)
	require.Zero(t, result.ClearedCount)
	catalog, err = repo.ListStages(ctx)
	require.NoError(t, err)
	require.Equal(t, "qa", catalog[1].Stage.ID)
	require.Zero(t, catalog[1].Stage.SortOrder)
	_, err = repo.DeleteStage(ctx, "in_progress")
	require.ErrorIs(t, err, workstage.ErrUnknownStage)
}

// TestRootAssignments covers visible-root admission, fencing, archiving, and pre-delete counts.
func TestRootAssignments(t *testing.T) {
	t.Parallel()
	// Arrange visible external and standalone roots, and one unobservable registration.
	ctx := t.Context()
	db := openDB(t)
	repo := workstagerepo.New(db)
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		const sql = `INSERT INTO orchestrators(id,token_hash,initialized_at_ms,work_stage_id)
 VALUES ('external','external',1,NULL), ('hidden','hidden',1,'research');
 INSERT INTO workflow_runs(id,workflow_id,initiator,cwd,physical_cwd,definition_json,route_json,visited_json,
 stage_id,revision,status,created_at_ms,updated_at_ms,orchestrator_id)
 VALUES ('covered','flow','','','','{}','[]','[]','start',1,'finished',1,1,'external'),
 ('standalone','flow','','','','{}','[]','[]','start',1,'finished',1,1,NULL)`
		_, err := tx.ExecContext(ctx, sql)
		return err
	}))

	// Act and assert both visible root kinds can assign and clear an existing stage.
	stage := mo.Some("research")
	for _, id := range []string{"external", "standalone"} {
		assigned, err := repo.SetTaskStage(ctx, id, stage)
		require.NoError(t, err)
		require.Equal(t, "research", assigned.WorkStage.OrEmpty().ID)
		cleared, err := repo.SetTaskStage(ctx, id, mo.None[string]())
		require.NoError(t, err)
		require.True(t, cleared.WorkStage.IsNone())
		_, err = repo.SetTaskStage(ctx, id, stage)
		require.NoError(t, err)
	}

	// Act and assert unknown task, unknown stage, and lifecycle conflicts are distinct.
	for _, id := range []string{"hidden", "covered", "absent"} {
		_, err := repo.SetTaskStage(ctx, id, stage)
		require.ErrorIs(t, err, workstageuc.ErrTaskNotFound)
	}
	_, err := repo.SetTaskStage(ctx, "external", mo.Some("absent"))
	require.ErrorIs(t, err, workstage.ErrUnknownStage)
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error { return taskroot.Guard(ctx, tx, "external") }))
	_, err = repo.SetTaskStage(ctx, "external", mo.None[string]())
	require.ErrorIs(t, err, branch.ErrFenced)
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		_, writeErr := tx.ExecContext(ctx, `UPDATE workflow_runs SET archived_at_ms=2 WHERE id='standalone'`)
		return writeErr
	}))
	_, err = repo.SetTaskStage(ctx, "standalone", mo.None[string]())
	require.ErrorIs(t, err, workstageuc.ErrTaskArchived)

	// Act and assert counts include both visible roots, but not the hidden assignment.
	catalog, err := repo.ListStages(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, catalog[0].ActiveTaskCount)
	require.Equal(t, 1, catalog[0].ArchivedTaskCount)
	updated, err := repo.UpdateStage(ctx, workstageuc.UpdateStageInput{
		ID:       "research",
		Name:     mo.Some("Discover"),
		Category: mo.None[workstage.Category](),
	})
	require.NoError(t, err)
	require.Equal(t, 1, updated.ActiveTaskCount)
	require.Equal(t, 1, updated.ArchivedTaskCount)
	deleted, err := repo.DeleteStage(ctx, "research")
	require.NoError(t, err)
	require.Equal(t, 2, deleted.ClearedCount)

	// Assert the foreign key clears all assignments, even hidden ones.
	var remaining int
	require.NoError(t, db.Reader.QueryRowContext(ctx, `SELECT
 (SELECT count(*) FROM orchestrators WHERE work_stage_id IS NOT NULL) +
 (SELECT count(*) FROM workflow_runs WHERE work_stage_id IS NOT NULL)`).Scan(&remaining))
	require.Zero(t, remaining)
}

// TestCatalogEditRollback verifies failed compaction leaves stage metadata and foreign keys intact.
func TestCatalogEditRollback(t *testing.T) {
	t.Parallel()
	// Arrange a stage after Research and a root using Research. Simulate a storage failure on compaction.
	ctx := t.Context()
	db := openDB(t)
	repo := workstagerepo.New(db)
	_, err := repo.CreateStage(ctx, workstageuc.CreateStageInput{
		ID:       "tail",
		Name:     "Next",
		Category: workstage.CategoryResearch,
	})
	require.NoError(t, err)
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		const fixture = `INSERT INTO workflow_runs(id,workflow_id,initiator,cwd,physical_cwd,definition_json,
 route_json,visited_json,stage_id,revision,status,created_at_ms,updated_at_ms,work_stage_id)
 VALUES ('task','flow','','','','{}','[]','[]','start',1,'finished',1,1,'research');
 CREATE TRIGGER reject_compaction BEFORE UPDATE OF sort_order ON work_stages
 WHEN OLD.id='tail' AND NEW.sort_order=0
 BEGIN SELECT RAISE(ABORT,'compaction failed'); END;`
		_, writeErr := tx.ExecContext(ctx, fixture)
		return writeErr
	}))

	// Act on a failed move and assert that neither name, category, nor order changed.
	_, err = repo.UpdateStage(ctx, workstageuc.UpdateStageInput{
		ID:       "research",
		Name:     mo.Some("New name"),
		Category: mo.Some(workstage.CategoryActive),
	})
	require.ErrorContains(t, err, "compaction failed")
	catalog, err := repo.ListStages(ctx)
	require.NoError(t, err)
	require.Equal(t, workstage.Stage{
		ID:        "research",
		Name:      "Research",
		Category:  workstage.CategoryResearch,
		SortOrder: 0,
	},
		catalog[0].Stage)

	// Act on a failed deletion and assert the stage and its assignment are retained after rollback.
	_, err = repo.DeleteStage(ctx, "research")
	require.ErrorContains(t, err, "compaction failed")
	catalog, err = repo.ListStages(ctx)
	require.NoError(t, err)
	require.Equal(t, "research", catalog[0].Stage.ID)
	require.Equal(t, 1, catalog[0].ActiveTaskCount)
	require.Equal(t, 1, catalog[1].Stage.SortOrder)

	// Act on a failed reorder and assert no new order is persisted.
	_, err = repo.ReorderStages(ctx, workstageuc.ReorderStagesInput{
		Category: workstage.CategoryResearch,
		StageIDs: []string{"tail", "research"},
	})
	require.ErrorContains(t, err, "compaction failed")
	unchanged, err := repo.ListStages(ctx)
	require.NoError(t, err)
	require.Equal(t, catalog, unchanged)
}

func openDB(t *testing.T) *sqlite.Service {
	t.Helper()
	db, err := sqlite.New(t.Context(), t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	return db
}
