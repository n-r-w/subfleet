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
	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/review"
	domaintextgen "github.com/n-r-w/subfleet/internal/domain/textgen"
)

// TestGitCommitHTTP preserves stale-index codes, exact diagnostics, and partial success over HTTP.
func TestGitCommitHTTP(t *testing.T) {
	t.Parallel()
	// Arrange a commit request and a later push failure after a successful local commit.
	mock := NewMockGitOpsUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, mock, nil, nil, nil, nil, nil, nil, nil)
	const path = "/api/v1/web/tasks/task/git/commit"
	const body = `{"root":"/checkout","session_id":"member","message":"Ready","expected_branch":"main",
        "expected_index_hash":"fingerprint","push":true,"remote":"origin",
        "destination_branch":"main","set_upstream":true}`
	const stderr = "  remote rejected update  \nline two\n"
	cmd := GitCommitCommand{
		Checkout: GitCheckoutTarget{
			Review: reviewTarget("task", mo.Some("member").ToPointer()),
			Root:   "/checkout",
		},
		Message:           "Ready",
		ExpectedBranch:    mo.Some("main"),
		ExpectedIndexHash: "fingerprint",
		Push:              true,
		Remote:            mo.Some("origin"),
		DestinationBranch: mo.Some("main"),
		SetUpstream:       true,
	}
	failure := &gitops.CommandError{
		Cause:  gitops.ErrStaleIndex,
		Stderr: stderr,
	}
	gomock.InOrder(
		mock.EXPECT().Commit(gomock.Any(), cmd).Return(gitops.CommitResult{}, failure),
		mock.EXPECT().Commit(gomock.Any(), cmd).Return(gitops.CommitResult{
			Committed:     true,
			CommitOID:     "full",
			ShortOID:      "short",
			PushSucceeded: mo.Some(false),
			PushError:     mo.Some(stderr),
			PushErrorKind: mo.Some(gitops.PushErrorRejected),
		}, nil),
	)
	// Act and assert the user receives the stale-index diagnostic without trimming.
	res := workspaceHTTP(t, svc, http.MethodPost, path, body)
	require.Equal(t, http.StatusConflict, res.Code, res.Body.String())
	var problem webapi.WebGitError
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &problem))
	require.Equal(t, webapi.WebGitErrorCodeStaleIndex, problem.Code)
	require.Equal(t, failure.Error(), problem.Error)

	// Act and assert a successful local commit remains a 200 despite a failed push.
	res = workspaceHTTP(t, svc, http.MethodPost, path, body)
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	var result webapi.WebGitCommitResult
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &result))
	require.Equal(t, webapi.WebGitCommitResult{
		Committed:     true,
		CommitOid:     "full",
		ShortOid:      "short",
		PushSucceeded: new(false),
		PushError:     new(stderr),
		PushErrorKind: new(webapi.WebGitPushErrorKindRejected),
	}, result)
}

// TestGitCommandFailures classifies wrapped checkout, operation, and CLI errors without rewriting diagnostics.
func TestGitCommandFailures(t *testing.T) {
	t.Parallel()
	// Arrange representative failures covering each declared HTTP error status.
	cases := []struct {
		name     string
		cause    error
		upstream bool
		status   int
		code     webapi.WebGitErrorCode
	}{
		{
			name:     "invalid ref",
			cause:    gitops.ErrInvalidRef,
			upstream: false,
			status:   400,
			code:     webapi.WebGitErrorCodeInvalidRef,
		},
		{
			name:     "protected",
			cause:    review.ErrProtected,
			upstream: false,
			status:   403,
			code:     webapi.WebGitErrorCodeProtected,
		},
		{
			name:     "unknown task",
			cause:    review.ErrUnknownTask,
			upstream: false,
			status:   404,
			code:     webapi.WebGitErrorCodeUnknownTask,
		},
		{
			name:     "lease",
			cause:    gitops.ErrLeaseRejected,
			upstream: true,
			status:   409,
			code:     webapi.WebGitErrorCodeLeaseRejected,
		},
		{
			name:     "no remote",
			cause:    gitops.ErrNoRemote,
			upstream: true,
			status:   422,
			code:     webapi.WebGitErrorCodeNoRemote,
		},
		{
			name:     "local command",
			cause:    errors.New("failed"),
			upstream: false,
			status:   500,
			code:     webapi.WebGitErrorCodeCommandFailed,
		},
		{
			name:     "upstream command",
			cause:    errors.New("failed"),
			upstream: true,
			status:   502,
			code:     webapi.WebGitErrorCodeCommandFailed,
		},
		{
			name: "no writer", cause: gitops.ErrNoWritingBackend, upstream: true,
			status: 503, code: webapi.WebGitErrorCodeNoWritingBackend,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := &gitops.CommandError{
				Cause:  tc.cause,
				Stderr: "  first line\nsecond line\n",
			}
			// Act on the wrapped failure.
			result := gitFailure(err, tc.upstream)
			// Assert the selected status and stable code preserve the captured diagnostic.
			require.Equal(t, tc.status, result.status)
			require.Equal(t, webapi.WebGitError{
				Code:  tc.code,
				Error: err.Error(),
			}, result.body)
		})
	}
	t.Run("upstream textgen command", func(t *testing.T) {
		t.Parallel()
		// Arrange an upstream one-shot text generation failure carrying CLI stderr.
		err := &domaintextgen.CommandError{
			Cause:      errors.New("exit status 7"),
			Diagnostic: "",
			Stderr:     "provider rejected request",
		}
		// Act on the text generation command error.
		result := gitFailure(err, true)
		// Assert upstream textgen CommandError maps identically to 502 command_failed.
		require.Equal(t, http.StatusBadGateway, result.status)
		require.Equal(t, webapi.WebGitError{
			Code:  webapi.WebGitErrorCodeCommandFailed,
			Error: err.Error(),
		}, result.body)
	})
}

// TestGitOperationHTTP passes explicit selections to path and branch mutations and maps their results.
func TestGitOperationHTTP(t *testing.T) {
	t.Parallel()
	// Arrange accepted requests against one checkout.
	mock := NewMockGitOpsUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, mock, nil, nil, nil, nil, nil, nil, nil)
	const taskID, root, path = "task", "/checkout", "one.go"
	const prefix = "/api/v1/web/tasks/" + taskID + "/git/"
	const target = `{"root":"/checkout"}`
	const paths = `{"root":"/checkout","paths":["one.go"]}`
	mock.EXPECT().Stage(gomock.Any(), GitPathSelectionCommand{
		Checkout: GitCheckoutTarget{
			Review: reviewTarget(taskID, nil),
			Root:   root,
		},
		Paths: nil,
		All:   true,
	}).Return(nil)
	mock.EXPECT().Unstage(gomock.Any(), GitPathSelectionCommand{
		Checkout: GitCheckoutTarget{
			Review: reviewTarget(taskID, nil),
			Root:   root,
		},
		Paths: []string{path},
		All:   false,
	}).Return(nil)
	mock.EXPECT().Discard(gomock.Any(), GitPathSelectionCommand{
		Checkout: GitCheckoutTarget{
			Review: reviewTarget(taskID, nil),
			Root:   root,
		},
		Paths: []string{path},
		All:   false,
	}).Return(nil)
	mock.EXPECT().DeleteUntracked(gomock.Any(), GitDeleteUntrackedCommand{
		Checkout: GitCheckoutTarget{
			Review: reviewTarget(taskID, nil),
			Root:   root,
		},
		Paths: []string{path},
	}).Return(gitops.DeleteUntrackedResult{DeletedPaths: []string{path}}, nil)
	mock.EXPECT().Push(gomock.Any(), GitPushCommand{
		Checkout: GitCheckoutTarget{
			Review: reviewTarget(taskID, nil),
			Root:   root,
		},
		Remote:              "origin",
		DestinationBranch:   "topic",
		SetUpstream:         false,
		ForceWithLease:      true,
		ExpectedUpstreamOID: mo.Some("old"),
	}).Return(gitops.PushResult{
		Remote:            "origin",
		DestinationBranch: "topic",
		SetUpstream:       false,
		ErrorKind:         mo.None[gitops.PushErrorKind](),
	}, nil)
	mock.EXPECT().Fetch(gomock.Any(), GitFetchCommand{
		Checkout: GitCheckoutTarget{
			Review: reviewTarget(taskID, nil),
			Root:   root,
		},
		Remote: mo.None[string](),
	}).Return(gitops.FetchResult{Remote: "origin"}, nil)
	mock.EXPECT().Pull(gomock.Any(), GitPullCommand{
		Checkout: GitCheckoutTarget{
			Review: reviewTarget(taskID, nil),
			Root:   root,
		},
	}).Return(gitops.PullResult{
		PreviousHeadOID: "old",
		HeadOID:         "new",
	}, nil)
	mock.EXPECT().Checkout(gomock.Any(), GitCheckoutCommand{
		Checkout: GitCheckoutTarget{
			Review: reviewTarget(taskID, nil),
			Root:   root,
		},
		Branch: "topic",
		Create: true,
	}).Return(gitops.CheckoutResult{
		Branch:  "topic",
		Created: true,
	}, nil)

	for _, tc := range []struct{ route, request, response string }{
		{route: "stage", request: `{"root":"/checkout","all":true}`, response: `{}`},
		{route: "unstage", request: paths, response: `{}`},
		{route: "discard", request: paths, response: `{}`},
		{route: "delete-untracked", request: paths, response: `{"deleted_paths":["one.go"]}`},
		{
			route: "push", request: `{"root":"/checkout","remote":"origin","destination_branch":"topic",
			"force_with_lease":true,"expected_upstream_oid":"old"}`,
			response: `{"remote":"origin","destination_branch":"topic","set_upstream":false}`,
		},
		{route: "fetch", request: target, response: `{"remote":"origin"}`},
		{route: "pull", request: target, response: `{"previous_head_oid":"old","head_oid":"new"}`},
		{
			route:    "checkout",
			request:  `{"root":"/checkout","branch":"topic","create":true}`,
			response: `{"branch":"topic","created":true}`,
		},
	} {
		// Act on the API and assert the resulting wire response.
		res := workspaceHTTP(t, svc, http.MethodPost, prefix+tc.route, tc.request)
		require.Equal(t, http.StatusOK, res.Code, tc.route)
		require.JSONEq(t, tc.response, res.Body.String(), tc.route)
	}

	// Arrange a path that is now tracked instead of the confirmed untracked leaf.
	mock.EXPECT().DeleteUntracked(gomock.Any(), GitDeleteUntrackedCommand{
		Checkout: GitCheckoutTarget{
			Review: reviewTarget(taskID, nil),
			Root:   root,
		},
		Paths: []string{path},
	}).Return(gitops.DeleteUntrackedResult{}, gitops.ErrNotUntracked)
	// Act on the stale selection and assert the distinct conflict code.
	rejected := workspaceHTTP(t, svc, http.MethodPost, prefix+"delete-untracked", paths)
	require.Equal(t, http.StatusConflict, rejected.Code)
	var problem webapi.WebGitError
	require.NoError(t, json.Unmarshal(rejected.Body.Bytes(), &problem))
	require.Equal(t, webapi.WebGitErrorCodeNotUntracked, problem.Code)
}

// TestGitWritingHTTP handles selected review pairs and preserves the generated drafts without submitting them.
func TestGitWritingHTTP(t *testing.T) {
	t.Parallel()
	// Arrange explicit review selections, an editable commit draft, and an editable review draft.
	mock := NewMockGitOpsUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, mock, nil, nil, nil, nil, nil, nil, nil)
	const prefix = "/api/v1/web/tasks/task/git/"
	const root, task, remote, source, target = "/checkout", "task", "origin", "topic", "main"
	const pair = `"root":"/checkout","remote":"origin","source_branch":"topic","target_branch":"main"`
	review := gitops.HostedReview{
		Number:  7,
		Title:   "Review",
		URL:     "https://example.test/reviews/7",
		Draft:   true,
		State:   gitops.ReviewStateOpen,
		HeadOID: mo.None[string](),
	}
	mock.EXPECT().ReviewStatus(gomock.Any(), GitReviewQuery{
		Checkout: GitCheckoutTarget{
			Review: reviewTarget(task, nil),
			Root:   root,
		},
		Remote: mo.Some(remote),
		Source: mo.Some(source),
		Target: mo.Some(target),
	}).Return(gitops.ReviewStatus{
		Provider:        gitops.ProviderGitHub,
		Host:            mo.Some("example.test"),
		Repo:            mo.Some("org/project"),
		Remote:          mo.Some(remote),
		CLIName:         mo.Some("gh"),
		CLIStatus:       gitops.CLIReady,
		CLIReason:       mo.None[string](),
		SourceBranch:    source,
		TargetBranch:    target,
		SourceTipOID:    mo.Some("source"),
		TargetTipOID:    mo.Some("target"),
		SourcePublished: true,
		SourceAhead:     0,
		SourceBehind:    0,
		SameBranch:      false,
		CommitCount:     1,
		LookupStatus:    gitops.LookupFound,
		LookupError:     mo.None[string](),
		Existing:        mo.Some(review),
		SourceBranches:  []string{source},
		TargetBranches:  []string{target},
	}, nil)
	mock.EXPECT().CreateReview(gomock.Any(), GitCreateReviewCommand{
		Checkout: GitCheckoutTarget{
			Review: reviewTarget(task, nil),
			Root:   root,
		},
		Remote:       mo.Some(remote),
		SourceBranch: source,
		TargetBranch: target,
		Title:        review.Title,
		Description:  "Body",
		Draft:        true,
	}).Return(gitops.CreateReviewResult{Review: review}, nil)
	mock.EXPECT().DraftCommit(gomock.Any(), GitDraftCommitCommand{
		Checkout: GitCheckoutTarget{
			Review: reviewTarget(task, nil),
			Root:   root,
		},
		ExpectedIndexHash: "hash",
	}).Return(gitops.DraftCommitResult{
		Message:   "Commit",
		IndexHash: "hash",
		Truncated: true,
	}, nil)
	mock.EXPECT().DraftReview(gomock.Any(), GitDraftReviewCommand{
		Checkout: GitCheckoutTarget{
			Review: reviewTarget(task, nil),
			Root:   root,
		},
		Remote:       mo.Some(remote),
		SourceBranch: source,
		TargetBranch: target,
	}).Return(gitops.DraftReviewResult{
		Title:       "Review",
		Description: "Body",
		Truncated:   false,
	}, nil)

	// Act by looking up the selected pair, and assert the existing review and source facts remain available.
	const reviewQuery = "review?root=/checkout&remote=origin&source=topic&target=main"
	status := workspaceHTTP(t, svc, http.MethodGet, prefix+reviewQuery, "")
	require.Equal(t, http.StatusOK, status.Code)
	var result webapi.WebGitReviewStatus
	require.NoError(t, json.Unmarshal(status.Body.Bytes(), &result))
	require.NotNil(t, result.Existing)
	require.Equal(t, int32(7), result.Existing.Number)
	require.True(t, result.SourcePublished)
	require.Equal(t, []string{target}, result.TargetBranches)

	// Act on the two drafting routes and the explicit submission route; assert their distinct results.
	for _, tc := range []struct{ route, request, response string }{
		{
			route: "draft-commit", request: `{"root":"/checkout","expected_index_hash":"hash"}`,
			response: `{"message":"Commit","index_hash":"hash","truncated":true}`,
		},
		{
			route:    "draft-review",
			request:  `{` + pair + `}`,
			response: `{"title":"Review","description":"Body","truncated":false}`,
		},
		{
			route:   "review",
			request: `{` + pair + `,"title":"Review","description":"Body","draft":true}`,
			response: `{"review":{"number":7,"title":"Review","url":"https://example.test/reviews/7",` +
				`"draft":true,"state":"open"}}`,
		},
	} {
		res := workspaceHTTP(t, svc, http.MethodPost, prefix+tc.route, tc.request)
		require.Equal(t, http.StatusOK, res.Code, tc.route)
		require.JSONEq(t, tc.response, res.Body.String(), tc.route)
	}
}
