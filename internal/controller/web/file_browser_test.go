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
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// TestBrowserHTTP maps task liveness and distinguishes omitted completion prefixes from empty ones.
func TestBrowserHTTP(t *testing.T) {
	t.Parallel()
	// Arrange one stale project and one empty-prefix host completion.
	browser := NewMockFileBrowserUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, nil, nil, nil, nil, browser, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	browser.EXPECT().
		FileTree(gomock.Any(), FileBrowserTarget{
			Kind:         TargetKindTask,
			TaskID:       "task",
			ProjectKey:   "",
			SessionID:    mo.None[string](),
			WorktreeID:   mo.None[string](),
			WorktreePath: mo.None[string](),
		}, "dir", false, false).
		Return(ProjectTreeResult{}, workspace.ErrStaleCheckout)
	browser.EXPECT().
		ListHostEntries(gomock.Any(), "/tmp", false, true, mo.Some("")).
		Return(HostEntriesResult{}, ErrBrowserNotDirectory)

	// Act through the generated router.
	tree := httptest.NewRecorder()
	svc.ServeHTTP(
		tree,
		httptest.NewRequestWithContext(
			t.Context(),
			http.MethodGet,
			"/api/v1/web/tasks/task/files/tree?path=dir",
			http.NoBody,
		),
	)
	host := httptest.NewRecorder()
	svc.ServeHTTP(
		host,
		httptest.NewRequestWithContext(
			t.Context(),
			http.MethodGet,
			"/api/v1/web/fs/entries?path=/tmp&dirs_only=true&prefix=",
			http.NoBody,
		),
	)

	// Assert distinct status and error codes, without depending on diagnostic wording.
	var treeError, hostError webapi.WebFileBrowserError
	require.Equal(t, http.StatusConflict, tree.Code)
	require.NoError(t, json.Unmarshal(tree.Body.Bytes(), &treeError))
	require.Equal(t, webapi.WebFileBrowserErrorStaleCheckout, treeError.Code)
	require.Equal(t, http.StatusUnprocessableEntity, host.Code)
	require.NoError(t, json.Unmarshal(host.Body.Bytes(), &hostError))
	require.Equal(t, webapi.WebFileBrowserErrorNotDirectory, hostError.Code)
}

// TestOpenWebFileHTTP checks that invalid scopes never reach grant admission and protected paths hide grant details.
func TestOpenWebFileHTTP(t *testing.T) {
	t.Parallel()
	// Arrange one denied open and a malformed scope.
	files := NewMockFileUsecase(gomock.NewController(t))
	svc := New(nil, files, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	files.EXPECT().OpenBrowserFile(gomock.Any(), OpenBrowserFileRequest{
		Target: FileBrowserTarget{
			Kind:         TargetKindTask,
			TaskID:       "task",
			ProjectKey:   "",
			SessionID:    mo.None[string](),
			WorktreeID:   mo.None[string](),
			WorktreePath: mo.None[string](),
		},
		Scope: OpenFileHost,
		Path:  "/private",
	}).Return(FileInspectView{}, ErrFileGrantInvalid)
	post := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"/api/v1/web/files/open",
			strings.NewReader(body),
		)
		req.Header.Set(contentTypeHeader, jsonMedia)
		svc.ServeHTTP(rec, req)
		return rec
	}

	// Act by posting a scope typo and then a protected host path.
	bad := post(`{"task_id":"task","scope":"invalid","path":"/private"}`)
	for _, body := range []string{
		`{"task_id":"task","scope":"host","session_id":"member","path":"/private"}`,
		`{"task_id":"task","scope":"project","session_id":" ","path":"file"}`,
		`{"project_key":"p","scope":"project","session_id":"s","path":"file"}`,
		`{"task_id":"task","scope":"project","worktree_path":"relative","path":"file"}`,
		`{"project_key":"p","scope":"project","worktree_id":"w","worktree_path":"/w","path":"file"}`,
	} {
		require.Equal(t, http.StatusBadRequest, post(body).Code)
	}
	denied := post(`{"task_id":"task","scope":"host","path":"/private"}`)
	// Assert the malformed request is invalid input and denials retain token-route privacy.
	require.Equal(t, http.StatusBadRequest, bad.Code)
	require.Equal(t, http.StatusNotFound, denied.Code)
	var detail webapi.WebFileErrorDetail
	require.NoError(t, json.Unmarshal(denied.Body.Bytes(), &detail))
	require.Equal(t, webapi.WebFileErrorGrantInvalid, detail.Code)
	require.Nil(t, detail.Path)
	require.Nil(t, detail.Origin)
}
