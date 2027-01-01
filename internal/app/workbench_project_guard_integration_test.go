//go:build integration

package app

import (
	"context"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/repository/execution"
	lifecyclerepo "github.com/n-r-w/subfleet/internal/repository/lifecycle"
	runstore "github.com/n-r-w/subfleet/internal/repository/workflow"
	lifecycleuc "github.com/n-r-w/subfleet/internal/usecase/lifecycle"
)

// TestWorkbenchProjectDeleteGuardBlocksLaunchAndProvision verifies writer admission during an open project drain.
func TestWorkbenchProjectDeleteGuardBlocksLaunchAndProvision(t *testing.T) {
	t.Parallel()
	// Arrange an explicit project and admit its deletion, leaving the guard held during the drain phase.
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	_, _, path := managedWorkspace(t)
	cfg, err := LoadConfig(path)
	require.NoError(t, err)
	stateSeed.Copy(t, cfg.StateDir)
	daemon, stop := startConfiguredWebMonitorDaemon(t, ctx, path)
	defer stop()
	endpoint := "http://" + daemon.Addr()
	client, err := operator.NewClientWithResponses(endpoint)
	require.NoError(t, err)
	root, _ := workspaceRepo(t, false)
	added, err := client.AddProjectWithResponse(ctx, operator.WebAddProject{
		Path:        root,
		DisplayName: nil,
		GroupIds:    nil,
	})
	require.NoError(t, err)
	require.NotNil(t, added.JSON201)
	key := added.JSON201.Key
	store := lifecyclerepo.New(daemon.db, execution.New(daemon.db, runstore.New(daemon.db)))
	admitted, err := lifecycleuc.AdmitDelete(ctx, store, lifecycleuc.Selection{
		Task:             "",
		Project:          key,
		RestoringIDs:     mo.None[[]string](),
		Groups:           projectgroup.Filter{},
		ScopeFingerprint: mo.None[string](),
	}, false, false, false)
	require.NoError(t, err)
	options, err := client.GetLaunchOptionsWithResponse(ctx)
	require.NoError(t, err)
	require.NotNil(t, options.JSON200)

	// Act through both launch and provisioning admission while project deletion owns the guard.
	denied, err := client.CreateTaskWithResponse(ctx, operator.WebCreateTask{
		Configuration: "review",
		Cwd:           root,
		PhysicalCwd:   root,
		OperationId:   "guarded-chat",
		Revision:      options.JSON200.Revision,
		Workflow:      nil,
		WorktreeId:    nil,
		Model:         nil,
		Thinking:      nil,
	})
	require.NoError(t, err)
	require.NotNil(t, denied.JSON409, string(denied.Body))
	conflict, err := denied.JSON409.AsWebWorkspaceError()
	require.NoError(t, err)
	require.Equal(t, "project_deleting", conflict.Code)
	provision, err := client.CreateWorktreeWithResponse(ctx, operator.WebCreateWorktree{
		ProjectKey:        new(key),
		OperationId:       "guarded-worktree",
		BaseRef:           "refs/heads/main",
		BranchName:        nil,
		ProjectPath:       nil,
		CheckoutDirectly:  nil,
		RunSetupScript:    nil,
		FetchBeforeCreate: nil,
	})
	require.NoError(t, err)
	require.NotNil(t, provision.JSON409, string(provision.Body))
	require.Equal(t, "project_deleting", provision.JSON409.Code)
	// Assert neither request writes an orphaned checkout or chat.
	var rows int
	require.NoError(
		t,
		daemon.db.Reader.QueryRowContext(ctx, "SELECT (SELECT count(*) FROM orchestrators)+(SELECT count(*) FROM worktrees)").
			Scan(&rows),
	)
	require.Zero(t, rows)

	// Act by aborting deletion, then assert ordinary provisioning can commit under the same project.
	require.NoError(t, store.Abort(ctx, admitted))
	tree := createWorkspaceCheckout(t, ctx, client, endpoint, key, "after-abort")
	require.Equal(t, "after-abort", *tree.Branch)
}
