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

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
)

func checkReview(
	t *testing.T,
	ctx context.Context,
	client *operator.ClientWithResponses,
	id, child, dir, config string,
) {
	t.Helper()
	// Arrange a shared checkout with an initially unavailable Git status.
	selected := &operator.GetChangesParams{SessionId: &child}
	missing, err := client.GetChangesWithResponse(ctx, id, selected)
	require.NoError(t, err)
	require.NotNil(t, missing.JSON422, string(missing.Body))
	require.Equal(t, "not_repository", string(missing.JSON422.Code))
	require.Contains(t, missing.JSON422.Error, "git")
	require.Len(t, *missing.JSON422.Workspaces, 2)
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
	require.Equal(t, []string{path}, matches.JSON200.Paths)
	changes, err := client.GetChangesWithResponse(ctx, id, &operator.GetChangesParams{})
	require.NoError(t, err)
	require.NotNil(t, changes.JSON200, string(changes.Body))
	// Assert separate baselines, one shared checkout and no access outside the task.
	status := changes.JSON200
	require.Equal(t, dir, status.Root)
	require.True(t, status.Unborn)
	require.Equal(t, "main", *status.Branch)
	require.Len(t, status.Workspaces, 2)
	require.True(t, status.Workspaces[0].Shared && status.Workspaces[1].Shared)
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
	require.NotNil(t, matches.JSON200.Paths)
	require.Empty(t, matches.JSON200.Paths)
	changes, err = client.GetChangesWithResponse(ctx, id, selected)
	require.NoError(t, err)
	require.True(t, changes.JSON200.Restricted)
	require.Empty(t, changes.JSON200.Files)
}
