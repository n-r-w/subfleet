//go:build !integration

package web

import (
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// worktreeExample is a ready managed checkout with an observed live branch.
func worktreeExample() WorktreeView {
	registered := workspace.Worktree{
		ID:                "wt_demo",
		ProjectKey:        "p_demo",
		Path:              "/host/worktrees/demo",
		Ownership:         workspace.OwnershipManaged,
		BaseRef:           mo.Some("refs/heads/main"),
		LastKnownBranch:   mo.Some("before-rename"),
		Status:            workspace.WorktreeStatusReady,
		CreatedBranch:     mo.None[string](),
		CreatedBranchOID:  mo.None[string](),
		CleanupDiagnostic: mo.None[string](),
		CreatedAtMs:       10,
		UpdatedAtMs:       11,
		RemovedAtMs:       mo.None[int64](),
	}
	return WorktreeView{
		Worktree: registered,
		Checkout: workspace.CheckoutInfo{
			Root:          "/host/worktrees/demo",
			GitCommonDir:  mo.Some("/host/demo/.git"),
			Branch:        mo.Some("after-rename"),
			HeadOID:       mo.None[string](),
			IsLinked:      true,
			Detached:      false,
			Bare:          false,
			MissingOnDisk: false,
		},
		GitStatus: mo.Some(workspace.WorktreeGitStatus{
			Branch:                      mo.Some("after-rename"),
			Detached:                    false,
			HeadOID:                     mo.Some("oid"),
			ModifiedCount:               0,
			UntrackedCount:              0,
			DirtySubmodules:             false,
			IgnoredPresent:              true,
			UnpushedCount:               mo.Some(0),
			DetachedUnreferencedCommits: false,
			Locked:                      false,
			Merged:                      true,
			CanDeleteBranch:             true,
		}),
		ChatCount:       3,
		ActiveChatCount: 2,
		RunningCount:    1,
	}
}

// TestWorktreeRoutes returns live previews and forwards import, forget, and removal consent.
func TestWorktreeRoutes(t *testing.T) {
	t.Parallel()
	// Arrange one tracked checkout, another external candidate, and an admitted CAS removal.
	mock := NewMockProjectUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, nil, nil, mock, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	ctx := gomock.Any()
	w := worktreeExample()
	const base = "/api/v1/web/projects/p_demo/worktrees"
	mock.EXPECT().ListAllWorktrees(ctx).Return([]WorktreeView{w}, nil)
	mock.EXPECT().ListProjectWorktrees(ctx, "p_demo", true, true).Return(ProjectWorktrees{
		Unregistered: []UnregisteredWorktreeView{
			{
				ProjectKey:      "p_demo",
				Path:            "/external",
				Branch:          mo.Some("fix"),
				Importable:      true,
				Detached:        false,
				ActiveChatCount: 0,
				RunningCount:    0,
				GitStatus:       mo.None[workspace.WorktreeGitStatus](),
			},
		},
		UnregisteredError: mo.None[string](),
		Main:              WorktreeView{},
		Worktrees:         []WorktreeView{w},
	}, nil)
	mock.EXPECT().ImportExternalWorktree(ctx, "p_demo", "/external").Return(w, nil)
	mock.EXPECT().ForgetExternalWorktree(ctx, "p_demo", w.ID).Return(nil)
	mock.EXPECT().RemoveManagedWorktree(ctx, RemoveRequest{
		ProjectKey:              "p_demo",
		WorktreeID:              w.ID,
		ForceDiscardUncommitted: true,
		DeleteBranchName:        "after-rename",
		ExpectedBranchOID:       "oid",
	}).Return(RemoveResult{
		WorktreeID:        w.ID,
		Removed:           true,
		BranchDeleted:     false,
		BranchDeleteError: errors.New("CAS rejected"),
		AffectedTaskIDs:   []string{"task-1"},
	}, nil)

	// Act and assert each route returns observed state or its committed mutation result.
	for _, req := range []struct {
		method, path, body string
		status             int
		contains           []string
	}{
		{http.MethodGet, "/api/v1/web/worktrees", "", 200, []string{`"branch":"after-rename"`, `"ownership":"managed"`}},
		{
			http.MethodGet, base + "?include_status=true&include_unregistered=true", "", 200,
			[]string{
				`"unregistered_worktrees":[`, `"path":"/external"`, `"importable":true`,
				`"chat_count":3`, `"active_chat_count":2`, `"running_count":1`, `"ignored_present":true`, `"unpushed_count":0`,
			},
		},
		{http.MethodPost, base + "/import", `{"path":"/external"}`, 201, []string{`"id":"wt_demo"`, `"chat_count":3`}},
		{http.MethodPost, base + "/wt_demo/forget", "", 200, []string{`"forgotten":true`}},
		{
			http.MethodDelete,
			base + "/wt_demo?force_discard_uncommitted=true&delete_branch_name=after-rename&expected_branch_oid=oid",
			"", 200,
			[]string{
				`"removed":true`, `"branch_deleted":false`, `"branch_delete_error":"CAS rejected"`,
				`"affected_task_ids":["task-1"]`,
			},
		},
	} {
		got := workspaceHTTP(t, svc, req.method, req.path, req.body)
		require.Equal(t, req.status, got.Code, got.Body.String())
		for _, fragment := range req.contains {
			require.Contains(t, got.Body.String(), fragment)
		}
	}
}

// TestWorktreeOperationRoutes keeps admission and polling compact while streaming retained output.
func TestWorktreeOperationRoutes(t *testing.T) {
	t.Parallel()
	// Arrange a pollable checkout with output too large for its preview.
	mock := NewMockProjectUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, nil, nil, mock, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	const opPath = "/api/v1/web/worktree-operations/provision"
	output := "start\n" + strings.Repeat("details\n", 20000) + "end\n"
	start := ProvisionOperation{
		ID:            "provision",
		Phase:         workspace.ProvisionPhaseCreating,
		Worktree:      mo.None[workspace.Worktree](),
		Project:       mo.None[ProjectSummary](),
		Err:           nil,
		OutputBytes:   0,
		OutputPreview: "",
	}
	mock.EXPECT().StartProvision(gomock.Any(), ProvisionRequest{
		OperationID:       "provision",
		ProjectKey:        "p_demo",
		ProjectPath:       "",
		BaseRef:           "refs/heads/main",
		BranchName:        "feature",
		CheckoutDirectly:  false,
		RunSetupScript:    mo.Some(false),
		FetchBeforeCreate: false,
	}).Return(start, nil)
	ready := start
	ready.Phase, ready.Worktree = workspace.ProvisionPhaseReady, mo.Some(worktreeExample().Worktree)
	mock.EXPECT().GetOperation(gomock.Any(), "provision").Return(ready, nil)
	canceled := start
	canceled.Phase, canceled.Err = workspace.ProvisionPhaseCanceled, errors.New("canceled")
	canceled.OutputBytes, canceled.OutputPreview = int64(len(output)), "start\n"
	mock.EXPECT().CancelOperation(gomock.Any(), "provision").Return(canceled, nil)
	mock.EXPECT().OpenOperationOutput("provision").Return(io.NopCloser(strings.NewReader(output)), nil)
	mock.EXPECT().OpenOperationOutput("expired").Return(nil, workspace.ErrOperationNotFound)

	// Act and assert admission, polling and cancellation each expose the matching state.
	got := workspaceHTTP(
		t,
		svc,
		http.MethodPost,
		"/api/v1/web/worktrees",
		`{"operation_id":"provision","project_key":"p_demo","base_ref":"refs/heads/main",
		"branch_name":"feature","run_setup_script":false}`,
	)
	require.Equal(t, 202, got.Code)
	require.Contains(t, got.Body.String(), `"status":"running"`)
	got = workspaceHTTP(t, svc, http.MethodGet, opPath, "")
	require.Equal(t, 200, got.Code)
	require.Contains(t, got.Body.String(), `"status":"succeeded"`)
	got = workspaceHTTP(t, svc, http.MethodDelete, opPath, "")
	require.Equal(t, 200, got.Code)
	var operation webapi.WebWorktreeProvisionOperation
	require.NoError(t, json.Unmarshal(got.Body.Bytes(), &operation))
	require.Equal(t, webapi.WebWorktreeProvisionOperationStatusCanceled, operation.Status)
	require.Equal(t, int64(len(output)), operation.OutputBytes)
	require.Equal(t, "start\n", *operation.OutputPreview)

	// Act and assert complete raw diagnostics are not cached or truncated, and expired logs are 404.
	got = workspaceHTTP(t, svc, http.MethodGet, opPath+"/output", "")
	require.Equal(t, 200, got.Code)
	require.Equal(t, "text/plain; charset=utf-8", got.Header().Get(contentTypeHeader))
	require.Equal(t, cacheNoStore, got.Header().Get(cacheControlHeader))
	require.Equal(t, output, got.Body.String())
	got = workspaceHTTP(t, svc, http.MethodGet, "/api/v1/web/worktree-operations/expired/output", "")
	require.Equal(t, 404, got.Code)
	require.Contains(t, got.Body.String(), `"code":"operation_not_found"`)
}

// TestLiveCheckoutStatus classifies project selector errors and verified path failures on the wire.
func TestLiveCheckoutStatus(t *testing.T) {
	t.Parallel()
	// Arrange a project status route with no registered ID.
	projects := NewMockProjectUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, nil, nil, projects, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	const url = "/api/v1/web/projects/p_demo/checkout-status?worktree_path=/tree"
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{workspace.ErrWorkingDirectoryProtected, 403, "protected_path"},
		{workspace.ErrMissingWorkingDirectory, 422, "missing_directory"},
		{workspace.ErrStaleCheckout, 409, "stale_checkout"},
	} {
		projects.EXPECT().
			CheckoutStatus(gomock.Any(), "p_demo", mo.None[string](), mo.Some("/tree")).
			Return(WorktreeView{}, tc.err)
		// Act and assert errors retain the path-specific recovery code.
		response := workspaceHTTP(t, svc, http.MethodGet, url, "")
		require.Equal(t, tc.status, response.Code)
		require.Contains(t, response.Body.String(), tc.code)
	}
	// Act and assert a conflicting selector is rejected before use-case dispatch.
	response := workspaceHTTP(t, svc, http.MethodGet, url+"&worktree_id=id", "")
	require.Equal(t, 400, response.Code)
	require.Contains(t, response.Body.String(), "invalid_request")
}
