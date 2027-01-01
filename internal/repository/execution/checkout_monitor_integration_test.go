//go:build integration

package execution_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/infra/gitworktree"
	"github.com/n-r-w/subfleet/internal/infra/hostfile"
	"github.com/n-r-w/subfleet/internal/infra/projectdir"
	"github.com/n-r-w/subfleet/internal/pkg/projectid"
	"github.com/n-r-w/subfleet/internal/repository/inspection"
	workspacerepo "github.com/n-r-w/subfleet/internal/repository/workspace"
	"github.com/n-r-w/subfleet/internal/usecase/live"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
	ws "github.com/n-r-w/subfleet/internal/usecase/workspace"
)

// newCheckoutMonitor observes fixture directories through the real checkout adapter.
func newCheckoutMonitor(
	repo webmonitor.SessionQueryRepository, source webmonitor.SessionSource,
	launches map[driver.Kind]webmonitor.LaunchReader, grants webmonitor.FileGrantIssuer, home string,
) *webmonitor.Service {
	return webmonitor.New(
		repo,
		source,
		launches,
		grants,
		home,
		mo.None[string](),
		gitworktree.New(hostfile.New(), 0),
		nil, nil, nil, nil,
	)
}

// TestCheckoutNavigation projects zero-chat projects, live branches, and permanently bound removed checkouts.
func TestCheckoutNavigation(t *testing.T) {
	t.Parallel()
	// Arrange a managed task inside a worktree and a separate explicit zero-chat project.
	ctx := t.Context()
	db, writer := openStores(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	linked := filepath.Join(t.TempDir(), "linked")
	git := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = root
		out, gitErr := cmd.CombinedOutput()
		require.NoError(t, gitErr, "%s", out)
	}
	git("init", "-qb", "main")
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", "base", "--allow-empty")
	git("worktree", "add", "-qb", "feature", linked)
	child := filepath.Join(linked, "sub")
	require.NoError(t, os.Mkdir(child, 0o700))
	common := filepath.Join(root, ".git")
	key := projectid.Key(common, root)
	_, err = writer.ExecContext(
		ctx,
		`INSERT INTO projects(key,name,root_path,git_common_dir,explicit,created_at_ms,updated_at_ms)
 VALUES(?1,'Repository',?2,?3,1,1,1)`,
		key,
		root,
		common,
	)
	require.NoError(t, err)
	_, err = writer.ExecContext(
		ctx,
		`INSERT INTO worktrees(id,project_key,path,last_known_branch,ownership,status,created_at_ms,updated_at_ms)
 VALUES('wt',?1,?2,'previous','managed','ready',1,1)`,
		key,
		linked,
	)
	require.NoError(t, err)
	_, err = writer.ExecContext(
		ctx,
		`UPDATE orchestrators SET physical_cwd=?1,git_common_dir=?2,worktree_id='wt' WHERE id='orch-1'`,
		child,
		common,
	)
	require.NoError(t, err)
	_, err = writer.ExecContext(ctx, `INSERT INTO projects(key,name,root_path,explicit,created_at_ms,updated_at_ms)
 VALUES('empty','Empty','/empty',1,1,1);
 INSERT INTO managed_chats(orchestrator_id,configuration) VALUES('orch-1','Review')`)
	require.NoError(t, err)
	branches := workspacerepo.New(db, nil)
	gitAdapter := gitworktree.New(hostfile.New(), 0)
	workspaces := ws.New(
		ws.Options{},
		branches,
		gitAdapter,
		projectdir.New(hostfile.New()),
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
	)
	svc := webmonitor.New(
		inspection.New(db.Reader),
		live.New(),
		nil,
		nil,
		"",
		mo.None[string](),
		gitAdapter,
		branches, nil, nil, nil,
	)
	// Act on the nested task's scoped checkout observation before and after a private Git redirect.
	before, err := svc.CheckoutObservation(ctx, "orch-1", mo.None[string]())
	require.NoError(t, err)
	require.False(t, before.Removed)
	require.True(t, before.BranchExists)
	require.Equal(t, "feature", before.Branch.OrEmpty())
	git("config", "extensions.worktreeConfig", "true")
	git("-C", linked, "config", "--worktree", "core.worktree", t.TempDir())
	redirected, err := svc.CheckoutObservation(ctx, "orch-1", mo.None[string]())
	// Assert the selected nested cwd still belongs to the task, but cannot supply live branch facts.
	require.NoError(t, err)
	require.True(t, redirected.Removed)
	require.False(t, redirected.BranchExists)
	git("-C", linked, "config", "--worktree", "--unset", "core.worktree")

	query := web.TasksQuery{
		Archived:    false,
		ProjectSort: web.ProjectSortName,
		TaskSort:    web.TaskSortCreated,
		ParkedLast:  false,
		StageFilter: web.StageFilter{},
		Project:     mo.None[string](),
		GroupFilter: projectgroup.Filter{},
		Search:      mo.None[string](),
		SearchMode:  web.TaskSearchAll,
		Limit:       10,
		Offset:      0,
	}

	// Act and assert that the registered empty group appears alongside the linked task.
	page, err := svc.ListTasks(ctx, query)
	require.NoError(t, err)
	require.Equal(
		t,
		[]web.TaskGroup{
			{Key: "empty", Count: 0, WaitingCount: 0, OnHoldCount: 0, RemainingTaskIDs: nil},
			{Key: key, Count: 1, WaitingCount: 0, OnHoldCount: 0, RemainingTaskIDs: nil},
		},
		page.Groups,
	)
	require.Equal(t, mo.Some("feature"), page.Tasks[0].Worktree.OrEmpty().Branch)
	query.Search = mo.Some("FEATURE")
	page, err = svc.ListTasks(ctx, query)
	require.NoError(t, err)
	require.Equal(
		t,
		[]web.TaskGroup{{Key: key, Count: 1, WaitingCount: 0, OnHoldCount: 0, RemainingTaskIDs: nil}},
		page.Groups,
	)

	// Act on task detail and assert that the observed HEAD persisted and retains the binding.
	detail := web.TaskQuery{
		ID:   "orch-1",
		Page: web.TimelinePage{},
	}
	selected, err := svc.GetTask(ctx, detail)
	require.NoError(t, err)
	require.Equal(t, mo.Some("wt"), selected.Task.Worktree.OrEmpty().ID)
	persisted, err := branches.GetWorktree(ctx, "wt")
	require.NoError(t, err)
	require.Equal(t, mo.Some("feature"), persisted.LastKnownBranch)

	// Arrange a damaged sibling and verify its broken gitfile does not hide the healthy transcript or sidebar.
	broken := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(broken, ".git"), []byte("gitdir: missing-metadata\n"), 0o600))
	_, err = writer.ExecContext(
		ctx,
		`INSERT INTO worktrees(id,project_key,path,last_known_branch,ownership,status,created_at_ms,updated_at_ms)
 VALUES('wt_broken',?1,?2,'old','external','ready',1,1)`,
		key,
		broken,
	)
	require.NoError(t, err)

	// Act and assert the live sibling remains visible in both projections.
	page, err = svc.ListTasks(ctx, query)
	require.NoError(t, err)
	require.Len(t, page.Tasks, 1)
	selected, err = svc.GetTask(ctx, detail)
	require.NoError(t, err)
	require.False(t, selected.Task.Worktree.OrEmpty().Removed)

	// Arrange external checkout removal without deleting the local branch.
	require.NoError(t, os.Remove(child))
	git("worktree", "remove", linked)
	require.NoError(t, os.MkdirAll(child, 0o700))
	foreign := exec.CommandContext(ctx, "git", "init", "-qb", "replacement", linked)
	out, gitErr := foreign.CombinedOutput()
	require.NoError(t, gitErr, "%s", out)

	// Act on a ready binding at a reused directory and assert it is historical, not rebound.
	selected, err = svc.GetTask(ctx, detail)
	require.NoError(t, err)
	require.True(t, selected.Task.Worktree.OrEmpty().Removed)
	require.Equal(t, mo.Some("feature"), selected.Task.Worktree.OrEmpty().Branch)
	removed, err := workspaces.WorktreeRemovedForTask(ctx, "orch-1")
	require.NoError(t, err)
	require.True(t, removed)
	choices, err := workspaces.ListAllWorktrees(ctx)
	require.NoError(t, err)
	require.Empty(t, choices)
	persisted, err = branches.GetWorktree(ctx, "wt")
	require.NoError(t, err)
	require.Equal(t, mo.Some("feature"), persisted.LastKnownBranch)

	// Arrange durable removal independent of the replacement directory.
	_, err = writer.ExecContext(ctx, "UPDATE worktrees SET status='removed',removed_at_ms=2 WHERE id='wt'")
	require.NoError(t, err)

	// Act and assert historical details retain the original binding and can recover onto the branch.
	selected, err = svc.GetTask(ctx, detail)
	require.NoError(t, err)
	tree := selected.Task.Worktree.OrEmpty()
	require.Equal(t, mo.Some("wt"), tree.ID)
	require.True(t, tree.Removed)
	require.True(t, tree.BranchExists)
	require.False(t, tree.BranchOccupied)
}
