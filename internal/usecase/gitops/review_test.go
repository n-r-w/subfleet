//go:build !integration

package gitops

import (
	"context"
	"errors"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/settings"
	domaintextgen "github.com/n-r-w/subfleet/internal/domain/textgen"
)

func reviewQuery() web.GitReviewQuery {
	return web.GitReviewQuery{
		Checkout: taskCheckout(taskID, mo.None[string](), root),
		Remote:   mo.None[string](),
		Source:   mo.None[string](),
		Target:   mo.None[string](),
	}
}

func expectReviewTips(t *testing.T, f fixture, source, target string, count int) {
	t.Helper()
	ctx := t.Context()
	f.git.EXPECT().ResolveRefOID(ctx, canonicalRoot, source).Return("local-tip", nil)
	f.git.EXPECT().ResolveRefOID(ctx, canonicalRoot, target).Return("base-tip", nil)
	f.git.EXPECT().CommitCountBetween(ctx, canonicalRoot, "base-tip", "local-tip").Return(count, nil)
}

// TestReviewStatus combines live branch readiness with hosted lookup outcomes without hiding diagnostics.
func TestReviewStatus(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"existing", "missing-cli", "lookup-error", "no-remote"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Arrange a branch pair with two reviewable commits and optional hosted status.
			f := setup(t)
			ctx := t.Context()
			auth := expectAuthorization(t, f)
			state := checkoutState()
			status := gitops.ReviewStatus{
				Provider:        gitops.ProviderGitHub,
				Host:            mo.Some("example.test"),
				Repo:            mo.Some("team/repo"),
				Remote:          mo.None[string](),
				CLIName:         mo.Some("hosting"),
				CLIStatus:       gitops.CLIReady,
				CLIReason:       mo.None[string](),
				SourceBranch:    "",
				TargetBranch:    "",
				SourceTipOID:    mo.None[string](),
				TargetTipOID:    mo.None[string](),
				SourcePublished: false,
				SourceAhead:     0,
				SourceBehind:    0,
				SameBranch:      false,
				CommitCount:     0,
				LookupStatus:    gitops.LookupFound,
				LookupError:     mo.None[string](),
				Existing:        mo.None[gitops.HostedReview](),
				SourceBranches:  nil,
				TargetBranches:  nil,
			}
			switch name {
			case "existing":
				status.Existing = mo.Some(
					gitops.HostedReview{
						Number:  7,
						Title:   "Improve checkout",
						URL:     remoteURL + "/pull/7",
						Draft:   true,
						State:   gitops.ReviewStateOpen,
						HeadOID: mo.None[string](),
					},
				)
			case "missing-cli":
				status.CLIStatus, status.LookupStatus = gitops.CLIMissing, gitops.LookupUnavailable
				status.CLIReason = mo.Some("CLI missing on the Subfleet host")
			case "lookup-error":
				status.LookupStatus, status.LookupError = gitops.LookupError, mo.Some("original CLI diagnostic")
			case "no-remote":
				state.UpstreamRemote, state.Remote, state.Remotes = mo.None[string](), mo.None[string](), nil
				status.Provider = gitops.ProviderNone
				status.CLIStatus, status.LookupStatus = gitops.CLINoRemote, gitops.LookupUnavailable
			}
			expectState(t, f, state).After(auth)
			base := targetRef
			if name == "no-remote" {
				base = "refs/heads/main"
			}
			expectReviewTips(t, f, sourceRef, base, 2)
			if name != "no-remote" {
				f.git.EXPECT().RemoteURL(ctx, canonicalRoot, remote).Return(remoteURL, nil)
				f.reviews.EXPECT().InspectReview(ctx, ReviewInspectRequest{
					RemoteURL:    remoteURL,
					SourceBranch: sourceBranch,
					TargetBranch: targetBranch,
					SourceTipOID: mo.Some("local-tip"),
				}).Return(status, nil)
			}

			// Act by inspecting the default source and target.
			got, err := f.s.ReviewStatus(ctx, reviewQuery())

			// Assert hosted and local facts are both represented.
			require.NoError(t, err)
			assert.Equal(t, status.Provider, got.Provider)
			assert.Equal(t, status.CLIStatus, got.CLIStatus)
			assert.Equal(t, status.CLIReason, got.CLIReason)
			assert.Equal(t, status.LookupStatus, got.LookupStatus)
			assert.Equal(t, status.LookupError, got.LookupError)
			assert.Equal(t, status.Existing, got.Existing)
			assert.Equal(t, sourceBranch, got.SourceBranch)
			assert.Equal(t, targetBranch, got.TargetBranch)
			assert.Equal(t, mo.Some("local-tip"), got.SourceTipOID)
			assert.Equal(t, mo.Some("base-tip"), got.TargetTipOID)
			assert.Equal(t, 2, got.CommitCount)
			assert.Equal(t, name != "no-remote", got.SourcePublished)
			assert.ElementsMatch(t, []string{sourceBranch, targetBranch}, got.SourceBranches)
			assert.ElementsMatch(t, []string{sourceBranch, targetBranch}, got.TargetBranches)
		})
	}
}

// TestReviewTargetRoundTrip uses the same remote base in status, drafting and creation despite a different local base.
func TestReviewTargetRoundTrip(t *testing.T) {
	t.Parallel()

	// Arrange a worktree based on local main, with origin/main at a different tip.
	f := setup(t)
	ctx := t.Context()
	const localBase = "refs/heads/main"
	const trackingTip = "tracking-tip"
	const count = 2
	state := checkoutState()
	state.BaseRef = mo.Some(localBase)
	binding := checkoutBinding()
	binding.WorktreeBaseRef = state.BaseRef
	f.auth.EXPECT().
		AuthorizeCheckout(ctx, taskAuthorization(taskID, mo.None[string](), root)).
		Return(binding, nil).
		Times(3)
	f.git.EXPECT().InspectState(ctx, canonicalRoot, mo.None[string](), state.BaseRef).Return(state, nil).Times(3)
	f.git.EXPECT().ResolveRefOID(ctx, canonicalRoot, sourceRef).Return("local-tip", nil).Times(2)
	f.git.EXPECT().ResolveRefOID(ctx, canonicalRoot, localBase).Return("local-base-tip", nil).AnyTimes()
	f.git.EXPECT().ResolveRefOID(ctx, canonicalRoot, targetRef).Return(trackingTip, nil).Times(2)
	f.git.EXPECT().CommitCountBetween(ctx, canonicalRoot, trackingTip, "local-tip").Return(count, nil).Times(2)
	f.git.EXPECT().RemoteURL(ctx, canonicalRoot, remote).Return(remoteURL, nil).Times(2)
	f.reviews.EXPECT().InspectReview(ctx, ReviewInspectRequest{
		RemoteURL:    remoteURL,
		SourceBranch: sourceBranch,
		TargetBranch: targetBranch,
		SourceTipOID: mo.Some("local-tip"),
	}).Return(gitops.ReviewStatus{}, nil)

	// Act by inspecting the default source and target names.
	status, err := f.s.ReviewStatus(ctx, reviewQuery())

	// Assert the default review compares with the hosting remote, not the recorded Changes base.
	require.NoError(t, err)
	assert.Equal(t, mo.Some(trackingTip), status.TargetTipOID)
	assert.Equal(t, count, status.CommitCount)

	// Arrange drafting from the tracking ref selected by status.
	key := binding.ProjectKey
	resolved := settings.ResolveNamespace(gitops.ReviewNamespaceSpec(), settings.ScopeProject, key, nil, nil)
	f.git.EXPECT().ReviewDiffForDraft(ctx, canonicalRoot, sourceRef, targetRef, draftBudget).
		Return("committed changes", false, nil)
	f.settings.EXPECT().Resolve(ctx, gitops.NamespaceReview, key).Return(resolved, nil)
	f.textGen.EXPECT().Generate(gomock.Any(), gomock.Any()).Return(domaintextgen.Completion{
		Text:    "TITLE: Review\n\nBody",
		Backend: "task-writer",
	}, nil)

	// Act by round-tripping the selected names into DraftReview.
	draft, err := f.s.DraftReview(ctx, web.GitDraftReviewCommand{
		Checkout:     taskCheckout(taskID, mo.None[string](), root),
		Remote:       status.Remote,
		SourceBranch: status.SourceBranch,
		TargetBranch: status.TargetBranch,
	})

	// Assert that the selected comparison can be drafted.
	require.NoError(t, err)
	assert.Equal(t, "Review", draft.Title)

	// Arrange a successful submission of the drafted review to the same project.
	review := gitops.HostedReview{
		Number:  1,
		Title:   draft.Title,
		URL:     remoteURL + "/pull/1",
		Draft:   true,
		State:   gitops.ReviewStateOpen,
		HeadOID: mo.None[string](),
	}
	created := f.reviews.EXPECT().CreateReview(ctx, ReviewCreateRequest{
		RemoteURL:    remoteURL,
		SourceBranch: sourceBranch,
		TargetBranch: targetBranch,
		Title:        draft.Title,
		Description:  draft.Description,
		Draft:        true,
	}).Return(gitops.CreateReviewResult{Review: review}, nil)
	f.live.EXPECT().NotifyGitChanged(canonicalRoot).After(created)

	// Act by submitting with those same names.
	result, err := f.s.CreateReview(ctx, web.GitCreateReviewCommand{
		Checkout:     taskCheckout(taskID, mo.None[string](), root),
		Remote:       status.Remote,
		SourceBranch: status.SourceBranch,
		TargetBranch: status.TargetBranch,
		Title:        draft.Title,
		Description:  draft.Description,
		Draft:        true,
	})

	// Assert the same pair remains reviewable for creation.
	require.NoError(t, err)
	assert.Equal(t, review, result.Review)
}

// TestCanonicalReviewTarget resolves short hosted names before legacy remote-qualified shorthands.
func TestCanonicalReviewTarget(t *testing.T) {
	t.Parallel()
	// Arrange both main and origin/main as branches on origin, with a recorded base at the latter.
	state := checkoutState()
	const hosted = "origin/main"
	const exactRef = "refs/remotes/origin/origin/main"
	state.BaseRef = mo.Some(exactRef)
	state.CompareRefs = append(state.CompareRefs, exactRef)

	// Act by round-tripping the hosted target selected by the default lookup.
	implicit := selectReviewPair(state, mo.None[string](), mo.None[string](), mo.None[string]())
	explicit := selectReviewPair(state, mo.None[string](), mo.None[string](), mo.Some(implicit.target))
	qualified := selectReviewPair(state, mo.None[string](), mo.None[string](), mo.Some(targetRef))

	// Assert short hosted targets round-trip, and full refs still explicitly select their own branch.
	require.Equal(t, hosted, implicit.target)
	require.Equal(t, implicit, explicit)
	require.Equal(t, targetRef, qualified.targetRef)
}

// TestReviewStatusSelectedSource observes the selected remote branch rather than borrowing HEAD tracking counts.
func TestReviewStatusSelectedSource(t *testing.T) {
	t.Parallel()

	// Arrange a non-current source and remote with a diverging remote-tracking ref.
	f := setup(t)
	ctx := t.Context()
	expectAuthorization(t, f)
	state := checkoutState()
	state.BaseRef = mo.None[string]()
	state.Remotes = append(state.Remotes, "team/mirror")
	state.LocalBranches = append(state.LocalBranches, "topic/selected")
	const selectedSource = "refs/heads/topic/selected"
	const selectedRemote = "refs/remotes/team/mirror/topic/selected"
	const selectedTarget = "refs/remotes/team/mirror/stable"
	state.CompareRefs = append(state.CompareRefs, selectedRemote, selectedTarget)
	expectState(t, f, state)
	expectReviewTips(t, f, selectedSource, selectedTarget, 3)
	f.git.EXPECT().ResolveRefOID(ctx, canonicalRoot, selectedRemote).Return("remote-tip", nil)
	f.git.EXPECT().CommitCountBetween(ctx, canonicalRoot, "remote-tip", "local-tip").Return(2, nil)
	f.git.EXPECT().CommitCountBetween(ctx, canonicalRoot, "local-tip", "remote-tip").Return(1, nil)
	f.git.EXPECT().RemoteURL(ctx, canonicalRoot, "team/mirror").Return(remoteURL, nil)
	f.reviews.EXPECT().InspectReview(ctx, ReviewInspectRequest{
		RemoteURL:    remoteURL,
		SourceBranch: "topic/selected",
		TargetBranch: "stable",
		SourceTipOID: mo.Some("local-tip"),
	}).Return(gitops.ReviewStatus{}, nil)
	query := reviewQuery()
	query.Remote, query.Source, query.Target = mo.Some(
		"team/mirror",
	), mo.Some(
		"topic/selected",
	), mo.Some(
		"team/mirror/stable",
	)

	// Act by querying the selected pair.
	got, err := f.s.ReviewStatus(ctx, query)

	// Assert counts belong to the selected source and remote, not the current branch.
	require.NoError(t, err)
	assert.Equal(t, query.Remote, got.Remote)
	assert.True(t, got.SourcePublished)
	assert.Equal(t, 2, got.SourceAhead)
	assert.Equal(t, 1, got.SourceBehind)
	assert.Contains(t, got.TargetBranches, "stable")
}

// TestReviewStatusLocalUpstream skips Git's local tracking marker when choosing a hosting remote.
func TestReviewStatusLocalUpstream(t *testing.T) {
	t.Parallel()

	// Arrange local upstream tracking and a separate preferred remote.
	f := setup(t)
	ctx := t.Context()
	expectAuthorization(t, f)
	state := checkoutState()
	state.UpstreamRemote = mo.Some(".")
	state.BaseRef = mo.None[string]()
	expectState(t, f, state)
	expectReviewTips(t, f, sourceRef, targetRef, 2)
	f.git.EXPECT().ResolveRefOID(ctx, canonicalRoot, publishedRef).Return("local-tip", nil)
	f.git.EXPECT().RemoteURL(ctx, canonicalRoot, remote).Return(remoteURL, nil)
	f.reviews.EXPECT().InspectReview(ctx, ReviewInspectRequest{
		RemoteURL:    remoteURL,
		SourceBranch: sourceBranch,
		TargetBranch: targetBranch,
		SourceTipOID: mo.Some("local-tip"),
	}).Return(gitops.ReviewStatus{}, nil)

	// Act by looking up the review without an explicit remote or target.
	status, err := f.s.ReviewStatus(ctx, reviewQuery())

	// Assert the preferred configured remote and default base were used.
	require.NoError(t, err)
	assert.Equal(t, mo.Some(remote), status.Remote)
	assert.Equal(t, targetBranch, status.TargetBranch)
	assert.True(t, status.SourcePublished)
}

// TestCreateReview guards explicit creation and preserves uncertain errors unchanged.
func TestCreateReview(t *testing.T) {
	t.Parallel()

	cases := []string{"success", "uncertain", "title", "same-branch", "unpublished", "outdated", "no-commits"}
	for _, name := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Arrange the approved content and the branch readiness needed to submit it.
			f := setup(t)
			ctx := t.Context()
			expectAuthorization(t, f)
			state := checkoutState()
			cmd := web.GitCreateReviewCommand{
				Checkout:     taskCheckout(taskID, mo.None[string](), root),
				Remote:       mo.None[string](),
				SourceBranch: sourceBranch,
				TargetBranch: targetBranch,
				Title:        " A review  ",
				Description:  "Body",
				Draft:        true,
			}
			review := gitops.HostedReview{
				Number:  1,
				Title:   "A review",
				URL:     remoteURL + "/pull/1",
				Draft:   true,
				State:   gitops.ReviewStateOpen,
				HeadOID: mo.None[string](),
			}
			var wantErr error
			switch name {
			case "title":
				cmd.Title = " "
			case "same-branch":
				cmd.TargetBranch, wantErr = "origin/feature", gitops.ErrSameBranch
			case "unpublished":
				state.Upstream, state.UpstreamRemote, state.UpstreamBranch, state.UpstreamOID =
					mo.None[string](), mo.None[string](), mo.None[string](), mo.None[string]()
				state.CompareRefs, wantErr = []string{targetRef}, gitops.ErrReviewNotReady
			case "outdated":
				state.Ahead, wantErr = 1, gitops.ErrReviewNotReady
			case "no-commits":
				wantErr = gitops.ErrReviewNotReady
			case "uncertain":
				wantErr = context.DeadlineExceeded
			}
			if name != "title" {
				expectState(t, f, state)
			}
			if name != "title" && name != "same-branch" {
				count := 2
				if name == "no-commits" {
					count = 0
				}
				expectReviewTips(t, f, sourceRef, targetRef, count)
			}
			if name == "success" || name == "uncertain" {
				f.git.EXPECT().RemoteURL(ctx, canonicalRoot, remote).Return(remoteURL, nil)
				call := f.reviews.EXPECT().CreateReview(ctx, ReviewCreateRequest{
					RemoteURL:    remoteURL,
					SourceBranch: sourceBranch,
					TargetBranch: targetBranch,
					Title:        "A review",
					Description:  "Body",
					Draft:        true,
				})
				if wantErr == nil {
					call.Return(gitops.CreateReviewResult{Review: review}, nil)
					f.live.EXPECT().NotifyGitChanged(canonicalRoot).After(call)
				} else {
					call.Return(gitops.CreateReviewResult{}, wantErr)
				}
			}

			// Act by submitting the review.
			result, err := f.s.CreateReview(ctx, cmd)

			// Assert that only ready reviews can be created, with no loss of uncertainty diagnostics.
			switch {
			case name == "title":
				require.Error(t, err)
			case wantErr != nil:
				require.ErrorIs(t, err, wantErr)
			default:
				require.NoError(t, err)
				assert.Equal(t, review, result.Review)
			}
		})
	}
}

// TestReviewStatusPropagatesRemoteFailure distinguishes a Git error from absent hosting.
func TestReviewStatusPropagatesRemoteFailure(t *testing.T) {
	t.Parallel()

	// Arrange a remote URL lookup that failed unexpectedly.
	f := setup(t)
	expectAuthorization(t, f)
	expectState(t, f, checkoutState())
	expectReviewTips(t, f, sourceRef, targetRef, 2)
	failure := errors.New("failed to inspect configuration")
	f.git.EXPECT().RemoteURL(t.Context(), canonicalRoot, remote).Return("", failure)

	// Act by looking up the hosted review.
	_, err := f.s.ReviewStatus(t.Context(), reviewQuery())

	// Assert the original error is not mislabeled as absence.
	require.ErrorIs(t, err, failure)
}

// TestReviewStatusMergedMatching keeps only merged reviews that still describe the source tip.
func TestReviewStatusMergedMatching(t *testing.T) {
	t.Parallel()
	const (
		tipA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		tipB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	)
	cases := []struct {
		name           string
		sourceTip      string
		mergedHead     mo.Option[string]
		commitCount    int
		sameBranch     bool
		expectAncestor bool
		ancestorResult bool
		wantFound      bool
	}{
		{
			name:           "exact head match before fetch",
			sourceTip:      tipA,
			mergedHead:     mo.Some(tipA),
			commitCount:    1,
			sameBranch:     false,
			expectAncestor: false,
			ancestorResult: false,
			wantFound:      true,
		},
		{
			name:           "exact head match after fetch with zero commits",
			sourceTip:      tipA,
			mergedHead:     mo.Some(tipA),
			commitCount:    0,
			sameBranch:     false,
			expectAncestor: false,
			ancestorResult: false,
			wantFound:      true,
		},
		{
			name:           "local tip is ancestor of merged head",
			sourceTip:      tipA,
			mergedHead:     mo.Some(tipB),
			commitCount:    1,
			sameBranch:     false,
			expectAncestor: true,
			ancestorResult: true,
			wantFound:      true,
		},
		{
			name:           "new commit after merge clears stale merged review",
			sourceTip:      tipB,
			mergedHead:     mo.Some(tipA),
			commitCount:    2,
			sameBranch:     false,
			expectAncestor: true,
			ancestorResult: false,
			wantFound:      false,
		},
		{
			name:           "zero commits at base with different head clears merged review",
			sourceTip:      tipA,
			mergedHead:     mo.Some(tipB),
			commitCount:    0,
			sameBranch:     false,
			expectAncestor: false,
			ancestorResult: false,
			wantFound:      false,
		},
		{
			name:           "missing merged head clears merged review",
			sourceTip:      tipA,
			mergedHead:     mo.None[string](),
			commitCount:    1,
			sameBranch:     false,
			expectAncestor: false,
			ancestorResult: false,
			wantFound:      false,
		},
		{
			name:           "same branch clears merged review",
			sourceTip:      tipA,
			mergedHead:     mo.Some(tipA),
			commitCount:    0,
			sameBranch:     true,
			expectAncestor: false,
			ancestorResult: false,
			wantFound:      false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange a checkout and a hosted merged review for the requested pair.
			f := setup(t)
			ctx := t.Context()
			expectAuthorization(t, f)
			state := checkoutState()
			expectState(t, f, state)
			query := reviewQuery()
			target := targetRef
			targetName := targetBranch
			if tc.sameBranch {
				query.Target = mo.Some(sourceBranch)
				target = publishedRef
				targetName = sourceBranch
			}
			f.git.EXPECT().ResolveRefOID(ctx, canonicalRoot, sourceRef).Return(tc.sourceTip, nil)
			f.git.EXPECT().ResolveRefOID(ctx, canonicalRoot, target).Return("base-tip", nil)
			if !tc.sameBranch {
				f.git.EXPECT().
					CommitCountBetween(ctx, canonicalRoot, "base-tip", tc.sourceTip).
					Return(tc.commitCount, nil)
			}
			f.git.EXPECT().RemoteURL(ctx, canonicalRoot, remote).Return(remoteURL, nil)
			merged := gitops.HostedReview{
				Number:  708,
				Title:   "Merged MR",
				URL:     remoteURL + "/-/merge_requests/708",
				Draft:   false,
				State:   gitops.ReviewStateMerged,
				HeadOID: tc.mergedHead,
			}
			f.reviews.EXPECT().InspectReview(ctx, ReviewInspectRequest{
				RemoteURL:    remoteURL,
				SourceBranch: sourceBranch,
				TargetBranch: targetName,
				SourceTipOID: mo.Some(tc.sourceTip),
			}).Return(gitops.ReviewStatus{
				Provider:        gitops.ProviderGitLab,
				Host:            mo.Some("gitlab.example"),
				Repo:            mo.Some("team/repo"),
				Remote:          mo.None[string](),
				CLIName:         mo.Some("glab"),
				CLIStatus:       gitops.CLIReady,
				CLIReason:       mo.None[string](),
				SourceBranch:    sourceBranch,
				TargetBranch:    targetName,
				SourceTipOID:    mo.None[string](),
				TargetTipOID:    mo.None[string](),
				SourcePublished: false,
				SourceAhead:     0,
				SourceBehind:    0,
				SameBranch:      false,
				CommitCount:     0,
				LookupStatus:    gitops.LookupFound,
				LookupError:     mo.None[string](),
				Existing:        mo.Some(merged),
				SourceBranches:  nil,
				TargetBranches:  nil,
			}, nil)
			if tc.expectAncestor {
				f.git.EXPECT().IsAncestor(ctx, canonicalRoot, tc.sourceTip, tc.mergedHead.OrEmpty()).
					Return(tc.ancestorResult, nil)
			}

			// Act by reading the combined review status.
			got, err := f.s.ReviewStatus(ctx, query)

			// Assert only a merged review matching the branch tip is surfaced.
			require.NoError(t, err)
			if tc.wantFound {
				assert.Equal(t, gitops.LookupFound, got.LookupStatus)
				assert.Equal(t, mo.Some(merged), got.Existing)
			} else {
				assert.Equal(t, gitops.LookupNotFound, got.LookupStatus)
				assert.True(t, got.Existing.IsNone())
			}
		})
	}
}
