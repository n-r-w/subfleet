//go:build !integration

package web

import (
	"errors"
	"net/http"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// TestWorkspaceRouteFailures checks that named workspace faults keep their contract statuses on each route.
func TestWorkspaceRouteFailures(t *testing.T) {
	t.Parallel()
	// Arrange one independent generated HTTP router per error response.
	type failure struct {
		cause  error
		status int
		code   string
	}
	badRequest := failure{workspace.ErrInvalidRequest, 400, "invalid_request"}
	forbidden := failure{workspace.ErrWorktreeOutsideStorageRoot, 403, "worktree_outside_storage_root"}
	notFound := failure{workspace.ErrOperationNotFound, 404, "operation_not_found"}
	conflict := failure{workspace.ErrProjectDeleting, 409, "project_deleting"}
	unprocessable := failure{workspace.ErrBareRepositoryUnsupported, 422, "bare_repository_unsupported"}
	unavailable := failure{workspace.ErrDaemonShuttingDown, 503, "daemon_shutting_down"}
	fetchErr := failure{&GitFetchError{
		Cause:  errors.New("offline diagnostic"),
		Cached: ProjectRefs{},
	}, 502, "git_fetch_failed"}
	internal := failure{errors.New("unexpected workspace IO"), 500, "internal_error"}
	const prefix = "/api/v1/web/"
	for _, r := range []struct {
		method, path, json string
		fails              []failure
		arrange            func(*MockProjectUsecase, error)
	}{
		{
			http.MethodGet, prefix + "projects", "",
			[]failure{internal},
			func(m *MockProjectUsecase, err error) {
				m.EXPECT().ListProjects(gomock.Any()).Return([]ProjectSummary(nil), err)
			},
		},
		{
			http.MethodPost, prefix + "projects/inspect", `{"path":"/x"}`,
			[]failure{badRequest, unprocessable, forbidden, internal},
			func(m *MockProjectUsecase, err error) {
				m.EXPECT().InspectPath(gomock.Any(), "/x").Return(ProjectSummary{}, err)
			},
		},
		{
			http.MethodPost, prefix + "projects", `{"path":"/x"}`,
			[]failure{badRequest, conflict, unprocessable, forbidden, internal},
			func(m *MockProjectUsecase, err error) {
				m.EXPECT().AddProject(gomock.Any(), "/x", "", []string(nil)).Return(ProjectSummary{}, err)
			},
		},
		{
			http.MethodPost, prefix + "projects/create", `{"operation_id":"op","parent_path":"/tmp","folder_name":"repo"}`,
			[]failure{badRequest, conflict, unavailable, internal},
			func(m *MockProjectUsecase, err error) {
				m.EXPECT().StartProject(gomock.Any(), gomock.Any()).Return(ProvisionOperation{}, err)
			},
		},
		{
			http.MethodGet, prefix + "projects/p", "",
			[]failure{notFound, internal},
			func(m *MockProjectUsecase, err error) {
				m.EXPECT().GetProject(gomock.Any(), "p").Return(ProjectSummary{}, err)
			},
		},
		{
			http.MethodPut, prefix + "projects/p/name", `{"display_name":"Label"}`,
			[]failure{notFound, conflict, unprocessable, internal},
			func(m *MockProjectUsecase, err error) {
				m.EXPECT().UpdateProjectGeneral(gomock.Any(), "p", UpdateProjectGeneralRequest{
					DisplayName: mo.Some("Label"),
					GroupIDs:    mo.None[[]string](),
				}).Return(ProjectSummary{}, err)
			},
		},
		{
			http.MethodPatch, prefix + "projects/p/general", `{"display_name":"Label","group_ids":["grp_1"]}`,
			[]failure{badRequest, notFound, conflict, unprocessable, internal},
			func(m *MockProjectUsecase, err error) {
				m.EXPECT().UpdateProjectGeneral(gomock.Any(), "p", UpdateProjectGeneralRequest{
					DisplayName: mo.Some("Label"),
					GroupIDs:    mo.Some([]string{"grp_1"}),
				}).Return(ProjectSummary{}, err)
			},
		},
		{
			http.MethodPut, prefix + "projects/p/setup-script", `{"setup_script":""}`,
			[]failure{notFound, conflict, unprocessable, internal},
			func(m *MockProjectUsecase, err error) {
				m.EXPECT().UpdateSetupScript(gomock.Any(), "p", "").Return(ProjectSummary{}, err)
			},
		},
		{
			http.MethodGet, prefix + "projects/p/git-refs", "",
			[]failure{notFound, unprocessable, internal},
			func(m *MockProjectUsecase, err error) {
				m.EXPECT().ProjectRefs(gomock.Any(), "p").Return(ProjectRefs{}, err)
			},
		},
		{
			http.MethodPost, prefix + "projects/p/git-fetch", `{}`,
			[]failure{badRequest, notFound, unprocessable, fetchErr, internal},
			func(m *MockProjectUsecase, err error) {
				m.EXPECT().FetchProjectRefs(gomock.Any(), "p", mo.None[string]()).Return(ProjectRefs{}, err)
			},
		},
		{
			http.MethodPost, prefix + "git/refs", `{"path":"/x"}`,
			[]failure{badRequest, unprocessable, forbidden, internal},
			func(m *MockProjectUsecase, err error) {
				m.EXPECT().PathRefs(gomock.Any(), "/x").Return(ProjectRefs{}, err)
			},
		},
		{
			http.MethodPost, prefix + "git/fetch", `{"path":"/x"}`,
			[]failure{badRequest, unprocessable, fetchErr, forbidden, internal},
			func(m *MockProjectUsecase, err error) {
				m.EXPECT().FetchPathRefs(gomock.Any(), "/x", mo.None[string]()).Return(ProjectRefs{}, err)
			},
		},
		{
			http.MethodGet, prefix + "worktrees", "",
			[]failure{internal},
			func(m *MockProjectUsecase, err error) {
				m.EXPECT().ListAllWorktrees(gomock.Any()).Return([]WorktreeView(nil), err)
			},
		},
		{
			http.MethodGet, prefix + "projects/p/worktrees", "",
			[]failure{notFound, conflict, internal},
			func(m *MockProjectUsecase, err error) {
				m.EXPECT().ListProjectWorktrees(gomock.Any(), "p", false).Return(ProjectWorktrees{}, err)
			},
		},
		{
			http.MethodPost, prefix + "worktrees", `{"operation_id":"op","base_ref":"refs/heads/main"}`,
			[]failure{badRequest, forbidden, notFound, conflict, unprocessable, unavailable, internal},
			func(m *MockProjectUsecase, err error) {
				m.EXPECT().StartProvision(gomock.Any(), gomock.Any()).Return(ProvisionOperation{}, err)
			},
		},
		{
			http.MethodGet, prefix + "worktree-operations/op", "",
			[]failure{notFound, internal},
			func(m *MockProjectUsecase, err error) {
				m.EXPECT().GetOperation(gomock.Any(), "op").Return(ProvisionOperation{}, err)
			},
		},
		{
			http.MethodDelete, prefix + "worktree-operations/op", "",
			[]failure{notFound, internal},
			func(m *MockProjectUsecase, err error) {
				m.EXPECT().CancelOperation(gomock.Any(), "op").Return(ProvisionOperation{}, err)
			},
		},
		{
			http.MethodGet, prefix + "projects/p/worktrees/discover", "",
			[]failure{notFound, unprocessable, internal},
			func(m *MockProjectUsecase, err error) {
				m.EXPECT().DiscoverExternalWorktrees(gomock.Any(), "p").Return([]workspace.LinkedWorktreeEntry(nil), err)
			},
		},
		{
			http.MethodPost, prefix + "projects/p/worktrees/import", `{"path":"/x"}`,
			[]failure{badRequest, notFound, conflict, unprocessable, forbidden, internal},
			func(m *MockProjectUsecase, err error) {
				m.EXPECT().ImportExternalWorktree(gomock.Any(), "p", "/x").Return(WorktreeView{}, err)
			},
		},
		{
			http.MethodPost, prefix + "projects/p/worktrees/wt/forget", "",
			[]failure{notFound, conflict, internal},
			func(m *MockProjectUsecase, err error) {
				m.EXPECT().ForgetExternalWorktree(gomock.Any(), "p", "wt").Return(err)
			},
		},
		{
			http.MethodDelete, prefix + "projects/p/worktrees/wt", "",
			[]failure{badRequest, forbidden, notFound, conflict, unavailable, internal},
			func(m *MockProjectUsecase, err error) {
				m.EXPECT().RemoveManagedWorktree(gomock.Any(), gomock.Any()).Return(RemoveResult{}, err)
			},
		},
	} {
		for _, f := range r.fails {
			mock := NewMockProjectUsecase(gomock.NewController(t))
			r.arrange(mock, f.cause)
			svc := New(nil, nil, nil, nil, nil, nil, mock, nil, nil, nil, nil, nil, nil, nil, nil, nil)

			// Act by calling the generated HTTP route.
			got := workspaceHTTP(t, svc, r.method, r.path, r.json)

			// Assert the status and code can be used without parsing the original error text.
			require.Equal(t, f.status, got.Code, "%s %s: %s", r.method, r.path, got.Body.String())
			require.Contains(t, got.Body.String(), `"code":"`+f.code+`"`)
		}
	}
}
