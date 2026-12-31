//go:build !integration

package web

import (
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/review"
)

// TestReviewCheckoutContext preserves task root and branch labels even when the selected checkout fails.
func TestReviewCheckoutContext(t *testing.T) {
	t.Parallel()
	// Arrange an alternate checkout with a different branch and two represented sessions.
	r := NewMockReviewUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, r, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	result := Changes{
		HostUser:        mo.Some("daemon-user"),
		Status:          review.Status{},
		RootBranch:      mo.Some("root-topic"),
		RootPath:        "/root",
		InitialGitError: mo.None[string](),
		ProjectKey:      mo.Some("project"),
		GitState:        mo.None[gitops.CheckoutState](),
		Committed:       mo.None[gitops.CommittedChanges](),
		RecentCommits:   mo.None[[]gitops.CommitSummary](),
		SelectedCommit:  mo.None[gitops.CommitDetail](),
		Workspaces: []ReviewWorkspace{{
			SessionID: mo.Some("child"), PhysicalCWD: "/alternate", Root: mo.Some("/alternate"), Shared: true,
			Branch: mo.Some("subtask"), SessionCount: 2, Removed: false, Err: nil,
		}},
	}
	target := ReviewTarget{
		Kind:       TargetKindTask,
		TaskID:     "task",
		SessionID:  mo.Some("child"),
		ProjectKey: "",
		WorktreeID: mo.None[string](),
	}
	gomock.InOrder(
		r.EXPECT().Changes(gomock.Any(), target, mo.Some("main"), mo.Some("tip"), false).Return(result, nil),
		r.EXPECT().
			Changes(gomock.Any(), target, mo.Some("main"), mo.Some("tip"), false).
			Return(result, review.ErrProtected),
		r.EXPECT().Changes(gomock.Any(), target, mo.Some("main"), mo.Some("tip"), false).Return(Changes{}, nil),
	)
	const url = "/api/v1/web/tasks/task/changes?session_id=child&base=main&commit=tip"
	// Act and assert the live checkout facts and return location are separate.
	success := workspaceHTTP(t, svc, http.MethodGet, url, "")
	require.Equal(t, 200, success.Code)
	var changes webapi.WebChanges
	require.NoError(t, json.Unmarshal(success.Body.Bytes(), &changes))
	require.Equal(t, new("daemon-user"), changes.HostUser)
	require.Equal(t, new("project"), changes.ProjectKey)
	require.Equal(t, new("root-topic"), changes.RootBranch)
	require.Equal(t, new("/root"), changes.RootPath)
	require.Len(t, changes.Workspaces, 1)
	require.Equal(t, new("subtask"), changes.Workspaces[0].Branch)
	require.Equal(t, new(int32(2)), changes.Workspaces[0].SessionCount)

	// Act and assert the same navigation context remains available when the selected checkout is protected.
	failed := workspaceHTTP(t, svc, http.MethodGet, url, "")
	require.Equal(t, 403, failed.Code)
	var problem webapi.WebReviewError
	require.NoError(t, json.Unmarshal(failed.Body.Bytes(), &problem))
	require.Equal(t, changes.RootBranch, problem.RootBranch)
	require.Equal(t, changes.RootPath, problem.RootPath)
	require.Equal(t, changes.Workspaces, *problem.Workspaces)

	// Act on a successful response with no host metadata.
	unknown := workspaceHTTP(t, svc, http.MethodGet, url, "")

	// Assert unknown usernames are omitted, not encoded as null or empty strings.
	require.Equal(t, http.StatusOK, unknown.Code)
	var body map[string]any
	require.NoError(t, json.Unmarshal(unknown.Body.Bytes(), &body))
	require.NotContains(t, body, "host_user")
}

// TestDiffStaleRef reports a vanished historical ref as a stale review selection.
func TestDiffStaleRef(t *testing.T) {
	t.Parallel()
	// Arrange a historical preview whose selected commit no longer resolves.
	r := NewMockReviewUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, r, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	r.EXPECT().Diff(gomock.Any(), ReviewTarget{
		Kind:       TargetKindTask,
		TaskID:     "task",
		SessionID:  mo.None[string](),
		ProjectKey: "",
		WorktreeID: mo.None[string](),
	},
		"/root", "app", gitops.DiffLayer("commit"), mo.None[string](), mo.Some("tip")).
		Return(ReviewDiff{}, errors.Join(review.ErrStale, gitops.ErrInvalidRef))

	// Act through the HTTP handler.
	const url = "/api/v1/web/tasks/task/diff?root=/root&path=app&layer=commit&commit=tip"
	response := workspaceHTTP(t, svc, http.MethodGet, url, "")

	// Assert the conflict is classified as stale rather than an invalid request.
	require.Equal(t, http.StatusConflict, response.Code)
	var problem webapi.WebReviewError
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &problem))
	require.Equal(t, webapi.WebReviewErrorCodeStale, problem.Code)
}

// TestDiffContentsMapping preserves optional empty text at the JSON boundary.
func TestDiffContentsMapping(t *testing.T) {
	t.Parallel()
	// Arrange a mixed comparison with an empty after file.
	r := NewMockReviewUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, r, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	const version, header = "patch-version", "Subfleet-Patch-Version"
	r.EXPECT().DiffContents(gomock.Any(), ReviewTarget{
		Kind:       TargetKindTask,
		TaskID:     "task",
		SessionID:  mo.Some("member"),
		ProjectKey: "",
		WorktreeID: mo.None[string](),
	}, "/root", " app ", gitops.DiffLayerLocal, gitops.DiffLayerUnstaged, mo.None[string](), mo.None[string](), version).
		Return(review.DiffContents{
			Preview:    review.Text,
			Diagnostic: mo.None[string](),
			OldName:    mo.None[string](),
			OldContent: mo.None[string](),
			NewName:    mo.Some(" app "),
			NewContent: mo.Some(""),
		}, nil)

	// Act through the generated route and supply the version in the request header.
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodGet,
		"/api/v1/web/tasks/task/diff/contents?root=/root&path=+app+&layer=local&section=unstaged&session_id=member",
		nil,
	)
	req.Header.Set(header, version)
	response := httptest.NewRecorder()
	svc.ServeHTTP(response, req)
	// Assert the absent side is omitted and the empty after text is not.
	require.Equal(t, http.StatusOK, response.Code)
	require.JSONEq(t, `{"preview":"text","new_name":" app ","new_content":""}`, response.Body.String())
}
