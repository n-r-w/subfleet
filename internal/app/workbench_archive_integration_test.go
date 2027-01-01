//go:build integration

package app

import (
	"context"
	"net/http"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	executionrepo "github.com/n-r-w/subfleet/internal/repository/execution"
	lifecyclerepo "github.com/n-r-w/subfleet/internal/repository/lifecycle"
	"github.com/n-r-w/subfleet/internal/testutil/upload"
	"github.com/n-r-w/subfleet/internal/usecase/lifecycle"
)

// admitCrashArchive commits the writer phase without yet sending the stop signal.
func admitCrashArchive(t *testing.T, ctx context.Context, daemon *Service, id string) {
	t.Helper()
	repo := lifecyclerepo.New(daemon.db, executionrepo.New(daemon.db, nil))
	admitted, err := lifecycle.AdmitArchive(ctx, repo, lifecycle.Selection{
		Task:             id,
		Project:          "",
		RestoringIDs:     mo.None[[]string](),
		Groups:           projectgroup.Filter{},
		ScopeFingerprint: mo.None[string](),
	}, true)
	require.NoError(t, err)
	require.Equal(t, []string{id}, admitted.IDs)
	require.Len(t, admitted.Members, 1)
}

// checkArchiveCloseError verifies an idle handle's failed close survives actor retirement and a delete retry.
func checkArchiveCloseError(
	t *testing.T, ctx context.Context, client *operator.ClientWithResponses, id string,
	snapshot func() *operator.WebTaskResponse,
) {
	t.Helper()
	// Arrange the project of a ready managed chat whose driver will fail the close.
	project := snapshot().Task.Project.Key

	// Act by archiving the project, then retrying cleanup through DELETE.
	archived, err := client.ArchiveProjectWithResponse(ctx, project, operator.WebArchiveRequest{})
	require.NoError(t, err)
	deleted, err := client.DeleteTaskWithResponse(ctx, id, &operator.DeleteTaskParams{})
	require.NoError(t, err)

	// Assert both operations fail and the chat still exists without send readiness.
	require.Equal(t, http.StatusInternalServerError, archived.StatusCode(), string(archived.Body))
	require.Equal(t, http.StatusInternalServerError, deleted.StatusCode(), string(deleted.Body))
	view := snapshot()
	require.False(t, view.Task.Archived)
	require.Equal(t, "failed", view.Chat.Status)
	require.False(t, view.Chat.CanSend)
	require.False(t, view.Chat.CanOpen)

	// Act by attempting a fresh open despite the unavailable capability.
	opened, err := client.OpenTaskWithResponse(ctx, id, operator.WebIntent{OperationId: "open-after-close-failure"})

	// Assert the command still rejects the unresolved close.
	require.NoError(t, err)
	require.Equal(t, http.StatusConflict, opened.StatusCode(), string(opened.Body))
}

// checkArchiveInterruptError verifies a failed interrupt does not leave a successfully closed handle retained.
func checkArchiveInterruptError(
	t *testing.T, ctx context.Context, client *operator.ClientWithResponses, id string,
	snapshot func() *operator.WebTaskResponse,
) {
	t.Helper()
	// Arrange confirmation for a live turn whose interrupt fails but close succeeds.
	request := operator.WebArchiveRequest{StopActive: new(true)}

	// Act by archiving the chat while it is working.
	archived, err := client.ArchiveTaskWithResponse(ctx, id, request)

	// Assert the error is reported without leaving a working chat or archiving it.
	require.NoError(t, err)
	require.Equal(t, http.StatusInternalServerError, archived.StatusCode(), string(archived.Body))
	view := snapshot()
	require.False(t, view.Task.Archived)
	require.Equal(t, "failed", view.Chat.Status)

	// Act again without stop confirmation; the handle has already been closed.
	retried, err := client.ArchiveTaskWithResponse(ctx, id, operator.WebArchiveRequest{})

	// Assert actorless cleanup can now commit the archive.
	require.NoError(t, err)
	require.NotNil(t, retried.JSON200, string(retried.Body))
	require.Equal(t, []string{id}, retried.JSON200.TaskIds)
	require.True(t, snapshot().Task.Archived)
}

// checkArchive observes stop-and-archive, archive visibility, command guards, and restore over HTTP.
func checkArchive(
	t *testing.T, ctx context.Context, client *operator.ClientWithResponses, id, scenario string,
	snapshot func() *operator.WebTaskResponse,
) {
	t.Helper()
	alive := scenario == "archive-stopped" || scenario == "archive-drain"
	if alive {
		// Arrange pending work that would otherwise advance after a natural finish.
		queued, err := upload.QueueMessage(ctx, t, client, id, operator.WebQueuedMessage{
			Binding:     nil,
			OperationId: "archive-queue",
			Text:        "Keep this queued",
		})
		require.NoError(t, err)
		require.NotNil(t, queued.JSON202, string(queued.Body))
		// Act without stop confirmation.
		conflict, err := client.ArchiveTaskWithResponse(ctx, id, operator.WebArchiveRequest{})
		// Assert the live conflict does not archive or stop the running chat.
		require.NoError(t, err)
		require.NotNil(t, conflict.JSON409, string(conflict.Body))
		require.Equal(t, 1, conflict.JSON409.RunningChats)
		require.False(t, snapshot().Task.Archived)
	}
	// Act by archiving the chat with confirmation only when active work exists.
	var changed *operator.WebTaskLifecycleResult
	if scenario == "archive-idle" {
		project := snapshot().Task.Project.Key
		archived, err := client.ArchiveProjectWithResponse(ctx, project, operator.WebArchiveRequest{})
		require.NoError(t, err)
		require.NotNil(t, archived.JSON200, string(archived.Body))
		changed = archived.JSON200
	} else {
		archived, err := client.ArchiveTaskWithResponse(ctx, id, operator.WebArchiveRequest{StopActive: &alive})
		require.NoError(t, err)
		require.NotNil(t, archived.JSON200, string(archived.Body))
		changed = archived.JSON200
	}
	// Assert the result is committed and the turn's real disposition is preserved.
	require.Equal(t, []string{id}, changed.TaskIds)
	require.True(t, changed.Archived)
	view := snapshot()
	require.True(t, view.Task.Archived)
	require.NotNil(t, view.Task.ArchivedAt)
	want := operator.WebSessionOutcomeCompleted
	if scenario == "archive-stopped" || scenario == "archive-restart" {
		want = operator.WebSessionOutcomeStopped
	}
	require.Equal(t, &want, view.Chat.Outcome)
	if alive {
		require.True(t, view.Chat.Controls.Paused)
		require.Len(t, view.Chat.Controls.Queue, 1)
	}

	// Act through active browsing and the archived chat's stop preview and command routes.
	active, err := client.GetTasksWithResponse(ctx, &operator.GetTasksParams{})
	require.NoError(t, err)
	preview, err := client.GetStopScopeWithResponse(ctx, id, &operator.GetStopScopeParams{})
	require.NoError(t, err)
	open, err := client.OpenTaskWithResponse(ctx, id, operator.WebIntent{OperationId: "archived-open"})
	// Assert active browsing hides the task and archived writes and previews are rejected.
	require.NoError(t, err)
	require.Empty(t, active.JSON200.Tasks)
	require.EqualValues(t, 1, active.JSON200.ArchivedCount)
	require.NotNil(t, preview.JSON409)
	require.NotNil(t, open.JSON409)

	// Act by restoring the task or undoing the exact project archive batch.
	if scenario == "archive-idle" {
		project := view.Task.Project.Key
		summary, err := client.GetProjectSummaryWithResponse(ctx, project)
		require.NoError(t, err)
		require.NotNil(t, summary.JSON200, string(summary.Body))
		require.Equal(t, 1, summary.JSON200.ArchivedCount)
		require.Zero(t, summary.JSON200.ActiveCount)
		restored, err := client.RestoreProjectWithResponse(
			ctx,
			project,
			operator.WebProjectRestoreRequest{TaskIds: &changed.TaskIds},
		)
		require.NoError(t, err)
		require.NotNil(t, restored.JSON200, string(restored.Body))
		require.Equal(t, []string{id}, restored.JSON200.TaskIds)
	} else {
		restored, err := client.RestoreTaskWithResponse(ctx, id)
		require.NoError(t, err)
		require.NotNil(t, restored.JSON200, string(restored.Body))
		require.Equal(t, []string{id}, restored.JSON200.TaskIds)
	}
	// Assert only the archive marker changes; history and settled outcome remain addressable.
	view = snapshot()
	require.False(t, view.Task.Archived)
	require.Nil(t, view.Task.ArchivedAt)
	require.Equal(t, &want, view.Chat.Outcome)
}
