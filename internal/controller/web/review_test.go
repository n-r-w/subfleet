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

// TestReviewCheckoutContext reads navigation separately from the selected checkout.
func TestReviewCheckoutContext(t *testing.T) {
	t.Parallel()
	// Arrange an alternate checkout with a different branch and two represented sessions.
	r := NewMockReviewUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, r, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	result := Changes{
		HostUser:        mo.Some("daemon-user"),
		Status:          review.Status{},
		InitialGitError: mo.None[string](),
		ProjectKey:      mo.Some("project"),
		GitState:        mo.None[gitops.CheckoutState](),
		Committed:       mo.None[gitops.CommittedChanges](),
		RecentCommits:   mo.None[[]gitops.CommitSummary](),
		SelectedCommit:  mo.None[gitops.CommitDetail](),
	}
	r.EXPECT().Checkouts(gomock.Any(), "task").Return(TaskCheckouts{
		RootBranch:      mo.Some("root-topic"),
		RootPath:        "/root",
		InitialGitError: mo.None[string](),
		Workspaces: []ReviewWorkspace{
			{
				SessionIDs:   []string{"child", "peer"},
				PhysicalCWD:  "/alternate",
				Root:         mo.Some("/alternate"),
				Branch:       mo.Some("subtask"),
				IsMain:       mo.Some(false),
				WorktreePath: mo.None[string](),
				Removed:      false,
				Err:          nil,
			},
		},
	}, nil)
	// Act on the roster.
	roster := workspaceHTTP(t, svc, http.MethodGet, "/api/v1/web/tasks/task/checkouts", "")
	// Assert navigation retains every member.
	require.Equal(t, 200, roster.Code)
	var rows webapi.WebTaskCheckouts
	require.NoError(t, json.Unmarshal(roster.Body.Bytes(), &rows))
	require.Equal(t, new("root-topic"), rows.RootBranch)
	require.Len(t, rows.Workspaces, 1)
	require.Equal(t, []string{"child", "peer"}, *rows.Workspaces[0].SessionIds)
	// Arrange selected checkout responses.
	target := ReviewTarget{
		WorktreePath: mo.None[string](),
		Kind:         TargetKindTask,
		TaskID:       "task",
		SessionID:    mo.Some("child"),
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
	}
	gomock.InOrder(
		r.EXPECT().Changes(gomock.Any(), target, mo.Some("main"), mo.Some("tip")).Return(result, nil),
		r.EXPECT().
			Changes(gomock.Any(), target, mo.Some("main"), mo.Some("tip")).
			Return(result, review.ErrProtected),
		r.EXPECT().Changes(gomock.Any(), target, mo.Some("main"), mo.Some("tip")).Return(Changes{}, nil),
	)
	const url = "/api/v1/web/tasks/task/changes?session_id=child&base=main&commit=tip"
	// Act and assert the live checkout facts and return location are separate.
	success := workspaceHTTP(t, svc, http.MethodGet, url, "")
	require.Equal(t, 200, success.Code)
	var changes webapi.WebChanges
	require.NoError(t, json.Unmarshal(success.Body.Bytes(), &changes))
	require.Equal(t, new("daemon-user"), changes.HostUser)
	require.Equal(t, new("project"), changes.ProjectKey)

	// Act and assert the selected checkout reports protection.
	failed := workspaceHTTP(t, svc, http.MethodGet, url, "")
	require.Equal(t, 403, failed.Code)
	var problem webapi.WebReviewError
	require.NoError(t, json.Unmarshal(failed.Body.Bytes(), &problem))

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
	svc := New(nil, nil, nil, nil, r, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	r.EXPECT().Diff(gomock.Any(), ReviewTarget{
		WorktreePath: mo.None[string](),
		Kind:         TargetKindTask,
		TaskID:       "task",
		SessionID:    mo.None[string](),
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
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

// TestDiffSectionsMapping preserves optional empty text distinct from absent sides at the JSON boundary.
func TestDiffSectionsMapping(t *testing.T) {
	t.Parallel()
	// Arrange a working-tree addition with an empty after file and no before side.
	r := NewMockReviewUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, r, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	r.EXPECT().Diff(gomock.Any(), ReviewTarget{
		WorktreePath: mo.None[string](),
		Kind:         TargetKindTask,
		TaskID:       "task",
		SessionID:    mo.Some("member"),
		ProjectKey:   "",
		WorktreeID:   mo.None[string](),
	}, "/root", " app ", gitops.DiffLayerUnstaged, mo.None[string](), mo.None[string]()).
		Return(ReviewDiff{
			File: review.Change{
				Path:     " app ",
				Original: mo.None[string](),
				Index:    review.Layer{},
				Worktree: review.Layer{
					Status: "?",
					Lines:  mo.None[review.Lines](),
				},
				Preview:    review.Text,
				Diagnostic: "",
			},
			Sections: []ReviewDiffSection{
				{
					Section: review.ComparisonSection{
						Layer:        "unstaged",
						Preview:      review.Text,
						Kind:         review.SectionText,
						OldName:      mo.None[string](),
						NewName:      mo.Some(" app "),
						OldContent:   mo.None[string](),
						NewContent:   mo.Some(""),
						MetadataNote: mo.None[string](),
						PlainPatch:   mo.None[string](),
						Diagnostic:   mo.None[string](),
					},
					Editable:    true,
					ContentHash: mo.Some("e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"),
				},
			},
			CommittedLayer: mo.None[review.Layer](),
		}, nil)

	// Act through the generated GET /diff route.
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodGet,
		"/api/v1/web/tasks/task/diff?root=/root&path=+app+&layer=unstaged&session_id=member",
		nil,
	)
	response := httptest.NewRecorder()
	svc.ServeHTTP(response, req)

	// Assert the absent before side is omitted while empty after text is preserved as "".
	require.Equal(t, http.StatusOK, response.Code)
	require.Empty(t, response.Header().Get("Subfleet-Patch-Version"))
	require.JSONEq(t, `{
		"file":{"path":" app ","index":{"status":""},"worktree":{"status":"?"},"preview":"text"},
		"sections":[{
			"section":"unstaged",
			"kind":"text",
			"editable":true,
			"new_name":" app ",
			"new_content":"",
			"content_hash":"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
		}]
	}`, response.Body.String())
}
