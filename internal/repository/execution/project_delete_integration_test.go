//go:build integration

package execution_test

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
	store "github.com/n-r-w/subfleet/internal/repository/execution"
	"github.com/n-r-w/subfleet/internal/repository/lifecycle"
	execuc "github.com/n-r-w/subfleet/internal/usecase/execution"
	uc "github.com/n-r-w/subfleet/internal/usecase/lifecycle"
)

// TestDeleteRegisteredProjectWithoutTasks verifies project-only deletion and reversible admission.
func TestDeleteRegisteredProjectWithoutTasks(t *testing.T) {
	t.Parallel()
	// Arrange a registered project with no tasks but with one managed worktree.
	ctx := t.Context()
	db, writer := openStores(t)
	repo := lifecycle.New(db, nil)
	_, err := writer.ExecContext(ctx, `DELETE FROM orchestrators WHERE id='orch-1';
 INSERT INTO projects(key,name,root_path,explicit,created_at_ms,updated_at_ms)
 VALUES('project','Project','/main',1,0,0);
 INSERT INTO worktrees(id,project_key,path,ownership,status,created_at_ms,updated_at_ms)
 VALUES('wt','project','/wt','managed','creating',0,0)`)
	require.NoError(t, err)
	selection := uc.Selection{
		Task:             "",
		Project:          "project",
		RestoringIDs:     mo.None[[]string](),
		Groups:           projectgroup.Filter{},
		ScopeFingerprint: mo.None[string](),
	}

	// Act and assert that zero tasks do not hide the registered project's active worktree.
	summary, err := uc.ReadSummary(ctx, repo, selection.Project)
	require.NoError(t, err)
	require.True(t, summary.Registered)
	require.Equal(t, 1, summary.ManagedWorktreesCount)
	_, err = uc.AdmitDelete(ctx, repo, selection, false, false, true)
	var conflict workspace.ProjectHasManagedWorktreesError
	require.ErrorAs(t, err, &conflict)
	require.Equal(t, 1, conflict.ManagedWorktreesCount)

	// Arrange a project whose worktree has now been removed.
	_, err = writer.ExecContext(ctx, "UPDATE worktrees SET status='removed',removed_at_ms=1 WHERE id='wt'")
	require.NoError(t, err)

	// Act and assert a second admission cannot acquire the same guard until Abort releases it.
	admitted, err := uc.AdmitDelete(ctx, repo, selection, false, false, true)
	require.NoError(t, err)
	require.Empty(t, admitted.IDs)
	_, err = uc.AdmitDelete(ctx, repo, selection, false, false, true)
	require.ErrorIs(t, err, workspace.ErrProjectDeleting)
	launch := store.New(db, nil)
	reservation := execuc.Reservation{
		Configuration: "Review",
		Settings:      execuc.ManagedSettings{},
		Run:           mo.None[workflow.Run](),
		Origin: delegation.Origin{
			Initiator:    config.Orchestrator,
			CWD:          "/main",
			PhysicalCWD:  "/main",
			GitCommonDir: mo.None[string](),
		},
		Project: workspace.Project{
			MemoryExcluded: false,
			Key:            selection.Project,
			Name:           "Project",
			RootPath:       "/main",
			GitCommonDir:   mo.None[string](),
			Explicit:       true,
			DisplayName:    mo.None[string](),
			SetupScript:    mo.None[string](),
			CreatedAtMs:    0,
			UpdatedAtMs:    0,
		},
		WorktreeID: mo.None[string](),
	}
	_, err = launch.ReserveChat(ctx, chat.Intent{
		ID:     "create",
		Kind:   chat.Create,
		Target: "",
		Digest: "launch",
	}, reservation, "new-verifier")
	require.ErrorIs(t, err, workspace.ErrProjectDeleting)
	require.NoError(t, repo.Abort(ctx, admitted))

	// Act on a fresh admission and assert the committed registry removal without any deleted tasks.
	admitted, err = uc.AdmitDelete(ctx, repo, selection, false, false, true)
	require.NoError(t, err)
	deleted, err := uc.FinalizeDelete(ctx, repo, admitted, false)
	require.NoError(t, err)
	require.Empty(t, deleted.TaskIDs)
	require.Equal(t, selection.Project, deleted.ProjectDeleted.OrEmpty())
	require.ElementsMatch(t, []string{"/main", "/wt"}, deleted.OrphanedDirectories)
	_, err = uc.ReadSummary(ctx, repo, selection.Project)
	require.ErrorIs(t, err, uc.ErrUnknownProject)
}

// TestProjectDeleteRejectsNewExternalRoot preserves membership that appears after the initial review.
func TestProjectDeleteRejectsNewExternalRoot(t *testing.T) {
	t.Parallel()
	// Arrange a registered project and a not-yet-visible external root in that project.
	ctx := t.Context()
	db, writer := openStores(t)
	executions := store.New(db, nil)
	repo := lifecycle.New(db, executions)
	const root = "/main"
	key := projectid.Key("", root)
	_, err := writer.ExecContext(ctx, `INSERT INTO projects(key,name,root_path,explicit,created_at_ms,updated_at_ms)
 VALUES(?1,'Project',?2,1,1,1);
 UPDATE orchestrators SET physical_cwd=?2 WHERE id='orch-1'`, key, root)
	require.NoError(t, err)
	selection := uc.Selection{
		Task:             "",
		Project:          key,
		RestoringIDs:     mo.None[[]string](),
		Groups:           projectgroup.Filter{},
		ScopeFingerprint: mo.None[string](),
	}
	admitted, err := uc.AdmitDelete(ctx, repo, selection, false, false, true)
	require.NoError(t, err)
	require.Empty(t, admitted.IDs)

	// Act by making the external root visible through delegated work before finalization.
	reserveSession(t, executions)
	_, err = uc.FinalizeDelete(ctx, repo, admitted, false)

	// Assert the new root and project survive and the aborted deletion releases the project guard.
	require.ErrorIs(t, err, workspace.ErrProjectMembershipChanged)
	require.NoError(t, repo.Abort(ctx, admitted))
	summary, err := uc.ReadSummary(ctx, repo, key)
	require.NoError(t, err)
	require.True(t, summary.Registered)
	require.Equal(t, 1, summary.ActiveCount)
	// Act on a fresh empty-only admission after the newly visible root arrived.
	_, err = uc.AdmitDelete(ctx, repo, selection, false, true, true)
	// Assert the writer preserves that root even with stop confirmation.
	require.ErrorIs(t, err, workspace.ErrProjectMembershipChanged)

	// Act and assert normal permanent deletion can still admit the reviewed root.
	retry, err := uc.AdmitDelete(ctx, repo, selection, false, true, false)
	require.NoError(t, err)
	require.Equal(t, []string{"orch-1"}, retry.IDs)
	require.NoError(t, repo.Abort(ctx, retry))
}
