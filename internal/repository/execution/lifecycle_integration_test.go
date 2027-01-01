//go:build integration

package execution_test

import (
	"context"
	"database/sql"
	"strconv"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
	store "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	"github.com/n-r-w/subfleet/internal/repository/lifecycle"
	"github.com/n-r-w/subfleet/internal/repository/sqlite"
	workflowrepo "github.com/n-r-w/subfleet/internal/repository/workflow"
	uc "github.com/n-r-w/subfleet/internal/usecase/lifecycle"
	"github.com/n-r-w/subfleet/internal/usecase/live"
	"github.com/n-r-w/subfleet/internal/usecase/operator"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// verifyArchivedReaders checks active Operator lists against archived direct history.
func verifyArchivedReaders(
	t *testing.T, ctx context.Context, db *sqlite.Service, queries *inspection.Service, monitor *webmonitor.Service,
) {
	t.Helper()
	// Act against the lists after archiving a root and a standalone run.
	sessions, err := queries.ListOperatorSessions(ctx, operator.ListQuery{
		Scope:         operator.Scope{},
		Faults:        map[string]delegation.View{},
		InactiveSince: time.UnixMilli(0),
		InactiveLimit: 1,
	})
	require.NoError(t, err)
	runs, err := workflowrepo.New(db).ListOperatorRuns(ctx, operator.Scope{}, time.UnixMilli(0))
	require.NoError(t, err)
	// Assert archived rows are filtered before the active window.
	require.Len(t, sessions, 1)
	require.Equal(t, "other", sessions[0].View.ID)
	require.Len(t, runs, 1)
	require.Equal(t, "known", runs[0].RunID)

	// Act by opening the archived root directly and checking its Operator history boundary.
	detail, err := monitor.GetTask(ctx, web.TaskQuery{
		ID: "orch-1",
		Page: web.TimelinePage{
			Before:       mo.None[int64](),
			After:        mo.None[int64](),
			AroundCursor: mo.None[int64](),
			Seek:         mo.None[int64](),
			Limit:        10,
		},
	})
	require.NoError(t, err)
	boundary, err := queries.FindHistoryBoundary(ctx, "parent", operator.Scope{})
	// Assert the archived root and its delegated history remain inspectable.
	require.NoError(t, err)
	require.True(t, detail.Task.ArchivedAt.IsSome())
	require.Len(t, detail.Sessions, 3)
	require.True(t, boundary.IsSome())
}

// TestManagedArchiveAdmission distinguishes an idle resident from an empty launch.
func TestManagedArchiveAdmission(t *testing.T) {
	t.Parallel()
	// Arrange an idle managed project.
	ctx := t.Context()
	db, writer := openStores(t)
	execution := store.New(db, nil)
	repo := lifecycle.New(db, execution)
	_, err := writer.ExecContext(ctx, `UPDATE orchestrators SET physical_cwd='/main',managed_epoch=1 WHERE id='orch-1';
 INSERT INTO managed_chats(orchestrator_id,configuration) VALUES('orch-1','Review');
 INSERT INTO managed_conversations(owner,settings,revision,attempt_id,status) VALUES('orch-1','{}',1,0,'ready');`)
	require.NoError(t, err)
	var selection uc.Selection
	selection.Project = projectid.Key("", "/main")
	// Act and assert idle teardown inspects residency without a Stop.
	admission, err := uc.AdmitArchive(ctx, repo, selection, false)
	require.NoError(t, err)
	require.Len(t, admission.Members, 1)
	require.False(t, admission.Members[0].Active)
	require.NoError(t, execution.Fenced(ctx, "orch-1"))
	require.NoError(t, repo.Abort(ctx, admission))
	// Arrange a launch with no pending message or compaction.
	_, err = writer.ExecContext(ctx, "UPDATE managed_conversations SET status='starting'")
	require.NoError(t, err)
	preview, err := stopService(execution).InspectBranch(ctx, branch.Target{
		Task:    "orch-1",
		Session: "",
	})
	require.NoError(t, err)
	require.Empty(t, preview.Members)
	// Act and assert confirmation rolls back the guard and a confirmed retry fences the launch.
	_, err = uc.AdmitArchive(ctx, repo, selection, false)
	var active uc.ActiveWorkError
	require.ErrorAs(t, err, &active)
	require.Equal(t, 1, active.RunningChats)
	admission, err = uc.AdmitArchive(ctx, repo, selection, true)
	require.NoError(t, err)
	require.Len(t, admission.Members, 1)
	require.True(t, admission.Members[0].Preparing)
	require.ErrorIs(t, execution.Fenced(ctx, "orch-1"), branch.ErrFenced)
}

// TestProjectArchiveBatch verifies authoritative project membership, guard conflicts, and exact Undo.
func TestProjectArchiveBatch(t *testing.T) {
	t.Parallel()
	// Arrange one external origin inferred from workflow activity and two unowned runs in the same project.
	ctx := t.Context()
	db := store.OpenSeededTestDB(t, t.TempDir())
	err := db.Transact(ctx, func(tx *sql.Tx) error {
		const seed = `INSERT INTO orchestrators(id,initialized_at_ms) VALUES('orch-1',1);
 INSERT INTO workflow_runs(id,workflow_id,initiator,cwd,physical_cwd,definition_json,route_json,visited_json,
 stage_id,revision,status,created_at_ms,updated_at_ms,orchestrator_id,archived_at_ms) VALUES
 ('owned','check','orchestrator','/main','/main','{}','[]','{}','work',1,'active',1,1,'orch-1',NULL),
 ('standalone','check','orchestrator','/main','/main','{}','[]','{}','work',1,'active',1,1,NULL,NULL),
 ('already','check','orchestrator','/main','/main','{}','[]','{}','work',1,'active',1,1,NULL,200)`
		_, err := tx.ExecContext(ctx, seed)
		return err
	})
	require.NoError(t, err)
	repo := lifecycle.New(db, store.New(db, nil))
	monitor := newCheckoutMonitor(inspection.New(db.Reader), live.New(), nil, nil, "")
	query := web.TasksQuery{
		Archived:    false,
		ProjectSort: web.ProjectSortName,
		TaskSort:    web.TaskSortCreated,
		ParkedLast:  false,
		StageFilter: web.StageFilter{},
		Project:     mo.None[string](),
		GroupFilter: projectgroup.Filter{},
		Search:      mo.Some("main"),
		SearchMode:  web.TaskSearchAll,
		Limit:       1,
		Offset:      0,
	}
	// Act by using the sidebar's key with the authoritative summary and admitting archive.
	page, err := monitor.ListTasks(ctx, query)
	require.NoError(t, err)
	key := page.Tasks[0].Project.Key
	summary, err := uc.ReadSummary(ctx, repo, key)
	require.NoError(t, err)
	selected := uc.Selection{
		Task:             "",
		Project:          key,
		RestoringIDs:     mo.None[[]string](),
		Groups:           projectgroup.Filter{},
		ScopeFingerprint: mo.None[string](),
	}
	admitted, err := uc.AdmitArchive(ctx, repo, selected, false)
	require.NoError(t, err)
	// Assert counts ignore pagination and only active batch members were admitted.
	require.EqualValues(t, 1, page.ArchivedCount)
	require.Equal(t, mo.Some(int32(1)), page.ArchiveMatches)
	require.Equal(t, 2, summary.ActiveCount)
	require.Equal(t, 1, summary.ArchivedCount)
	require.Equal(t, []string{"orch-1", "standalone"}, admitted.IDs)

	// Act by racing a restore with the admitted batch and then committing the batch.
	_, err = repo.Restore(ctx, selected)
	require.ErrorIs(t, err, branch.ErrFenced)
	changed, err := uc.FinalizeArchive(ctx, repo, admitted)
	// Assert the competing restore rolled back without touching a different archived member.
	require.NoError(t, err)
	require.Equal(t, admitted.IDs, changed)
	query.Archived, query.Limit = true, 10
	archived, err := monitor.ListTasks(ctx, query)
	require.NoError(t, err)
	require.Len(t, archived.Tasks, 3)
	require.True(t, archived.ArchiveMatches.IsNone())

	// Act by undoing precisely this archive.
	selected.RestoringIDs = mo.Some(changed)
	undone, err := repo.Restore(ctx, selected)
	summary, readErr := uc.ReadSummary(ctx, repo, key)
	// Assert the older archived member stays archived.
	require.NoError(t, err)
	require.NoError(t, readErr)
	require.Equal(t, changed, undone)
	require.Equal(t, 1, summary.ArchivedCount)
	require.Equal(t, 2, summary.ActiveCount)
}

// BenchmarkFinalizeProjectArchive measures only writer finalization across histories of owned workflows.
func BenchmarkFinalizeProjectArchive(b *testing.B) {
	for _, size := range []int{100, 300, 600, 1000} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			// Arrange one owned workflow per external root, all in the same project.
			ctx := b.Context()
			db := store.OpenSeededTestDB(b, b.TempDir())
			err := db.Transact(ctx, func(tx *sql.Tx) error {
				const numbers = `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<?) `
				_, err := tx.ExecContext(ctx, numbers+`INSERT INTO orchestrators(id,initialized_at_ms)
 SELECT 'orch-'||i,1 FROM n`, size)
				if err != nil {
					return err
				}
				_, err = tx.ExecContext(
					ctx,
					numbers+`INSERT INTO workflow_runs(id,workflow_id,initiator,cwd,physical_cwd,
 definition_json,route_json,visited_json,stage_id,revision,status,created_at_ms,updated_at_ms,orchestrator_id)
 SELECT 'run-'||i,'check','orchestrator','/main','/main','{}','[]','{}','work',1,'active',1,1,'orch-'||i FROM n`,
					size,
				)
				return err
			})
			require.NoError(b, err)
			repo := lifecycle.New(db, store.New(db, nil))
			selection := uc.Selection{
				Task:             "",
				Project:          projectid.Key("", "/main"),
				RestoringIDs:     mo.None[[]string](),
				Groups:           projectgroup.Filter{},
				ScopeFingerprint: mo.None[string](),
			}
			for b.Loop() {
				b.StopTimer()
				admitted, err := uc.AdmitArchive(ctx, repo, selection, false)
				require.NoError(b, err)

				// Act by finalizing the admitted project under the writer lock.
				b.StartTimer()
				changed, err := uc.FinalizeArchive(ctx, repo, admitted)
				b.StopTimer()

				// Assert the whole batch changed, then restore it for the next measurement.
				require.NoError(b, err)
				require.Len(b, changed, size)
				_, err = repo.Restore(ctx, selection)
				require.NoError(b, err)
				b.StartTimer()
			}
		})
	}
}
