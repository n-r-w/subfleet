//go:build integration

package app

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
)

// checkBrowserParity verifies host browsing and grant admission on each real listener.
func checkBrowserParity(t *testing.T, endpoint viewerEndpoint, cwd, protected string) {
	t.Helper()
	// Arrange an Operator client using the same listener Host header as transcript reads.
	client, err := operator.NewClientWithResponses(
		endpoint.base,
		operator.WithHTTPClient(endpoint.client),
		operator.WithRequestEditorFn(
			func(_ context.Context, req *http.Request) error { req.Host = endpoint.host; return nil },
		),
	)
	require.NoError(t, err)
	ctx := t.Context()
	tasks, err := client.GetTasksWithResponse(ctx, &operator.GetTasksParams{})
	require.NoError(t, err)
	require.NotNil(t, tasks.JSON200, string(tasks.Body))
	require.Len(t, tasks.JSON200.Tasks, 1)
	id := tasks.JSON200.Tasks[0].Task.Id

	// Act on the host folder and existing directory picker before opening a file.
	host, err := client.ListHostEntriesWithResponse(ctx, &operator.ListHostEntriesParams{
		Path:       &cwd,
		ShowHidden: nil,
		DirsOnly:   nil,
		Prefix:     new("folder"),
	})
	require.NoError(t, err)
	require.NotNil(t, host.JSON200, string(host.Body))
	picker, err := client.ListDirectoriesWithResponse(ctx, &operator.ListDirectoriesParams{
		Path:          &cwd,
		ShowHidden:    nil,
		CheckProjects: nil,
	})
	require.NoError(t, err)
	// Assert the protected folder alias is omitted and the protected .git target is not a marker.
	require.Len(t, host.JSON200.Entries, 1)
	require.Equal(t, "folder", host.JSON200.Entries[0].Name)
	require.NotNil(t, picker.JSON200, string(picker.Body))
	require.Len(t, picker.JSON200.Entries, 1)
	require.Equal(t, "folder", picker.JSON200.Entries[0].Name)
	require.False(t, picker.JSON200.Entries[0].IsGit)

	// Act on a normal host file with no registered Project origin for this task.
	opened, err := client.OpenWebFileWithResponse(ctx, operator.WebOpenFileRequest{
		SessionId:    nil,
		WorktreePath: nil,
		TaskId:       &id,
		ProjectKey:   nil,
		WorktreeId:   nil,
		Scope:        operator.WebOpenFileScopeHost,
		Path:         filepath.Join(cwd, "source.go"),
	})
	// Assert the new grant uses the usual task attribution.
	require.NoError(t, err)
	require.NotNil(t, opened.JSON200, string(opened.Body))
	require.Equal(t, id, opened.JSON200.Origin.Id)
	require.Equal(t, operator.WebFileOriginTask, opened.JSON200.Origin.Kind)
	// Act on the content endpoint with the issued token.
	_, body := viewerRequest(t, endpoint, http.MethodGet, viewerAPI+opened.JSON200.Token+"/content", nil, http.StatusOK)
	// Assert the token authorizes reading the selected file.
	require.Contains(t, string(body), "package main")

	// Act on a deliberately absent child to distinguish policy refusal from probing a missing target.
	denied, err := client.ListHostEntriesWithResponse(ctx, &operator.ListHostEntriesParams{
		Path:       new(filepath.Join(protected, "absent")),
		ShowHidden: nil,
		DirsOnly:   nil,
		Prefix:     nil,
	})
	// Assert the path is protected rather than missing.
	require.NoError(t, err)
	require.NotNil(t, denied.JSON403, string(denied.Body))
	require.Equal(t, operator.WebFileBrowserErrorProtectedPath, denied.JSON403.Code)
	for _, path := range []string{filepath.Join(cwd, "alias.txt"), filepath.Join(cwd, "protected-folder", "absent")} {
		// Act on protected aliases before requesting a host grant.
		blocked, err := client.OpenWebFileWithResponse(ctx, operator.WebOpenFileRequest{
			SessionId:    nil,
			WorktreePath: nil,
			TaskId:       &id,
			ProjectKey:   nil,
			WorktreeId:   nil,
			Scope:        operator.WebOpenFileScopeHost,
			Path:         path,
		})
		// Assert policy results cannot distinguish direct, aliased or missing protected targets.
		require.NoError(t, err)
		require.NotNil(t, blocked.JSON403, string(blocked.Body))
		require.Equal(t, operator.WebFileErrorProtectedPath, blocked.JSON403.Code)
	}
}

// checkMemberFiles verifies member-relative reads and ownership on the real Operator listener.
func checkMemberFiles(t *testing.T, client *operator.ClientWithResponses, member, sub string) {
	t.Helper()
	ctx := t.Context()
	params := &operator.GetTaskFileTreeParams{
		Path:           nil,
		SessionId:      &member,
		WorktreePath:   nil,
		IncludeIgnored: nil,
		MembershipOnly: nil,
	}
	tree, err := client.GetTaskFileTreeWithResponse(ctx, "member-task", params)
	require.NoError(t, err)
	require.NotNil(t, tree.JSON200, string(tree.Body))
	require.Equal(t, sub, tree.JSON200.RootPath)
	foreign, err := client.GetTaskFileTreeWithResponse(ctx, "different-task", params)
	require.NoError(t, err)
	require.NotNil(t, foreign.JSON404, string(foreign.Body))
	require.Equal(t, operator.WebFileBrowserErrorUnknownSession, foreign.JSON404.Code)
	req := operator.WebOpenFileRequest{
		TaskId:       new("member-task"),
		SessionId:    &member,
		WorktreePath: nil,
		WorktreeId:   nil,
		ProjectKey:   nil,
		Scope:        operator.WebOpenFileScopeProject,
		Path:         "note.txt",
	}
	opened, err := client.OpenWebFileWithResponse(ctx, req)
	require.NoError(t, err)
	require.NotNil(t, opened.JSON200, string(opened.Body))
	require.Equal(t, filepath.Join(sub, "note.txt"), opened.JSON200.Path)
	req.TaskId = new("different-task")
	denied, err := client.OpenWebFileWithResponse(ctx, req)
	require.NoError(t, err)
	require.NotNil(t, denied.JSON404, string(denied.Body))
	require.Equal(t, operator.WebFileErrorUnknownSession, denied.JSON404.Code)
}
