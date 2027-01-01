//go:build !integration

package web

import (
	"encoding/json/v2"
	"errors"
	"net/http"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/review"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// TestSaveWebFileRoutesAndErrors verifies PUT /api/v1/web/files/{token} success, conflict, and typed error mappings.
func TestSaveWebFileRoutesAndErrors(t *testing.T) {
	t.Parallel()
	// Arrange a controller with a mocked FileUsecase.
	ctrl := gomock.NewController(t)
	files := NewMockFileUsecase(ctrl)
	svc := New(nil, files, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)

	// Act with a valid save request and assert 200 returns refreshed file metadata and text.
	files.EXPECT().SaveFile(gomock.Any(), SaveFileCommand{
		Token:        "tok1",
		Content:      "updated\n",
		ExpectedHash: "h0",
	}).Return(FileInspectView{
		ReadOnly: false,
		HomePath: mo.None[string](),
		HostUser: mo.None[string](),
		Token:    "tok1",
		Origin: FileOrigin{
			Kind: FileOriginProject,
			ID:   "proj",
		},
		Name:              "app.go",
		Path:              "/repo/app.go",
		Size:              8,
		MediaType:         "text/plain; charset=utf-8",
		PreviewKind:       PreviewText,
		Language:          mo.Some("go"),
		Text:              mo.Some("updated\n"),
		ContentHash:       mo.Some("h1"),
		FileLinks:         nil,
		PreviewLimitBytes: mo.None[int64](),
	}, nil)
	okResp := workspaceHTTP(
		t,
		svc,
		http.MethodPut,
		"/api/v1/web/files/tok1",
		`{"content":"updated\n","expected_hash":"h0"}`,
	)
	require.Equal(t, http.StatusOK, okResp.Code)
	var body webapi.WebFileResponse
	require.NoError(t, json.Unmarshal(okResp.Body.Bytes(), &body))
	require.Equal(t, "tok1", body.Token)
	require.Equal(t, "h1", *body.ContentHash)
	require.Equal(t, "updated\n", *body.Text)

	// Act with a blank expected_hash and assert 400 without calling the usecase.
	badResp := workspaceHTTP(t, svc, http.MethodPut, "/api/v1/web/files/tok1", `{"content":"x","expected_hash":"  "}`)
	require.Equal(t, http.StatusBadRequest, badResp.Code)

	// Act with a hash conflict and assert 409 carries code "conflict" and current_hash.
	files.EXPECT().SaveFile(gomock.Any(), SaveFileCommand{
		Token:        "tok1",
		Content:      "stale",
		ExpectedHash: "h0",
	}).Return(FileInspectView{}, &FileConflictError{
		CurrentHash: "h9",
		Message:     "changed",
	})
	conflictResp := workspaceHTTP(
		t,
		svc,
		http.MethodPut,
		"/api/v1/web/files/tok1",
		`{"content":"stale","expected_hash":"h0"}`,
	)
	require.Equal(t, http.StatusConflict, conflictResp.Code)
	var conflict webapi.WebFileConflictError
	require.NoError(t, json.Unmarshal(conflictResp.Body.Bytes(), &conflict))
	require.Equal(t, webapi.WebFileConflictErrorCode("conflict"), conflict.Code)
	require.Equal(t, "h9", conflict.CurrentHash)

	// Act across all remaining typed error statuses.
	for _, tc := range []struct {
		err        error
		wantStatus int
		wantCode   string
	}{
		{ErrFileInvalidContent, http.StatusBadRequest, ""},
		{ErrBinaryFile, http.StatusBadRequest, ""},
		{ErrFileProtectedPath, http.StatusForbidden, "protected_path"},
		{ErrFilePermissionDenied, http.StatusForbidden, "permission_denied"},
		{ErrFileGrantInvalid, http.StatusNotFound, "grant_invalid"},
		{review.ErrUnknownSession, http.StatusNotFound, "unknown_session"},
		{ErrFileNotFound, http.StatusNotFound, "file_not_found"},
		{workspace.ErrStaleCheckout, http.StatusConflict, "stale_checkout"},
		{ErrFilePayloadTooLarge, http.StatusRequestEntityTooLarge, "payload_too_large"},
		{ErrFileTooLarge, http.StatusRequestEntityTooLarge, "payload_too_large"},
		{ErrFileNonRegular, http.StatusUnprocessableEntity, "non_regular_file"},
		{errors.New("io fault"), http.StatusInternalServerError, "internal_error"},
	} {
		files.EXPECT().SaveFile(gomock.Any(), gomock.Any()).Return(FileInspectView{}, tc.err)
		resp := workspaceHTTP(t, svc, http.MethodPut, "/api/v1/web/files/tok1", `{"content":"x","expected_hash":"h0"}`)
		require.Equal(t, tc.wantStatus, resp.Code, tc.err.Error())
		if tc.wantCode != "" {
			var detail webapi.WebFileErrorDetail
			require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &detail))
			require.Equal(t, webapi.WebFileErrorCode(tc.wantCode), detail.Code)
		}
	}
}

// TestSaveDiffFileRoutesAndErrors verifies both task and project PUT .../diff/file routes and error taxonomies.
func TestSaveDiffFileRoutesAndErrors(t *testing.T) {
	t.Parallel()
	// Arrange a controller with a mocked ReviewUsecase.
	ctrl := gomock.NewController(t)
	reviewer := NewMockReviewUsecase(ctrl)
	svc := New(nil, nil, nil, nil, reviewer, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)

	// Act on task diff save and assert 200 returns content_hash and size.
	reviewer.EXPECT().SaveDiffFile(gomock.Any(), SaveDiffFileCommand{
		Target: ReviewTarget{
			WorktreePath: mo.None[string](),
			Kind:         TargetKindTask,
			TaskID:       "orch-1",
			SessionID:    mo.Some("sess-1"),
			ProjectKey:   "",
			WorktreeID:   mo.None[string](),
		},
		ExpectedRoot: "/repo",
		Path:         "a.go",
		Content:      "hello\n",
		ExpectedHash: "h0",
	}).Return(SavedDiffFile{
		ContentHash: "h1",
		Size:        6,
	}, nil)
	taskOK := workspaceHTTP(
		t, svc, http.MethodPut, "/api/v1/web/tasks/orch-1/diff/file",
		`{"root":"/repo","path":"a.go","session_id":"sess-1","content":"hello\n","expected_hash":"h0"}`,
	)
	require.Equal(t, http.StatusOK, taskOK.Code)
	require.JSONEq(t, `{"content_hash":"h1","size":6}`, taskOK.Body.String())

	// Act on project diff save with worktree_id and assert 200 returns content_hash and size.
	reviewer.EXPECT().SaveDiffFile(gomock.Any(), SaveDiffFileCommand{
		Target: ReviewTarget{
			WorktreePath: mo.None[string](),
			Kind:         TargetKindProject,
			TaskID:       "",
			SessionID:    mo.None[string](),
			ProjectKey:   "proj-1",
			WorktreeID:   mo.Some("wt-1"),
		},
		ExpectedRoot: "/repo-wt",
		Path:         "b.go",
		Content:      "ok\n",
		ExpectedHash: "h0",
	}).Return(SavedDiffFile{
		ContentHash: "h2",
		Size:        3,
	}, nil)
	projOK := workspaceHTTP(
		t, svc, http.MethodPut, "/api/v1/web/projects/proj-1/diff/file",
		`{"root":"/repo-wt","path":"b.go","worktree_id":"wt-1","content":"ok\n","expected_hash":"h0"}`,
	)
	require.Equal(t, http.StatusOK, projOK.Code)
	require.JSONEq(t, `{"content_hash":"h2","size":3}`, projOK.Body.String())

	// Act with invalid route-mismatched selectors and blank required fields; assert 400.
	require.Equal(t, http.StatusBadRequest, workspaceHTTP(
		t, svc, http.MethodPut, "/api/v1/web/tasks/orch-1/diff/file",
		`{"root":"/repo","path":"a.go","worktree_id":"wt","content":"x","expected_hash":"h0"}`,
	).Code)
	require.Equal(t, http.StatusBadRequest, workspaceHTTP(
		t, svc, http.MethodPut, "/api/v1/web/projects/proj-1/diff/file",
		`{"root":"/repo","path":"a.go","session_id":"s","content":"x","expected_hash":"h0"}`,
	).Code)
	require.Equal(t, http.StatusBadRequest, workspaceHTTP(
		t, svc, http.MethodPut, "/api/v1/web/tasks/orch-1/diff/file",
		`{"root":"","path":"a.go","content":"x","expected_hash":"h0"}`,
	).Code)

	// Act across the shared diff-save error taxonomy once on the task route.
	const taskRoute = "/api/v1/web/tasks/orch-1/diff/file"
	const projectRoute = "/api/v1/web/projects/proj-1/diff/file"
	for _, tc := range []struct {
		err        error
		wantStatus int
		wantCode   string
		wantHash   string
	}{
		{ErrFileInvalidContent, http.StatusBadRequest, "", ""},
		{ErrBinaryFile, http.StatusBadRequest, "", ""},
		{review.ErrProtected, http.StatusForbidden, "protected", ""},
		{ErrFilePermissionDenied, http.StatusForbidden, "permission_denied", ""},
		{review.ErrUnknownTask, http.StatusNotFound, "unknown_task", ""},
		{review.ErrUnknownSession, http.StatusNotFound, "unknown_session", ""},
		{ErrFileNotFound, http.StatusNotFound, "file_not_found", ""},
		{review.ErrStale, http.StatusConflict, "stale", ""},
		{
			&FileConflictError{
				CurrentHash: "cur99",
				Message:     "",
			},
			http.StatusConflict,
			"conflict",
			"cur99",
		},
		{ErrFilePayloadTooLarge, http.StatusRequestEntityTooLarge, "payload_too_large", ""},
		{ErrFileTooLarge, http.StatusRequestEntityTooLarge, "payload_too_large", ""},
		{review.ErrNotRepository, http.StatusUnprocessableEntity, "not_repository", ""},
		{ErrFileNonRegular, http.StatusUnprocessableEntity, "non_regular_file", ""},
		{review.ErrGitUnavailable, http.StatusServiceUnavailable, "git_unavailable", ""},
		{errors.New("boom"), http.StatusInternalServerError, "internal_error", ""},
	} {
		reviewer.EXPECT().SaveDiffFile(gomock.Any(), gomock.Any()).Return(SavedDiffFile{}, tc.err)
		resp := workspaceHTTP(
			t, svc, http.MethodPut, taskRoute,
			`{"root":"/repo","path":"a.go","content":"x","expected_hash":"h0"}`,
		)
		require.Equal(t, tc.wantStatus, resp.Code, "%v", tc.err)
		if tc.wantCode != "" {
			var parsed map[string]any
			require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &parsed))
			require.Equal(t, tc.wantCode, parsed["code"], "%v", tc.err)
			if tc.wantHash != "" {
				require.Equal(t, tc.wantHash, parsed["current_hash"])
			}
		}
	}

	// Act with one representative conflict error on the project route to verify shared error writing.
	reviewer.EXPECT().SaveDiffFile(gomock.Any(), gomock.Any()).Return(SavedDiffFile{}, &FileConflictError{
		CurrentHash: "cur77",
		Message:     "changed",
	})
	projConflict := workspaceHTTP(
		t, svc, http.MethodPut, projectRoute,
		`{"root":"/repo","path":"a.go","content":"x","expected_hash":"h0"}`,
	)
	require.Equal(t, http.StatusConflict, projConflict.Code)
	var conflictPayload webapi.WebFileConflictError
	require.NoError(t, json.Unmarshal(projConflict.Body.Bytes(), &conflictPayload))
	require.Equal(t, webapi.WebFileConflictErrorCode("conflict"), conflictPayload.Code)
	require.Equal(t, "cur77", conflictPayload.CurrentHash)
}

// TestValidSaveJSONBody directly tests the strict encoding/json/v2 preflight for required string fields,
// malformed UTF-8/surrogates, explicit empty strings, and valid U+FFFD replacement characters.
func TestValidSaveJSONBody(t *testing.T) {
	t.Parallel()
	// Arrange malformed and valid save body variants for file and diff routes.
	const replacementRune = "\uFFFD"
	cases := []struct {
		name   string
		isDiff bool
		body   string
		want   bool
	}{
		{"file missing content", false, `{"expected_hash":"h0"}`, false},
		{"file null content", false, `{"content":null,"expected_hash":"h0"}`, false},
		{"file wrong type content", false, `{"content":123,"expected_hash":"h0"}`, false},
		{"file missing expected_hash", false, `{"content":"ok"}`, false},
		{"file null expected_hash", false, `{"content":"ok","expected_hash":null}`, false},
		{"file wrong type expected_hash", false, `{"content":"ok","expected_hash":42}`, false},
		{"file raw invalid utf8", false, "{\"content\":\"bad\xffbyte\",\"expected_hash\":\"h0\"}", false},
		{"file unpaired high surrogate", false, `{"content":"bad\uD800surrogate","expected_hash":"h0"}`, false},
		{"file top level null", false, `null`, false},
		{"file top level array", false, `[]`, false},
		{"file explicit empty content", false, `{"content":"","expected_hash":"h0"}`, true},
		{"file escaped U+FFFD", false, `{"content":"\uFFFD","expected_hash":"h0"}`, true},
		{"file raw UTF-8 U+FFFD", false, `{"content":"` + replacementRune + `","expected_hash":"h0"}`, true},
		{"diff missing root", true, `{"path":"a.go","content":"ok","expected_hash":"h0"}`, false},
		{"diff null root", true, `{"root":null,"path":"a.go","content":"ok","expected_hash":"h0"}`, false},
		{"diff missing path", true, `{"root":"/repo","content":"ok","expected_hash":"h0"}`, false},
		{"diff null path", true, `{"root":"/repo","path":null,"content":"ok","expected_hash":"h0"}`, false},
		{"diff null content", true, `{"root":"/repo","path":"a.go","content":null,"expected_hash":"h0"}`, false},
		{
			"diff unpaired low surrogate",
			true,
			`{"root":"/repo","path":"a.go","content":"\uDC00","expected_hash":"h0"}`,
			false,
		},
		{"diff explicit empty content", true, `{"root":"/repo","path":"a.go","content":"","expected_hash":"h0"}`, true},
		{"diff escaped U+FFFD", true, `{"root":"/repo","path":"a.go","content":"\uFFFD","expected_hash":"h0"}`, true},
		{
			"diff raw UTF-8 U+FFFD",
			true,
			`{"root":"/repo","path":"a.go","content":"` + replacementRune + `","expected_hash":"h0"}`,
			true,
		},
	}

	// Act and assert preflight decisions match each contract condition.
	for _, tc := range cases {
		require.Equal(t, tc.want, validSaveJSONBody([]byte(tc.body), tc.isDiff), tc.name)
	}
}

// TestSaveBodyStrictValidation checks HTTP wiring of the strict save preflight and generated typed binding
// across save routes, rejecting malformed inputs and wrong-type selectors while preserving "" and U+FFFD.
func TestSaveBodyStrictValidation(t *testing.T) {
	t.Parallel()
	// Arrange a controller with strict mocks that forbid any usecase call on malformed bodies.
	ctrl := gomock.NewController(t)
	files := NewMockFileUsecase(ctrl)
	reviewer := NewMockReviewUsecase(ctrl)
	svc := New(nil, files, nil, nil, reviewer, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)

	// Act and assert representative malformed payloads and wrong-type selectors return 400 on each route.
	malformed := []struct {
		name  string
		route string
		body  string
	}{
		{"file null content", "/api/v1/web/files/tok1", `{"content":null,"expected_hash":"h0"}`},
		{"file invalid utf8", "/api/v1/web/files/tok1", "{\"content\":\"bad\xffbyte\",\"expected_hash\":\"h0\"}"},
		{
			"task diff missing root",
			"/api/v1/web/tasks/orch-1/diff/file",
			`{"path":"a.go","content":"ok","expected_hash":"h0"}`,
		},
		{
			"task diff unpaired surrogate",
			"/api/v1/web/tasks/orch-1/diff/file",
			`{"root":"/repo","path":"a.go","content":"\uD800","expected_hash":"h0"}`,
		},
		{
			"task diff wrong type session_id",
			"/api/v1/web/tasks/orch-1/diff/file",
			`{"root":"/repo","path":"a.go","session_id":123,"content":"ok","expected_hash":"h0"}`,
		},
		{
			"project diff null path",
			"/api/v1/web/projects/proj-1/diff/file",
			`{"root":"/repo","path":null,"content":"ok","expected_hash":"h0"}`,
		},
		{
			"project diff wrong type worktree_id",
			"/api/v1/web/projects/proj-1/diff/file",
			`{"root":"/repo","path":"a.go","worktree_id":123,"content":"ok","expected_hash":"h0"}`,
		},
	}
	for _, tc := range malformed {
		resp := workspaceHTTP(t, svc, http.MethodPut, tc.route, tc.body)
		require.Equal(t, http.StatusBadRequest, resp.Code, tc.name)
	}

	// Act and assert explicit empty string and valid literal U+FFFD pass end-to-end through preflight and binding.
	const replacementRune = "\uFFFD"
	for _, tc := range []struct {
		name        string
		rawJSON     string
		wantContent string
	}{
		{"explicit empty content", `""`, ""},
		{"escaped U+FFFD", `"\uFFFD"`, replacementRune},
		{"raw UTF-8 U+FFFD", `"` + replacementRune + `"`, replacementRune},
	} {
		files.EXPECT().SaveFile(gomock.Any(), SaveFileCommand{
			Token:        "tok1",
			Content:      tc.wantContent,
			ExpectedHash: "h0",
		}).Return(FileInspectView{
			ReadOnly: false,
			HomePath: mo.None[string](),
			HostUser: mo.None[string](),
			Token:    "tok1",
			Origin: FileOrigin{
				Kind: FileOriginProject,
				ID:   "proj",
			},
			Name:              "a.txt",
			Path:              "/repo/a.txt",
			Size:              int64(len(tc.wantContent)),
			MediaType:         "text/plain; charset=utf-8",
			PreviewKind:       PreviewText,
			Language:          mo.None[string](),
			Text:              mo.Some(tc.wantContent),
			ContentHash:       mo.Some("h1"),
			FileLinks:         nil,
			PreviewLimitBytes: mo.None[int64](),
		}, nil)
		fileResp := workspaceHTTP(
			t, svc, http.MethodPut, "/api/v1/web/files/tok1",
			`{"content":`+tc.rawJSON+`,"expected_hash":"h0"}`,
		)
		require.Equal(t, http.StatusOK, fileResp.Code, tc.name)
	}

	// Act and assert intentional empty save succeeds through HTTP on a diff route.
	reviewer.EXPECT().SaveDiffFile(gomock.Any(), SaveDiffFileCommand{
		Target: ReviewTarget{
			WorktreePath: mo.None[string](),
			Kind:         TargetKindTask,
			TaskID:       "orch-1",
			SessionID:    mo.None[string](),
			ProjectKey:   "",
			WorktreeID:   mo.None[string](),
		},
		ExpectedRoot: "/repo",
		Path:         "a.txt",
		Content:      "",
		ExpectedHash: "h0",
	}).Return(SavedDiffFile{
		ContentHash: "h1",
		Size:        0,
	}, nil)
	diffEmpty := workspaceHTTP(
		t, svc, http.MethodPut, "/api/v1/web/tasks/orch-1/diff/file",
		`{"root":"/repo","path":"a.txt","content":"","expected_hash":"h0"}`,
	)
	require.Equal(t, http.StatusOK, diffEmpty.Code)
}
