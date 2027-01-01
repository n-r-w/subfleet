//go:build !integration

package web

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/samber/mo"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// TestFileDecorationBatches checks validation before scheduling and the same mapping for both read modes.
func TestFileDecorationBatches(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		path   string
		target FileBrowserTarget
	}{
		{name: "task", path: "/api/v1/web/tasks/task-1/file-decorations", target: FileBrowserTarget{
			Kind:         TargetKindTask,
			TaskID:       "task-1",
			ProjectKey:   "",
			SessionID:    mo.None[string](),
			WorktreeID:   mo.None[string](),
			WorktreePath: mo.None[string](),
		}},
		{name: "project", path: "/api/v1/web/projects/project-1/file-decorations", target: projectDecorationTestTarget(t)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange both ports without expectations: invalid requests must call neither.
			ctrl := gomock.NewController(t)
			browser, demand := NewMockFileBrowserUsecase(ctrl), NewMockMonitorDemandUsecase(ctrl)
			svc := New(
				nil,
				nil,
				nil,
				nil,
				nil,
				nil,
				nil,
				nil,
				browser,
				nil,
				nil,
				nil,
				nil,
				demand,
				nil,
				nil,
				nil,
				nil,
				nil,
			)
			oversized, err := json.Marshal(map[string][]string{"paths": make([]string, maxDecorationPaths+1)})
			require.NoError(t, err)

			// Act and assert: reject absent, null, and oversized paths at the HTTP boundary.
			for _, body := range []string{"", `{}`, `{"paths":null}`, string(oversized)} {
				invalid := postFileDecorations(t, svc, tc.path+"?automatic=true", body)
				require.Equal(t, http.StatusBadRequest, invalid.Code)
			}

			// Arrange a result with independent path markers and batch diagnostics.
			browser.EXPECT().FileDecorations(gomock.Any(), tc.target, []string{"file"}).Return(FileDecorations{
				Entries:    map[string]FileDecoration{"file": {Status: "M", FolderStatus: "", Ignored: true}},
				Restricted: true,
				Error:      "partial result",
			}, nil).Times(2)
			demand.EXPECT().
				ReadAutomaticGit(gomock.Any(), fileDecorationTarget(tc.target), gomock.Any(), gomock.Any()).
				DoAndReturn(
					func(ctx context.Context, _ MonitorInterest, _ string, read func(context.Context) (any, error)) (any, error) {
						return read(ctx)
					},
				)

			// Act on identical batches with manual and automatic reads.
			const body = `{"paths":["file"]}`
			manual := postFileDecorations(t, svc, tc.path, body)
			automatic := postFileDecorations(t, svc, tc.path+"?automatic=true", body)

			// Assert both response modes expose the same markers, omitted fields, and diagnostics.
			require.Equal(t, http.StatusOK, manual.Code)
			require.Equal(t, http.StatusOK, automatic.Code)
			require.JSONEq(t, `{"entries":{"file":{"status":"M","ignored":true}},`+
				`"restricted":true,"error":"partial result"}`, manual.Body.String())
			require.JSONEq(t, manual.Body.String(), automatic.Body.String())
		})
	}
}

// projectDecorationTestTarget selects the main checkout used by the project route.
func projectDecorationTestTarget(t *testing.T) FileBrowserTarget {
	t.Helper()
	target, err := browserTarget(projectReviewTarget("project-1", nil, nil))
	require.NoError(t, err)
	return target
}

// postFileDecorations exercises a generated decoration route with its JSON envelope.
func postFileDecorations(t *testing.T, svc *Service, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader(body))
	req.Header.Set(contentTypeHeader, jsonMedia)
	res := httptest.NewRecorder()
	svc.ServeHTTP(res, req)
	return res
}

// TestAutomaticSelectors keeps scheduler owners aligned with review and Files reads.
func TestAutomaticSelectors(t *testing.T) {
	t.Parallel()
	// Arrange a path selection and a delegated session.
	path, session := "/linked", "member"
	target, err := taskReviewTarget("t", nil, &path)
	require.NoError(t, err)
	browser, err := browserTarget(target, nil)
	require.NoError(t, err)
	member, err := browserTarget(taskReviewTarget("t", &session, nil))
	require.NoError(t, err)
	// Act by deriving Git and file decoration owners.
	git, files, delegated := automaticTarget(
		target,
		MonitorGit,
	), fileDecorationTarget(
		browser,
	), fileDecorationTarget(
		member,
	)
	// Assert each owner retains its selector.
	require.Equal(t, path, git.WorktreePath)
	require.Equal(t, path, files.WorktreePath)
	require.Equal(t, session, delegated.SessionID)
}
