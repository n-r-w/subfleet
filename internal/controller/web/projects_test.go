//go:build !integration

package web

import (
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// workspaceHTTP exercises the generated router with a case-owned use-case mock.
func workspaceHTTP(t *testing.T, s *Service, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
	if body != "" {
		r.Header.Set(contentTypeHeader, jsonMedia)
	}
	result := httptest.NewRecorder()
	s.ServeHTTP(result, r)
	return result
}

// projectExample is a persisted Git project with script settings and chat counts.
func projectExample() ProjectSummary {
	return ProjectSummary{
		Project: workspace.Project{
			MemoryExcluded: false,
			Key:            "p_demo",
			Name:           "demo",
			RootPath:       "/host/demo",
			GitCommonDir:   mo.Some("/host/demo/.git"),
			Explicit:       true,
			CreatedAtMs:    10,
			UpdatedAtMs:    11,
			DisplayName:    mo.None[string](),
			SetupScript:    mo.Some("printf hello"),
		},
		Registered:     true,
		ReadyWorktrees: 2,
		ActiveChats:    1,
		ArchivedChats:  3,
		GroupIDs:       []string{"grp_1"},
	}
}

// TestProjectRoutes exposes compact lists and path inspection separately from editable settings.
func TestProjectRoutes(t *testing.T) {
	t.Parallel()
	// Arrange exact registrations, path identity and Git picker facts.
	mock := NewMockProjectUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, nil, nil, mock, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	ctx := gomock.Any()
	p := projectExample()
	const projects = "/api/v1/web/projects"
	body := `{"path":"/host/demo"}`
	mock.EXPECT().ListProjects(ctx).Return([]ProjectSummary{p}, nil)
	mock.EXPECT().InspectPath(ctx, p.Project.RootPath).Return(p, nil)
	mock.EXPECT().AddProject(ctx, p.Project.RootPath, "", []string(nil)).Return(p, nil)
	mock.EXPECT().
		AddProject(ctx, p.Project.RootPath, "", []string(nil)).
		Return(p, &workspace.ProjectAlreadyExistsError{Project: p.Project})
	mock.EXPECT().GetProject(ctx, p.Project.Key).Return(p, nil)
	mock.EXPECT().UpdateSetupScript(ctx, p.Project.Key, "printf hello").Return(p, nil)
	cleared := p.Project
	cleared.SetupScript = mo.None[string]()
	clearSummary := p
	clearSummary.Project = cleared
	mock.EXPECT().UpdateSetupScript(ctx, p.Project.Key, "").Return(clearSummary, nil)

	// Act and assert each route forwards its input and exposes only its contractual fields.
	list := workspaceHTTP(t, svc, http.MethodGet, projects, "")
	require.Equal(t, 200, list.Code)
	require.JSONEq(
		t,
		`[{"key":"p_demo","name":"demo","root_path":"/host/demo","is_git":true,"explicit":true,"has_setup_script":true,
		"ready_worktrees_count":2,"active_chats_count":1,"archived_chats_count":3,"memory_excluded":false}]`,
		list.Body.String(),
	)
	inspect := workspaceHTTP(t, svc, http.MethodPost, projects+"/inspect", body)
	require.Equal(t, 200, inspect.Code)
	var inspected webapi.WebProjectInspection
	require.NoError(t, json.Unmarshal(inspect.Body.Bytes(), &inspected))
	require.True(t, inspected.Registered)
	require.NotContains(t, inspect.Body.String(), "\"setup_script\"")
	added := workspaceHTTP(t, svc, http.MethodPost, projects, body)
	require.Equal(t, 201, added.Code)
	require.Contains(t, added.Body.String(), `"key":"p_demo"`)
	require.Contains(t, added.Body.String(), `"ready_worktrees_count":2`)
	duplicate := workspaceHTTP(t, svc, http.MethodPost, projects, body)
	require.Equal(t, http.StatusConflict, duplicate.Code)
	require.Contains(t, duplicate.Body.String(), `"active_chats_count":1`)
	detail := workspaceHTTP(t, svc, http.MethodGet, projects+"/p_demo", "")
	require.Equal(t, 200, detail.Code)
	require.Contains(t, detail.Body.String(), `"setup_script":"printf hello"`)
	require.Contains(t, detail.Body.String(), `"group_ids":["grp_1"]`)
	updated := workspaceHTTP(t, svc, http.MethodPut, projects+"/p_demo/setup-script", `{"setup_script":"printf hello"}`)
	require.Equal(t, 200, updated.Code)
	require.Contains(t, updated.Body.String(), `"setup_script":"printf hello"`)
	require.Contains(t, updated.Body.String(), `"archived_chats_count":3`)

	// Act with a missing name and assert it cannot silently clear the override.
	require.Equal(t, http.StatusBadRequest, workspaceHTTP(t, svc, http.MethodPut, projects+"/p_demo/name", `{}`).Code)
	// Act with an explicit name and assert the effective label is returned.
	renamed := p
	renamed.Project.DisplayName = mo.Some("Custom")
	mock.EXPECT().UpdateProjectGeneral(ctx, p.Project.Key, UpdateProjectGeneralRequest{
		DisplayName: mo.Some("Custom"),
		GroupIDs:    mo.None[[]string](),
	}).Return(renamed, nil)
	response := workspaceHTTP(t, svc, http.MethodPut, projects+"/p_demo/name", `{"display_name":"Custom"}`)
	require.Equal(t, http.StatusOK, response.Code)
	require.Contains(t, response.Body.String(), `"name":"Custom"`)

	// Act and assert only an explicit empty string is a valid script clear request.
	const settings = projects + "/p_demo/setup-script"
	for _, body := range []string{`{}`, `{"setup_script":null}`} {
		require.Equal(t, http.StatusBadRequest, workspaceHTTP(t, svc, http.MethodPut, settings, body).Code)
	}
	clearedResponse := workspaceHTTP(t, svc, http.MethodPut, settings, `{"setup_script":""}`)
	require.Equal(t, http.StatusOK, clearedResponse.Code)
	require.NotContains(t, clearedResponse.Body.String(), `"setup_script"`)
}

// TestProjectGeneralAndGroupAssignmentRoutes verifies PATCH /general, AddProject, and CreateProject group mapping.
func TestProjectGeneralAndGroupAssignmentRoutes(t *testing.T) {
	t.Parallel()
	// Arrange project usecase mock for general patch, add with groups, and create with groups.
	mock := NewMockProjectUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, nil, nil, mock, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	ctx := gomock.Any()
	p := projectExample()
	const generalPath = "/api/v1/web/projects/p_demo/general"

	// Act and assert empty general patch is rejected before calling usecase.
	emptyRes := workspaceHTTP(t, svc, http.MethodPatch, generalPath, `{}`)
	require.Equal(t, http.StatusBadRequest, emptyRes.Code)
	require.Contains(t, emptyRes.Body.String(), `"code":"invalid_request"`)

	// Act and assert atomic general patch with both name and group IDs.
	updated := p
	updated.Project.DisplayName = mo.Some("Platform")
	updated.GroupIDs = []string{"grp_a", "grp_b"}
	mock.EXPECT().UpdateProjectGeneral(ctx, "p_demo", UpdateProjectGeneralRequest{
		DisplayName: mo.Some("Platform"),
		GroupIDs:    mo.Some([]string{"grp_b", "grp_a"}),
	}).Return(updated, nil)
	res := workspaceHTTP(
		t,
		svc,
		http.MethodPatch,
		generalPath,
		`{"display_name":"Platform","group_ids":["grp_b","grp_a"]}`,
	)
	require.Equal(t, http.StatusOK, res.Code)
	require.Contains(t, res.Body.String(), `"name":"Platform"`)
	require.Contains(t, res.Body.String(), `"group_ids":["grp_a","grp_b"]`)

	// Act and assert clearing group_ids returns an empty JSON array rather than null.
	cleared := p
	cleared.GroupIDs = nil
	mock.EXPECT().UpdateProjectGeneral(ctx, "p_demo", UpdateProjectGeneralRequest{
		DisplayName: mo.None[string](),
		GroupIDs:    mo.Some([]string{}),
	}).Return(cleared, nil)
	clearRes := workspaceHTTP(t, svc, http.MethodPatch, generalPath, `{"group_ids":[]}`)
	require.Equal(t, http.StatusOK, clearRes.Code)
	require.Contains(t, clearRes.Body.String(), `"group_ids":[]`)

	// Act and assert workspace-specific error codes for missing groups and non-explicit projects.
	mock.EXPECT().UpdateProjectGeneral(ctx, "p_demo", gomock.Any()).Return(ProjectSummary{}, projectgroup.ErrNotFound)
	missingGroupRes := workspaceHTTP(t, svc, http.MethodPatch, generalPath, `{"group_ids":["grp_gone"]}`)
	require.Equal(t, http.StatusBadRequest, missingGroupRes.Code)
	require.Contains(t, missingGroupRes.Body.String(), `"code":"project_group_not_found"`)

	mock.EXPECT().
		UpdateProjectGeneral(ctx, "p_demo", gomock.Any()).
		Return(ProjectSummary{}, projectgroup.ErrInvalidGroupID)
	blankGroupRes := workspaceHTTP(t, svc, http.MethodPatch, generalPath, `{"group_ids":[""]}`)
	require.Equal(t, http.StatusBadRequest, blankGroupRes.Code)
	require.Contains(t, blankGroupRes.Body.String(), `"code":"invalid_request"`)

	mock.EXPECT().
		UpdateProjectGeneral(ctx, "p_demo", gomock.Any()).
		Return(ProjectSummary{}, workspace.ErrProjectNotRegistered)
	unregRes := workspaceHTTP(t, svc, http.MethodPatch, generalPath, `{"group_ids":["grp_1"]}`)
	require.Equal(t, http.StatusConflict, unregRes.Code)
	require.Contains(t, unregRes.Body.String(), `"code":"project_not_registered"`)

	// Act and assert AddProject and CreateProject forward group_ids and map missing-group 400 code.
	mock.EXPECT().
		AddProject(ctx, "/host/demo", "Demo", []string{"grp_1"}).
		Return(ProjectSummary{}, projectgroup.ErrNotFound)
	addRes := workspaceHTTP(
		t,
		svc,
		http.MethodPost,
		"/api/v1/web/projects",
		`{"path":"/host/demo","display_name":"Demo","group_ids":["grp_1"]}`,
	)
	require.Equal(t, http.StatusBadRequest, addRes.Code)
	require.Contains(t, addRes.Body.String(), `"code":"project_group_not_found"`)

	mock.EXPECT().StartProject(ctx, CreateProjectRequest{
		DisplayName:   "New",
		OperationID:   "op-1",
		ParentPath:    "/host",
		FolderName:    "new",
		InitializeGit: true,
		RepositoryURL: mo.None[string](),
		GroupIDs:      []string{"grp_1"},
	}).Return(ProvisionOperation{}, projectgroup.ErrNotFound)
	createRes := workspaceHTTP(
		t,
		svc,
		http.MethodPost,
		"/api/v1/web/projects/create",
		`{"operation_id":"op-1","parent_path":"/host","folder_name":"new",`+
			`"display_name":"New","initialize_git":true,"group_ids":["grp_1"]}`,
	)
	require.Equal(t, http.StatusBadRequest, createRes.Code)
	require.Contains(t, createRes.Body.String(), `"code":"project_group_not_found"`)
}

// TestGitRefsRoutes maps cached refs, selected remote and occupied checkouts on the real HTTP wire.
func TestGitRefsRoutes(t *testing.T) {
	t.Parallel()
	// Arrange one tracked branch and a remote-only branch with an offline refresh result.
	mock := NewMockProjectUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, nil, nil, mock, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	p := projectExample().Project
	local := workspace.GitRef{
		Ref:         "refs/heads/main",
		Name:        "main",
		LocalBranch: "main",
		OID:         "",
		Remote:      mo.None[string](),
		Upstream:    mo.None[string](),
		Behind:      mo.Some(2),
		Ahead:       mo.None[int](),
		CommittedAt: time.Time{},
	}
	remote := workspace.GitRef{
		Ref:         "refs/remotes/origin/topic",
		Name:        "origin/topic",
		LocalBranch: "topic",
		OID:         "",
		Remote:      mo.Some("origin"),
		Upstream:    mo.None[string](),
		Behind:      mo.None[int](),
		Ahead:       mo.None[int](),
		CommittedAt: time.Time{},
	}
	refs := ProjectRefs{
		Remote:        []workspace.GitRef{remote},
		Local:         []workspace.GitRef{local},
		HasRemote:     true,
		Default:       mo.Some("refs/remotes/origin/topic"),
		DefaultBranch: mo.Some("topic"),
		MainBranch:    mo.Some("main"),
		Occupancy: map[string]workspace.BranchOccupancy{
			"main": {
				Kind:       workspace.OccupancyMainCheckout,
				Path:       p.RootPath,
				WorktreeID: mo.None[string](),
				Prunable:   false,
			},
		},
	}
	failure := &GitFetchError{
		Cause:  errors.New("fatal: remote offline\noriginal Git diagnostic"),
		Cached: refs,
	}
	mock.EXPECT().ProjectRefs(gomock.Any(), p.Key).Return(refs, nil)
	mock.EXPECT().PathRefs(gomock.Any(), p.RootPath).Return(refs, nil)
	mock.EXPECT().FetchProjectRefs(gomock.Any(), p.Key, mo.None[string]()).Return(refs, nil)
	mock.EXPECT().FetchPathRefs(gomock.Any(), p.RootPath, mo.Some("origin")).Return(ProjectRefs{}, failure)

	// Act and assert the picker exposes qualified refs, behind counts, and occupancy consistently.
	for _, req := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/web/projects/p_demo/git-refs", ""},
		{http.MethodPost, "/api/v1/web/git/refs", `{"path":"/host/demo"}`},
		{http.MethodPost, "/api/v1/web/projects/p_demo/git-fetch", `{}`},
	} {
		got := workspaceHTTP(t, svc, req.method, req.path, req.body)
		require.Equal(t, 200, got.Code)
		var result webapi.WebProjectGitRefs
		require.NoError(t, json.Unmarshal(got.Body.Bytes(), &result))
		require.Equal(t, "refs/remotes/origin/topic", *result.DefaultRef)
		require.Equal(t, new("topic"), result.DefaultBranch)
		require.Equal(t, int32(2), *result.LocalBranches[0].BehindCount)
		require.False(t, result.RemoteBranches[0].HasLocal)
		require.Equal(t, p.RootPath, result.Occupancy["main"].Path)
	}
	// Act and assert the failure preserves the original message and the usable cached picker.
	got := workspaceHTTP(t, svc, http.MethodPost, "/api/v1/web/git/fetch", `{"path":"/host/demo","remote":"origin"}`)
	require.Equal(t, 502, got.Code)
	var result webapi.WebGitFetchError
	require.NoError(t, json.Unmarshal(got.Body.Bytes(), &result))
	require.Equal(t, webapi.GitFetchFailed, result.Code)
	require.Equal(t, failure.Error(), result.Error)
	require.Len(t, result.CachedRefs.RemoteBranches, 1)
	require.Equal(t, new("topic"), result.CachedRefs.DefaultBranch)
}

// TestWorkspaceErrorDetails checks machine-readable status and typed details independently of error prose.
func TestWorkspaceErrorDetails(t *testing.T) {
	t.Parallel()
	// Arrange the possible user decisions and error diagnostics.
	p := projectExample().Project
	dirty := workspace.WorktreeGitStatus{
		Branch:                      mo.None[string](),
		Detached:                    false,
		HeadOID:                     mo.None[string](),
		ModifiedCount:               2,
		UntrackedCount:              0,
		DirtySubmodules:             false,
		IgnoredPresent:              true,
		UnpushedCount:               mo.None[int](),
		DetachedUnreferencedCommits: false,
		Locked:                      false,
		Merged:                      false,
		CanDeleteBranch:             false,
	}
	for _, tc := range []struct {
		problem error
		status  int
		code    string
		field   string
	}{
		{&workspace.ProjectAlreadyExistsError{Project: p}, 409, "project_already_exists", ""},
		{
			workspace.ProjectHasManagedWorktreesError{ManagedWorktreesCount: 2},
			409,
			"managed_worktrees_remaining", "managed_worktrees_count",
		},
		{&workspace.ActiveWorkError{
			RunningChats:    1,
			ActiveSubagents: 2,
		}, 409, "worktree_active_work", "active_subagents"},
		{&workspace.DirtyWorktreeError{Status: dirty}, 409, "worktree_dirty", "ignored_present"},
		{&workspace.BranchOccupiedError{Occupancy: workspace.BranchOccupancy{
			Kind:       workspace.OccupancyMainCheckout,
			Path:       p.RootPath,
			WorktreeID: mo.None[string](),
			Prunable:   false,
		}}, 409, "branch_already_checked_out", "occupancy"},
		{&workspace.NestedCheckoutError{Path: "/nested"}, 409, "worktree_contains_nested_checkout", "nested_checkout_path"},
		{workspace.ErrBareRepositoryUnsupported, 422, "bare_repository_unsupported", ""},
		{workspace.ErrProjectNotFound, 404, "project_not_found", ""},
		{workspace.ErrWorktreeOutsideStorageRoot, 403, "worktree_outside_storage_root", ""},
		{workspace.ErrDaemonShuttingDown, 503, "daemon_shutting_down", ""},
		{workspace.ErrInvalidRequest, 400, "invalid_request", ""},
		{errors.New("failure"), 500, "internal_error", ""},
	} {
		// Act by building the Operator error body.
		got, status := workspaceProblem(tc.problem)
		// Assert the status and diagnostics, including conditionally available fields.
		require.Equal(t, tc.status, status)
		require.Equal(t, tc.code, got.Code)
		require.Equal(t, tc.problem.Error(), got.Error)
		if tc.field != "" {
			raw, err := json.Marshal(got)
			require.NoError(t, err)
			require.Contains(t, string(raw), `"`+tc.field+`"`)
		}
	}
}
