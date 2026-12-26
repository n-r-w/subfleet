//go:build integration

package app

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/infra/mcpwire"
)

// TestReviewRejectedFirstStart checks task visibility and checkout authority before any reservation.
func TestReviewRejectedFirstStart(t *testing.T) {
	t.Parallel()
	// Arrange an external caller and a real Git checkout. Only a different role is configured.
	ctx := t.Context()
	dir := t.TempDir()
	require.NoError(t, exec.CommandContext(ctx, "git", "init", dir).Run())
	yaml := fmt.Sprintf(`server: {port: 0, state_dir: state}
backends: {fixture: {type: pi, bin: %q}}
agents: {worker: {backend: fixture, description: Test worker}}
`, writeFakePiCLI(t, t.TempDir()))
	daemon, stop := startWebMonitorDaemon(t, ctx, yaml)
	defer stop()
	base := "http://" + daemon.Addr()
	client, err := operator.NewClientWithResponses(base)
	require.NoError(t, err)
	session := connectTestMCP(t, ctx, base+mcpwire.Path)
	defer func() { _ = session.Close() }()
	for i, cwd := range []string{dir, ""} {
		// Act on a bare registration, with and without a recorded checkout.
		owner := callMCPTool(t, ctx, session, "init", map[string]any{"cwd": cwd})
		id := fmt.Sprintf("orch-%d", i+1)
		bare, e := client.GetChangesWithResponse(ctx, id, &operator.GetChangesParams{})
		// Assert registration alone does not permit review.
		require.NoError(t, e)
		require.NotNil(t, bare.JSON404, string(bare.Body))
		require.Equal(t, operator.WebReviewErrorCodeUnknownTask, bare.JSON404.Code)

		// Act through MCP with a first Start rejected during launch selection.
		//nolint:exhaustruct_v5 // Leave optional SDK request metadata at its defaults.
		result, e := session.CallTool(ctx, &mcp.CallToolParams{Name: "subagent_start", Arguments: map[string]any{
			"orchestrator_token": owner["orchestrator_token"], "subagent": "missing", "cwd": dir,
			"prompt": "review", "description": "Check checkout",
		}})
		// Assert list and detail expose exactly the action, without a session.
		require.NoError(t, e)
		require.True(t, result.IsError)
		page, e := client.GetTasksWithResponse(ctx, &operator.GetTasksParams{})
		require.NoError(t, e)
		require.NotNil(t, page.JSON200, string(page.Body))
		require.Len(t, page.JSON200.Tasks, i+1)
		require.Equal(t, id, page.JSON200.Tasks[0].Task.Id)
		require.Equal(t, page.JSON200.Tasks[0].Task.Project.Key, page.JSON200.Tasks[0].GroupKey)
		detail, e := client.GetTaskWithResponse(ctx, id, &operator.GetTaskParams{})
		require.NoError(t, e)
		require.NotNil(t, detail.JSON200, string(detail.Body))
		require.Empty(t, detail.JSON200.Sessions)
		require.Len(t, detail.JSON200.Timeline, 1)
		require.NotNil(t, detail.JSON200.Timeline[0].Action)
		require.NotNil(t, detail.JSON200.Timeline[0].Action.Diagnostic)

		// Act on the same task's Changes tab.
		changes, e := client.GetChangesWithResponse(ctx, id, &operator.GetChangesParams{})
		// Assert the Start argument cannot stand in for the registered directory.
		require.NoError(t, e)
		if cwd == "" {
			require.NotNil(t, changes.JSON422, string(changes.Body))
			require.Equal(t, operator.WebReviewErrorCodeUnknownDirectory, changes.JSON422.Code)
		} else {
			require.NotNil(t, changes.JSON200, string(changes.Body))
			require.Equal(t, dir, changes.JSON200.Root)
		}
	}
}

func checkReview(
	t *testing.T,
	ctx context.Context,
	client *operator.ClientWithResponses,
	id, child, dir, config string,
) {
	t.Helper()
	// Arrange a shared checkout with an initially unavailable Git status.
	selected := &operator.GetChangesParams{SessionId: &child}
	// Act on the member before Git initialization.
	missing, err := client.GetChangesWithResponse(ctx, id, selected)
	// Assert the selected error is preserved without duplicating the root in navigation.
	require.NoError(t, err)
	require.NotNil(t, missing.JSON422, string(missing.Body))
	require.Equal(t, "not_repository", string(missing.JSON422.Code))
	require.Contains(t, missing.JSON422.Error, "git")
	require.Len(t, *missing.JSON422.Workspaces, 1)
	require.Nil(t, (*missing.JSON422.Workspaces)[0].SessionId)
	// Arrange staged and unstaged changes in the shared checkout.
	git := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = dir
		out, e := cmd.CombinedOutput()
		require.NoError(t, e, "%s", out)
	}
	git("init", "-b", "main")
	const path = "reports/check.txt"
	folder := filepath.Join(dir, "reports")
	require.NoError(t, os.Mkdir(folder, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("/*\n!/reports/\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, path), []byte("staged\n"), 0o600))
	git("add", path)
	require.NoError(t, os.WriteFile(filepath.Join(dir, path), []byte("edited\n"), 0o600))
	// Act through the task and its member. The checkout is a precondition, not a path grant.
	query := &operator.GetMentionsParams{
		SessionId: &child,
		Q:         new("check"),
	}
	matches, err := client.GetMentionsWithResponse(ctx, id, query)
	require.NoError(t, err)
	require.NotNil(t, matches.JSON200)
	require.Equal(t, dir, matches.JSON200.BasePath)
	require.Len(t, matches.JSON200.Items, 1)
	require.Equal(t, filepath.Join(dir, path), matches.JSON200.Items[0].AbsPath)
	changes, err := client.GetChangesWithResponse(ctx, id, &operator.GetChangesParams{})
	require.NoError(t, err)
	require.NotNil(t, changes.JSON200, string(changes.Body))
	// Assert separate baselines and no duplicate navigation row for the member in the root checkout.
	status := changes.JSON200
	require.Equal(t, dir, status.Root)
	require.True(t, status.Unborn)
	require.Equal(t, "main", *status.Branch)
	require.Len(t, status.Workspaces, 1)
	require.Nil(t, status.Workspaces[0].SessionId)
	require.Len(t, status.Files, 1)
	require.Equal(t, 1, status.Files[0].Index.Lines.Added)
	require.Equal(t, 1, status.Files[0].Worktree.Lines.Removed)
	foreign, err := client.GetChangesWithResponse(ctx, id, &operator.GetChangesParams{SessionId: new("sf-999")})
	require.NoError(t, err)
	require.NotNil(t, foreign.JSON404)
	params := &operator.GetDiffParams{
		SessionId: &child,
		Root:      t.TempDir(),
		Path:      path,
	}
	stale, err := client.GetDiffWithResponse(ctx, id, params)
	require.NoError(t, err)
	require.NotNil(t, stale.JSON409)
	params.Root = status.Root
	diff, err := client.GetDiffWithResponse(ctx, id, params)
	require.NoError(t, err)
	require.NotNil(t, diff.JSON200, string(diff.Body))
	require.Contains(t, diff.JSON200.Index, "+staged")
	require.Contains(t, diff.JSON200.Worktree, "+edited")
	// Act by protecting the synthetic reports directory on reload, without changing the file.
	data, err := os.ReadFile(config)
	require.NoError(t, err)
	replacement := fmt.Appendf(
		nil,
		"backends:\n  protected: {type: tmux, profile: antigravity, data_dir: %q}\n",
		folder,
	)
	require.NoError(t, os.WriteFile(config, bytes.Replace(data, []byte("backends:\n"), replacement, 1), 0o600))
	reload, err := client.PostReloadWithResponse(ctx)
	require.NoError(t, err)
	require.NotNil(t, reload.JSON200, string(reload.Body))
	// Assert all three reads honor the new policy, even for the previously selected path.
	denied, err := client.GetDiffWithResponse(ctx, id, params)
	require.NoError(t, err)
	require.NotNil(t, denied.JSON403, string(denied.Body))
	require.NotContains(t, string(denied.Body), "edited")
	matches, err = client.GetMentionsWithResponse(ctx, id, query)
	require.NoError(t, err)
	require.NotNil(t, matches.JSON200.Items)
	require.Empty(t, matches.JSON200.Items)
	changes, err = client.GetChangesWithResponse(ctx, id, selected)
	require.NoError(t, err)
	require.True(t, changes.JSON200.Restricted)
	require.Empty(t, changes.JSON200.Files)
}
