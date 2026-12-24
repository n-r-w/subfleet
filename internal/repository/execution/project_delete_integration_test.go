//go:build integration

package execution_test

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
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
		Task:         "",
		Project:      "project",
		RestoringIDs: mo.None[[]string](),
	}

	// Act and assert that zero tasks do not hide the registered project's active worktree.
	summary, err := repo.ProjectSummary(ctx, selection.Project)
	require.NoError(t, err)
	require.True(t, summary.Registered)
	require.Equal(t, 1, summary.ManagedWorktreesCount)
	_, err = repo.AdmitDelete(ctx, selection, false, false)
	var conflict workspace.ProjectHasManagedWorktreesError
	require.ErrorAs(t, err, &conflict)
	require.Equal(t, 1, conflict.ManagedWorktreesCount)

	// Arrange a project whose worktree has now been removed.
	_, err = writer.ExecContext(ctx, "UPDATE worktrees SET status='removed',removed_at_ms=1 WHERE id='wt'")
	require.NoError(t, err)

	// Act and assert a second admission cannot acquire the same guard until Abort releases it.
	admitted, err := repo.AdmitDelete(ctx, selection, false, false)
	require.NoError(t, err)
	require.Empty(t, admitted.IDs)
	_, err = repo.AdmitDelete(ctx, selection, false, false)
	require.ErrorIs(t, err, workspace.ErrProjectDeleting)
	launch := store.New(db, nil)
	reservation := execuc.Reservation{
		Configuration: "Review",
		GitError:      "",
		Settings:      execuc.ManagedSettings{},
		Run:           mo.None[workflow.Run](),
		Origin: delegation.Origin{
			Initiator:    config.Orchestrator,
			CWD:          "/main",
			PhysicalCWD:  "/main",
			GitCommonDir: mo.None[string](),
		},
		Project: workspace.Project{
			Key:          selection.Project,
			Name:         "Project",
			RootPath:     "/main",
			GitCommonDir: mo.None[string](),
			Explicit:     true,
			SetupScript:  mo.None[string](),
			CreatedAtMs:  0,
			UpdatedAtMs:  0,
		},
		WorktreeID: mo.None[string](),
	}
	_, _, err = launch.ReserveChat(ctx, chat.Intent{
		ID:     "create",
		Kind:   chat.Create,
		Target: "",
		Digest: "launch",
	}, reservation, "new-verifier")
	require.ErrorIs(t, err, workspace.ErrProjectDeleting)
	require.NoError(t, repo.Abort(ctx, admitted))

	// Act on a fresh admission and assert the committed registry removal without any deleted tasks.
	admitted, err = repo.AdmitDelete(ctx, selection, false, false)
	require.NoError(t, err)
	deleted, err := repo.FinalizeDelete(ctx, admitted, false)
	require.NoError(t, err)
	require.Empty(t, deleted.TaskIDs)
	require.Equal(t, selection.Project, deleted.ProjectDeleted.OrEmpty())
	_, err = repo.ProjectSummary(ctx, selection.Project)
	require.ErrorIs(t, err, uc.ErrUnknownProject)
}
