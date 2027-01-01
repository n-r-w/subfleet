//go:build integration

package execution_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/pkg/archivescope"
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
				Task:             "restored-before",
				Project:          "",
				RestoringIDs:     mo.None[[]string](),
				Groups:           projectgroup.Filter{},
				ScopeFingerprint: mo.None[string](),
			}
			during := uc.Selection{
				Task:             "restored-during",
				Project:          "",
				RestoringIDs:     mo.None[[]string](),
				Groups:           projectgroup.Filter{},
				ScopeFingerprint: mo.None[string](),
			}
			restored, err := repo.Restore(ctx, before)
			require.NoError(t, err)
			require.Equal(t, []string{before.Task}, restored)

			// Act by admitting the delete and attempting a public restore while its guards are held.
			admitted, err := uc.AdmitDelete(ctx, repo, uc.Selection{
				Task:             "",
				Project:          tc.project,
				RestoringIDs:     mo.None[[]string](),
				Groups:           projectgroup.Filter{},
				ScopeFingerprint: mo.None[string](),
			}, true, false, false)
			require.NoError(t, err)
			_, err = repo.Restore(ctx, during)

			// Assert admission skipped the already-restored task and the public restore during drain was fenced.
			require.ErrorIs(t, err, branch.ErrFenced)
			require.Equal(t, []string{"restored-during", "still-archived"}, admitted.IDs)

			// Act by clearing the timestamp through SQLite alone and running writer-side finalization.
			writeDeleteFixture(t, db, `UPDATE workflow_runs SET archived_at_ms=NULL WHERE id='restored-during'`)
			deleted, err := uc.FinalizeDelete(ctx, repo, admitted, true)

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

// TestScopedEmptyArchiveAdmissionAndFinalizationRaces checks admission fingerprint verification
// and finalization group membership intersection.
func TestScopedEmptyArchiveAdmissionAndFinalizationRaces(t *testing.T) {
	t.Parallel()
	// Arrange archived tasks across two projects in grp_work and one archived task in grp_other.
	workAKey := projectid.Key("", "/work-a")
	workBKey := projectid.Key("", "/work-b")
	otherKey := projectid.Key("", "/other")
	seed := `INSERT INTO projects(key,name,root_path,explicit,created_at_ms,updated_at_ms) VALUES
 ('` + workAKey + `','WorkA','/work-a',1,1,1),
 ('` + workBKey + `','WorkB','/work-b',1,1,1),
 ('` + otherKey + `','Other','/other',1,1,1);
 INSERT INTO project_groups(id,name,created_at_ms,updated_at_ms) VALUES
 ('grp_work','Work',1,1),('grp_other','Other',1,1);
 INSERT INTO project_group_memberships(project_key,group_id,created_at_ms) VALUES
 ('` + workAKey + `','grp_work',1),
 ('` + workBKey + `','grp_work',1),
 ('` + otherKey + `','grp_other',1);
 INSERT INTO workflow_runs(id,workflow_id,initiator,cwd,physical_cwd,definition_json,route_json,
  visited_json,stage_id,revision,status,created_at_ms,updated_at_ms,archived_at_ms) VALUES
 ('arch-a','check','orchestrator','/work-a','/work-a','{}','[]','{}','work',1,'exited',1,1,200),
 ('arch-b','check','orchestrator','/work-b','/work-b','{}','[]','{}','work',1,'exited',2,2,200),
 ('arch-other','check','orchestrator','/other','/other','{}','[]','{}','work',1,'exited',3,3,200),
 ('active-a','check','orchestrator','/work-a','/work-a','{}','[]','{}','work',1,'active',4,4,NULL);`
	db := withDeleteDB(t, seed)
	repo := lifecycle.New(db, store.New(db, nil))
	ctx := t.Context()
	workFilter := projectgroup.Filter{
		GroupIDs:         []string{"grp_work"},
		IncludeUngrouped: false,
	}

	// Act with a stale fingerprint at admission.
	_, err := uc.AdmitDelete(ctx, repo, uc.Selection{
		Task:             "",
		Project:          "",
		RestoringIDs:     mo.None[[]string](),
		Groups:           workFilter,
		ScopeFingerprint: mo.Some(archivescope.Fingerprint([]string{"arch-a"})),
	}, true, false, false)
	// Assert admission fails with ErrArchiveScopeChanged and acquires zero guards.
	require.ErrorIs(t, err, uc.ErrArchiveScopeChanged)
	require.Zero(t, countLifecycleGuards(t, ctx, db))

	// Act with the exact fingerprint over arch-a and arch-b.
	admitted, err := uc.AdmitDelete(ctx, repo, uc.Selection{
		Task:             "",
		Project:          "",
		RestoringIDs:     mo.None[[]string](),
		Groups:           workFilter,
		ScopeFingerprint: mo.Some(archivescope.Fingerprint([]string{"arch-a", "arch-b"})),
	}, true, false, false)
	require.NoError(t, err)
	require.Equal(t, []string{"arch-a", "arch-b"}, admitted.IDs)
	require.Equal(t, workFilter, admitted.Groups)
	require.Equal(t, 2, countLifecycleGuards(t, ctx, db))

	// Arrange concurrent membership drift between admission and finalization:
	// WorkB leaves grp_work, while Other joins grp_work.
	writeDeleteFixture(
		t,
		db,
		`DELETE FROM project_group_memberships WHERE project_key='`+workBKey+`' AND group_id='grp_work';
 INSERT INTO project_group_memberships(project_key,group_id,created_at_ms) VALUES('`+otherKey+`','grp_work',2);`,
	)

	// Act by finalizing the admitted deletion.
	deleted, err := uc.FinalizeDelete(ctx, repo, admitted, true)
	// Assert only arch-a is deleted; arch-b (moved out), arch-other (not admitted), and active-a survive,
	// and all originally acquired guards (including arch-b's) are released.
	require.NoError(t, err)
	require.Equal(t, []string{"arch-a"}, deleted.TaskIDs)
	require.Zero(t, countLifecycleGuards(t, ctx, db))
	rows, err := db.Reader.QueryContext(ctx, `SELECT id FROM workflow_runs ORDER BY id`)
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	var remaining []string
	for rows.Next() {
		var id string
		require.NoError(t, rows.Scan(&id))
		remaining = append(remaining, id)
	}
	require.NoError(t, rows.Err())
	require.Equal(t, []string{"active-a", "arch-b", "arch-other"}, remaining)
}

// countLifecycleGuards counts active rows in the writer-local task lifecycle guard table.
func countLifecycleGuards(t *testing.T, ctx context.Context, db interface {
	Transact(context.Context, func(*sql.Tx) error) error
},
) int {
	t.Helper()
	var count int
	require.NoError(t, db.Transact(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT count(*) FROM task_lifecycle_guards`).Scan(&count)
	}))
	return count
}
