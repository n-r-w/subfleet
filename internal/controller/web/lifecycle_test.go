//go:build !integration

package web

import (
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// TestDeleteTaskRoute passes stop confirmation through the query and returns committed IDs.
func TestDeleteTaskRoute(t *testing.T) {
	t.Parallel()
	// Arrange a task deletion confirmed by the operator.
	lifecycle := NewMockLifecycleUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, nil, lifecycle, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	lifecycle.EXPECT().DeleteTask(gomock.Any(), "orch-1", true).Return([]string{"orch-1"}, nil)
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodDelete,
		"/api/v1/web/tasks/orch-1?stop_active=true",
		nil,
	)

	// Act through the generated route.
	result := httptest.NewRecorder()
	svc.ServeHTTP(result, req)

	// Assert the committed IDs are exposed on the wire.
	require.Equal(t, http.StatusOK, result.Code)
	var response webapi.WebTaskDeleteResult
	require.NoError(t, json.Unmarshal(result.Body.Bytes(), &response))
	require.Equal(t, []string{"orch-1"}, response.DeletedIds)
}

// TestDeleteBatchRoutes checks project query forwarding and the empty archive response.
func TestDeleteBatchRoutes(t *testing.T) {
	t.Parallel()
	// Arrange both project scopes and an archive which has already been emptied.
	lifecycle := NewMockLifecycleUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, nil, lifecycle, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	lifecycle.EXPECT().DeleteProject(gomock.Any(), "demo", false, false, false).Return(ProjectDeletion{
		TaskIDs: []string{"active", "archived"},
		Deleted: true,
	}, nil)
	lifecycle.EXPECT().DeleteProject(gomock.Any(), "demo", true, true, false).Return(ProjectDeletion{
		TaskIDs: []string{"archived"},
		Deleted: false,
	}, nil)
	lifecycle.EXPECT().EmptyArchive(gomock.Any(), projectgroup.Filter{}, mo.None[string]()).Return(nil, nil)

	for _, tc := range []struct {
		path    string
		ids     []string
		deleted *bool
	}{
		{path: "/api/v1/web/projects/demo", ids: []string{"active", "archived"}, deleted: new(true)},
		{path: "/api/v1/web/projects/demo?scope=archived&stop_active=true", ids: []string{"archived"}, deleted: nil},
		{path: "/api/v1/web/archive", ids: []string{}, deleted: nil},
	} {
		// Act through the generated DELETE routes.
		req := httptest.NewRequestWithContext(t.Context(), http.MethodDelete, tc.path, nil)
		result := httptest.NewRecorder()
		svc.ServeHTTP(result, req)

		// Assert the committed IDs, including an explicit empty array for a successful no-op.
		require.Equal(t, http.StatusOK, result.Code)
		var response webapi.WebTaskDeleteResult
		require.NoError(t, json.Unmarshal(result.Body.Bytes(), &response))
		require.Equal(t, tc.ids, response.DeletedIds)
		require.Equal(t, tc.deleted, response.ProjectDeleted)
	}
}

// TestDeleteProjectWorkspaceConflict preserves registry guards and checkout counts on the delete route.
func TestDeleteProjectWorkspaceConflict(t *testing.T) {
	t.Parallel()
	// Arrange distinct checkout-count and ongoing-deletion conflicts.
	lifecycle := NewMockLifecycleUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, nil, lifecycle, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	lifecycle.EXPECT().DeleteProject(gomock.Any(), "worktrees", false, false, false).
		Return(ProjectDeletion{}, workspace.ProjectHasManagedWorktreesError{ManagedWorktreesCount: 2})
	lifecycle.EXPECT().DeleteProject(gomock.Any(), "deleting", false, false, false).
		Return(ProjectDeletion{}, workspace.ErrProjectDeleting)

	lifecycle.EXPECT().DeleteProject(gomock.Any(), "membership", false, false, true).
		Return(ProjectDeletion{}, workspace.ErrProjectMembershipChanged)

	// Act and assert the blocking worktree count is exposed separately from ordinary active work.
	got := workspaceHTTP(t, svc, http.MethodDelete, "/api/v1/web/projects/worktrees", "")
	require.Equal(t, 409, got.Code)
	var payload webapi.WebWorkspaceError
	require.NoError(t, json.Unmarshal(got.Body.Bytes(), &payload))
	require.Equal(t, "managed_worktrees_remaining", payload.Code)
	require.Equal(t, new(int32(2)), payload.ManagedWorktreesCount)

	// Act and assert an ongoing deletion uses its own error code.
	got = workspaceHTTP(t, svc, http.MethodDelete, "/api/v1/web/projects/deleting", "")
	require.Equal(t, 409, got.Code)
	require.Contains(t, got.Body.String(), `"code":"project_deleting"`)

	// Act and assert the empty-only confirmation forwards the guard and returns a membership conflict.
	got = workspaceHTTP(t, svc, http.MethodDelete, "/api/v1/web/projects/membership?scope=all&require_empty=true", "")
	require.Equal(t, http.StatusConflict, got.Code)
	require.NoError(t, json.Unmarshal(got.Body.Bytes(), &payload))
	require.Equal(t, "project_membership_changed", payload.Code)
}

// TestDeleteTaskActiveConflict exposes live counts instead of silently stopping work.
func TestDeleteTaskActiveConflict(t *testing.T) {
	t.Parallel()
	// Arrange a task that became active before the unconfirmed request.
	lifecycle := NewMockLifecycleUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, nil, lifecycle, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	lifecycle.EXPECT().DeleteTask(gomock.Any(), "orch-1", false).Return(nil, ActiveWorkConflictError{
		RunningChats:           0,
		ActiveSubagents:        2,
		ExternalActiveSessions: 1,
	})

	// Act without stop confirmation.
	req := httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/api/v1/web/tasks/orch-1", nil)
	result := httptest.NewRecorder()
	svc.ServeHTTP(result, req)

	// Assert a structured conflict reports live work for the confirmation dialog.
	require.Equal(t, http.StatusConflict, result.Code)
	var conflict webapi.WebActiveWorkConflict
	require.NoError(t, json.Unmarshal(result.Body.Bytes(), &conflict))
	require.Equal(t, 2, conflict.ActiveSubagents)
	require.Equal(t, 1, conflict.ExternalActiveSessions)
}

// TestArchiveTaskActiveConflict sends the current counts through the generated Web route.
func TestArchiveTaskActiveConflict(t *testing.T) {
	t.Parallel()
	// Arrange an idle-looking task that started work before the request arrived.
	lifecycle := NewMockLifecycleUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, nil, lifecycle, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/api/v1/web/tasks/orch-1/archive",
		strings.NewReader("{}"),
	)
	req.Header.Set("Content-Type", "application/json")
	lifecycle.EXPECT().ArchiveTask(gomock.Any(), "orch-1", false).Return(nil, ActiveWorkConflictError{
		RunningChats:           1,
		ActiveSubagents:        2,
		ExternalActiveSessions: 1,
	})
	// Act
	result := httptest.NewRecorder()
	svc.ServeHTTP(result, req)
	// Assert
	require.Equal(t, http.StatusConflict, result.Code)
	var conflict webapi.WebActiveWorkConflict
	require.NoError(t, json.Unmarshal(result.Body.Bytes(), &conflict))
	require.Equal(t, 1, conflict.RunningChats)
	require.Equal(t, 2, conflict.ActiveSubagents)
	require.Equal(t, 1, conflict.ExternalActiveSessions)
}

// TestEmptyArchiveGroupScoping validates group/fingerprint pairing and maps scope drift to HTTP 409.
func TestEmptyArchiveGroupScoping(t *testing.T) {
	t.Parallel()
	// Arrange a lifecycle mock expecting valid and conflicted scoped and global fingerprinted deletes.
	lifecycle := NewMockLifecycleUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, nil, lifecycle, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	filter := projectgroup.Filter{
		GroupIDs:         []string{"grp_a"},
		IncludeUngrouped: true,
	}
	lifecycle.EXPECT().EmptyArchive(gomock.Any(), filter, mo.Some("fp-ok")).Return([]string{"task-1"}, nil)
	lifecycle.EXPECT().EmptyArchive(gomock.Any(), filter, mo.Some("fp-stale")).Return(nil, ErrArchiveScopeChanged)
	lifecycle.EXPECT().
		EmptyArchive(gomock.Any(), projectgroup.Filter{}, mo.Some("fp-global-ok")).
		Return([]string{"task-2"}, nil)
	lifecycle.EXPECT().
		EmptyArchive(gomock.Any(), projectgroup.Filter{}, mo.Some("fp-global-stale")).
		Return(nil, ErrArchiveScopeChanged)

	// Act through invalid query combinations, valid deletions, and stale fingerprint conflicts.
	for _, invalid := range []string{
		"/api/v1/web/archive?group=%20",
		"/api/v1/web/archive?group=grp_a",
		"/api/v1/web/archive?group=grp_a&scope_fingerprint=%20",
		"/api/v1/web/archive?scope_fingerprint=%20",
		"/api/v1/web/archive?scope_fingerprint=",
	} {
		rec := workspaceHTTP(t, svc, http.MethodDelete, invalid, "")
		require.Equal(t, http.StatusBadRequest, rec.Code, invalid)
	}
	okRec := workspaceHTTP(
		t,
		svc,
		http.MethodDelete,
		"/api/v1/web/archive?group=ungrouped&group=grp_a&scope_fingerprint=fp-ok",
		"",
	)
	conflictRec := workspaceHTTP(
		t,
		svc,
		http.MethodDelete,
		"/api/v1/web/archive?group=ungrouped&group=grp_a&scope_fingerprint=fp-stale",
		"",
	)
	globalOKRec := workspaceHTTP(t, svc, http.MethodDelete, "/api/v1/web/archive?scope_fingerprint=fp-global-ok", "")
	globalConflictRec := workspaceHTTP(
		t,
		svc,
		http.MethodDelete,
		"/api/v1/web/archive?scope_fingerprint=fp-global-stale",
		"",
	)

	// Assert valid deletions return committed IDs and scope drift returns 409 conflict in both modes.
	require.Equal(t, http.StatusOK, okRec.Code)
	var deleted webapi.WebTaskDeleteResult
	require.NoError(t, json.Unmarshal(okRec.Body.Bytes(), &deleted))
	require.Equal(t, []string{"task-1"}, deleted.DeletedIds)
	require.Equal(t, http.StatusConflict, conflictRec.Code)
	var conflict webapi.WebCommandError
	require.NoError(t, json.Unmarshal(conflictRec.Body.Bytes(), &conflict))
	require.NotEmpty(t, conflict.Error)

	require.Equal(t, http.StatusOK, globalOKRec.Code)
	var globalDeleted webapi.WebTaskDeleteResult
	require.NoError(t, json.Unmarshal(globalOKRec.Body.Bytes(), &globalDeleted))
	require.Equal(t, []string{"task-2"}, globalDeleted.DeletedIds)
	require.Equal(t, http.StatusConflict, globalConflictRec.Code)
}
