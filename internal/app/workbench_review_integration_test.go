//go:build integration

package app

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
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
	// Act by listing the registered writing namespaces and eligible backends.
	settings, err := client.GetWebSettingsWithResponse(ctx, &operator.GetWebSettingsParams{Namespace: nil})
	require.NoError(t, err)
	require.NotNil(t, settings.JSON200, string(settings.Body))
	// Assert chat preferences, writing namespaces, and quota are registered independently and share the live catalog.
	require.Len(t, settings.JSON200.Namespaces, 5)
	require.Equal(t, "chat.suggestion", settings.JSON200.Namespaces[0].Namespace)
	require.Equal(t, "chat.title", settings.JSON200.Namespaces[1].Namespace)
	require.Equal(t, "git.commit", settings.JSON200.Namespaces[2].Namespace)
	require.Equal(t, "git.review", settings.JSON200.Namespaces[3].Namespace)
	require.Equal(t, "quota", settings.JSON200.Namespaces[4].Namespace)
	writers, err := client.GitWritingBackendsWithResponse(ctx)
	require.NoError(t, err)
	require.NotNil(t, writers.JSON200, string(writers.Body))
	require.Equal(
		t,
		[]operator.WebWritingBackend{{Name: "fixture", Available: true, Diagnostic: nil}},
		writers.JSON200.Backends,
	)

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
			// Act with an unrelated root and assert that it cannot authorize a Git action.
			stale, e := client.GitStageWithResponse(ctx, id, operator.GitStageJSONRequestBody{
				WorktreePath: nil,
				Root:         t.TempDir(),
				SessionId:    nil,
				Paths:        nil,
				All:          new(true),
			})
			require.NoError(t, e)
			require.Equal(t, http.StatusConflict, stale.StatusCode(), string(stale.Body))
			require.NotNil(t, stale.JSON409)
			require.Equal(t, operator.WebGitErrorCodeStale, stale.JSON409.Code)
			checkGitCommitHistory(t, ctx, client, id, dir)
		}
	}
}

// checkGitCommitHistory exercises the reviewed index and both historical diff selectors through the running daemon.
func checkGitCommitHistory(t *testing.T, ctx context.Context, client *operator.ClientWithResponses, id, dir string) {
	t.Helper()
	// Arrange a base commit and a changed file in the registered checkout.
	const path = "source.txt"
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		return string(out)
	}
	git("config", "user.name", "Review")
	git("config", "user.email", "test@example.com")
	git("symbolic-ref", "HEAD", "refs/heads/topic")
	file := filepath.Join(dir, path)
	require.NoError(t, os.WriteFile(file, []byte("base\n"), 0o600))
	git("add", path)
	git("commit", "-m", "base")
	git("branch", "comparison")
	require.NoError(t, os.WriteFile(file, []byte("staged\n"), 0o600))
	// Act by staging one file, then make an unstaged edit before reading the index hash.
	stage, err := client.GitStageWithResponse(ctx, id, operator.GitStageJSONRequestBody{
		WorktreePath: nil,
		Root:         dir,
		SessionId:    nil,
		Paths:        new([]string{path}),
		All:          nil,
	})
	require.NoError(t, err)
	require.NotNil(t, stage.JSON200, string(stage.Body))
	require.NoError(t, os.WriteFile(file, []byte("unstaged\n"), 0o600))
	changes, err := client.GetChangesWithResponse(ctx, id, &operator.GetChangesParams{
		Automatic:    nil,
		WorktreePath: nil,
		SessionId:    nil,
		Base:         new("comparison"),
		Commit:       nil,
	})
	// Assert the response includes one change with two active layers and a reviewed index snapshot.
	require.NoError(t, err)
	require.NotNil(t, changes.JSON200, string(changes.Body))
	require.NotNil(t, changes.JSON200.GitState)
	require.NotEmpty(t, changes.JSON200.GitState.IndexHash)
	require.Len(t, changes.JSON200.Files, 1)
	require.Equal(t, "M", changes.JSON200.Files[0].Index.Status)
	require.Equal(t, "M", changes.JSON200.Files[0].Worktree.Status)
	// Act on an empty precondition, then on the reviewed hash.
	cmd := operator.GitCommitJSONRequestBody{
		WorktreePath:      nil,
		Root:              dir,
		SessionId:         nil,
		Message:           "stage only",
		ExpectedBranch:    new("topic"),
		ExpectedIndexHash: "",
		Push:              nil,
		Remote:            nil,
		DestinationBranch: nil,
		SetUpstream:       nil,
	}
	stale, err := client.GitCommitWithResponse(ctx, id, cmd)
	require.NoError(t, err)
	require.NotNil(t, stale.JSON409, string(stale.Body))
	require.Equal(t, operator.WebGitErrorCodeStaleIndex, stale.JSON409.Code)
	require.Equal(t, "base\n", git("show", "HEAD:"+path))
	cmd.ExpectedIndexHash = changes.JSON200.GitState.IndexHash
	committed, err := client.GitCommitWithResponse(ctx, id, cmd)
	// Assert the commit changed HEAD, but did not consume the unstaged edit.
	require.NoError(t, err)
	require.NotNil(t, committed.JSON200, string(committed.Body))
	require.True(t, committed.JSON200.Committed)
	require.Equal(t, "staged\n", git("show", "HEAD:"+path))
	require.Contains(t, git("diff", "--", path), "+unstaged")
	// Act by comparing to the base and selecting the new commit.
	oid := committed.JSON200.CommitOid
	history, err := client.GetChangesWithResponse(ctx, id, &operator.GetChangesParams{
		Automatic:    nil,
		WorktreePath: nil,
		SessionId:    nil,
		Base:         new("comparison"),
		Commit:       &oid,
	})
	// Assert these views supplement rather than replace the local edit.
	require.NoError(t, err)
	require.NotNil(t, history.JSON200, string(history.Body))
	require.Len(t, history.JSON200.Files, 1)
	require.NotNil(t, history.JSON200.Committed)
	require.Equal(t, int32(1), history.JSON200.Committed.CommitCount)
	require.NotNil(t, history.JSON200.RecentCommits)
	require.Equal(t, oid, (*history.JSON200.RecentCommits)[0].Oid)
	require.NotNil(t, history.JSON200.SelectedCommit)
	require.Equal(t, oid, history.JSON200.SelectedCommit.Oid)
	for _, layer := range []operator.WebGitDiffLayer{operator.Committed, operator.Commit} {
		// Act by reading the same file in each historical scope.
		patch, patchErr := client.GetDiffWithResponse(ctx, id, &operator.GetDiffParams{
			WorktreePath: nil,
			Automatic:    nil,
			Root:         dir,
			Path:         path,
			SessionId:    nil,
			Layer:        &layer,
			Base:         new("comparison"),
			Commit:       &oid,
		})
		// Assert historical diffs return one read-only bounded section without masquerading as local layers.
		require.NoError(t, patchErr)
		require.NotNil(t, patch.JSON200, string(patch.Body))
		require.Len(t, patch.JSON200.Sections, 1)
		sec := patch.JSON200.Sections[0]
		require.Equal(t, operator.WebDiffSectionLayer(layer), sec.Section)
		require.Equal(t, operator.WebDiffSectionKindText, sec.Kind)
		require.False(t, sec.Editable)
		require.Nil(t, sec.ContentHash)
		require.NotNil(t, sec.NewContent)
		require.Contains(t, *sec.NewContent, "staged")
		require.NotContains(t, *sec.NewContent, "unstaged")
		require.Empty(t, patch.JSON200.File.Index.Status)
		require.Empty(t, patch.JSON200.File.Worktree.Status)
		require.NotNil(t, patch.JSON200.CommittedLayer)
		require.Equal(t, "M", patch.JSON200.CommittedLayer.Status)
	}
	// Arrange a live sibling with no session or registry entry.
	sibling := filepath.Join(t.TempDir(), "sibling")
	git("worktree", "add", "-b", "sibling", sibling)
	require.NoError(t, os.WriteFile(filepath.Join(sibling, path), []byte("sibling edit\n"), 0o600))
	// Act on navigation and select the returned path.
	roster, err := client.GetTaskCheckoutsWithResponse(ctx, id)
	require.NoError(t, err)
	require.NotNil(t, roster.JSON200, string(roster.Body))
	require.Len(t, roster.JSON200.Workspaces, 2)
	alternate := roster.JSON200.Workspaces[1].WorktreePath
	require.Equal(t, &sibling, alternate)
	local, err := client.GetChangesWithResponse(ctx, id, &operator.GetChangesParams{
		Automatic:    nil,
		Base:         nil,
		Commit:       nil,
		SessionId:    nil,
		WorktreePath: alternate,
	})
	// Assert both status and the editable diff belong to the sibling.
	require.NoError(t, err)
	require.NotNil(t, local.JSON200, string(local.Body))
	require.Equal(t, sibling, local.JSON200.Root)
	diff, err := client.GetDiffWithResponse(ctx, id, &operator.GetDiffParams{
		Automatic:    nil,
		Root:         sibling,
		Path:         path,
		SessionId:    nil,
		Layer:        nil,
		Base:         nil,
		Commit:       nil,
		WorktreePath: alternate,
	})
	require.NoError(t, err)
	require.NotNil(t, diff.JSON200, string(diff.Body))
	require.Len(t, diff.JSON200.Sections, 1)
	hash := diff.JSON200.Sections[0].ContentHash
	require.NotNil(t, hash)
	// Act on the conditional save followed by staging the edited file.
	saved, err := client.SaveTaskDiffFileWithResponse(ctx, id, operator.SaveTaskDiffFileJSONRequestBody{
		Root:         sibling,
		Path:         path,
		Content:      "saved sibling\n",
		ExpectedHash: *hash,
		WorktreePath: alternate,
		SessionId:    nil,
		WorktreeId:   nil,
	})
	require.NoError(t, err)
	require.NotNil(t, saved.JSON200, string(saved.Body))
	staged, err := client.GitStageWithResponse(ctx, id, operator.GitStageJSONRequestBody{
		WorktreePath: alternate,
		SessionId:    nil,
		Root:         sibling,
		Paths:        new([]string{path}),
		All:          nil,
	})
	// Assert the sibling index changed independently of the chat root.
	require.NoError(t, err)
	require.NotNil(t, staged.JSON200, string(staged.Body))
	require.Equal(t, "saved sibling\n", git("-C", sibling, "show", ":"+path))
	require.NotEqual(t, "saved sibling\n", git("show", ":"+path))
	// Arrange a redirected task origin and assert inventory cannot silently switch repositories.
	other := t.TempDir()
	git("-C", other, "init", "-b", "unrelated")
	git(
		"-C",
		other,
		"-c",
		"user.name=Review",
		"-c",
		"user.email=test@example.com",
		"commit",
		"--allow-empty",
		"-m",
		"foreign",
	)
	foreign := filepath.Join(t.TempDir(), "foreign")
	git("-C", other, "worktree", "add", "-b", "foreign", foreign)
	git("config", "extensions.worktreeConfig", "true")
	git("config", "--worktree", "core.worktree", other)
	// Act on a live sibling that belongs only to the redirect destination.
	redirected, err := client.GetChangesWithResponse(ctx, id, &operator.GetChangesParams{
		Automatic:    nil,
		Base:         nil,
		Commit:       nil,
		SessionId:    nil,
		WorktreePath: &foreign,
	})
	// Assert the recorded task cannot authorize another repository.
	require.NoError(t, err)
	require.NotNil(t, redirected.JSON409, string(redirected.Body))
}

func checkReview(
	t *testing.T,
	ctx context.Context,
	client *operator.ClientWithResponses,
	id, child, dir, config string,
) {
	t.Helper()
	// Arrange a shared checkout with an initially unavailable Git status.
	selected := &operator.GetChangesParams{
		Automatic:    nil,
		WorktreePath: nil,
		SessionId:    &child,
		Base:         nil,
		Commit:       nil,
	}
	// Act on the member before Git initialization.
	missing, err := client.GetChangesWithResponse(ctx, id, selected)
	// Assert the selected error is preserved without duplicating the root in navigation.
	require.NoError(t, err)
	require.NotNil(t, missing.JSON422, string(missing.Body))
	require.Equal(t, "not_repository", string(missing.JSON422.Code))
	require.Contains(t, missing.JSON422.Error, "git")
	// Act on navigation without a repository and assert the root remains visible.
	roster, err := client.GetTaskCheckoutsWithResponse(ctx, id)
	require.NoError(t, err)
	require.NotNil(t, roster.JSON200)
	require.Len(t, roster.JSON200.Workspaces, 1)
	require.Nil(t, roster.JSON200.Workspaces[0].IsMain)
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
	roster, err = client.GetTaskCheckoutsWithResponse(ctx, id)
	require.NoError(t, err)
	require.NotNil(t, roster.JSON200)
	require.Len(t, roster.JSON200.Workspaces, 1)
	require.Nil(t, roster.JSON200.Workspaces[0].SessionIds)
	require.Equal(t, new(true), roster.JSON200.Workspaces[0].IsMain)
	require.Len(t, status.Files, 1)
	require.Equal(t, 1, status.Files[0].Index.Lines.Added)
	require.Equal(t, 1, status.Files[0].Worktree.Lines.Removed)
	foreign, err := client.GetChangesWithResponse(ctx, id, &operator.GetChangesParams{
		Automatic:    nil,
		WorktreePath: nil,
		SessionId:    new("sf-999"),
		Base:         nil,
		Commit:       nil,
	})
	require.NoError(t, err)
	require.NotNil(t, foreign.JSON404)
	params := &operator.GetDiffParams{
		WorktreePath: nil,
		Automatic:    nil,
		SessionId:    &child,
		Root:         t.TempDir(),
		Path:         path,
		Layer:        nil,
		Base:         nil,
		Commit:       nil,
	}
	stale, err := client.GetDiffWithResponse(ctx, id, params)
	require.NoError(t, err)
	require.NotNil(t, stale.JSON409)
	params.Root = status.Root
	diff, err := client.GetDiffWithResponse(ctx, id, params)
	require.NoError(t, err)
	require.NotNil(t, diff.JSON200, string(diff.Body))
	require.Len(t, diff.JSON200.Sections, 2)
	require.Equal(t, operator.WebDiffSectionLayerStaged, diff.JSON200.Sections[0].Section)
	require.False(t, diff.JSON200.Sections[0].Editable)
	require.NotNil(t, diff.JSON200.Sections[0].NewContent)
	require.Contains(t, *diff.JSON200.Sections[0].NewContent, "staged")
	require.Equal(t, operator.WebDiffSectionLayerUnstaged, diff.JSON200.Sections[1].Section)
	require.True(t, diff.JSON200.Sections[1].Editable)
	require.NotNil(t, diff.JSON200.Sections[1].NewContent)
	require.Contains(t, *diff.JSON200.Sections[1].NewContent, "edited")
	require.NotNil(t, diff.JSON200.Sections[1].ContentHash)
	// Act by configuring the synthetic reports directory as a provider home on reload, without changing the file.
	data, err := os.ReadFile(config)
	require.NoError(t, err)
	replacement := fmt.Appendf(
		nil,
		"backends:\n  fixture_home: {type: acp, profile: antigravity, env: {GEMINI_CLI_HOME: %q}}\n",
		folder,
	)
	require.NoError(t, os.WriteFile(config, bytes.Replace(data, []byte("backends:\n"), replacement, 1), 0o600))
	reload, err := client.PostReloadWithResponse(ctx)
	require.NoError(t, err)
	require.NotNil(t, reload.JSON200, string(reload.Body))
	// Assert reloading leaves the selected diff, mention and both Git layers visible.
	reloaded, err := client.GetDiffWithResponse(ctx, id, params)
	require.NoError(t, err)
	require.NotNil(t, reloaded.JSON200, string(reloaded.Body))
	require.Equal(t, diff.JSON200.Sections, reloaded.JSON200.Sections)
	found, err := client.GetMentionsWithResponse(ctx, id, query)
	require.NoError(t, err)
	require.NotNil(t, found.JSON200, string(found.Body))
	require.Equal(t, matches.JSON200.Items, found.JSON200.Items)
	changes, err = client.GetChangesWithResponse(ctx, id, selected)
	require.NoError(t, err)
	require.NotNil(t, changes.JSON200, string(changes.Body))
	require.Equal(t, status.Files, changes.JSON200.Files)
}
