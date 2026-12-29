//go:build !integration

package workbench

import (
	"context"
	"errors"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/review"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// TestMentionsSelectVerifiedBase covers default task and explicit member paths independently.
func TestMentionsSelectVerifiedBase(t *testing.T) {
	t.Parallel()
	// Arrange a verified registered task and an explicitly selected member in another directory.
	ctrl := gomock.NewController(t)
	tasks, origins, files := NewMockTaskDirectoryVerifier(ctrl), NewMockReviewOrigins(ctrl), NewMockReviewFiles(ctrl)
	reviewer := NewReviewer(origins, files, nil, tasks, nil, nil, mo.None[string]())
	ctx := t.Context()
	item := MentionEntry{
		AbsPath: "/checkout/sub/docs",
		NavPath: mo.Some("docs/"),
		Name:    "docs",
		Parent:  "",
		IsDir:   true,
	}
	gomock.InOrder(
		tasks.EXPECT().ResolveTaskDirectory(ctx, "task").Return("/checkout/sub", nil),
		files.EXPECT().Search(ctx, "/checkout/sub", "doc", maxMentions).Return(MentionResult{
			Entries:   []MentionEntry{item},
			Truncated: true,
		}, nil),
	)
	origin := ReviewOrigin{
		GitCommonDir:    mo.None[string](),
		SessionID:       mo.Some("member"),
		PhysicalCWD:     "/member",
		InitialGitError: mo.None[string](),
	}
	gomock.InOrder(
		origins.EXPECT().ReviewDirectories(ctx, "task").Return([]ReviewOrigin{origin}, nil),
		files.EXPECT().Search(ctx, "/member", "", maxMentions).Return(MentionResult{}, nil),
	)

	// Act on the task-only target.
	root, err := reviewer.Mentions(ctx, web.ReviewTarget{
		Kind:       web.TargetKindTask,
		TaskID:     "task",
		SessionID:  mo.None[string](),
		ProjectKey: "",
		WorktreeID: mo.None[string](),
	}, "doc")
	// Assert the registered base and the suggestion's drill-in metadata survive conversion.
	require.NoError(t, err)
	require.Equal(t, "/checkout/sub", root.BasePath)
	require.True(t, root.Truncated)
	require.Equal(
		t,
		[]web.MentionItem{
			{
				AbsPath: item.AbsPath,
				NavPath: item.NavPath,
				Name:    item.Name,
				Parent:  item.Parent,
				Kind:    web.FileEntryDir,
			},
		},
		root.Items,
	)
	// Act on an explicitly selected member session.
	member, err := reviewer.Mentions(ctx, web.ReviewTarget{
		Kind:       web.TargetKindTask,
		TaskID:     "task",
		SessionID:  mo.Some("member"),
		ProjectKey: "",
		WorktreeID: mo.None[string](),
	}, "")
	// Assert completion uses the member's checked origin, not the registered task base.
	require.NoError(t, err)
	require.Equal(t, "/member", member.BasePath)
	require.Empty(t, member.Items)
}

// TestPatchVersionDistinguishesProjection verifies that framing and field presence affect the version.
func TestPatchVersionDistinguishesProjection(t *testing.T) {
	t.Parallel()
	// Arrange patches with identical concatenated text but different fields.
	patch := review.Diff{
		File:     review.Change{},
		Index:    "ab",
		Worktree: "c",
	}
	first := web.ReviewDiff{
		Diff:           patch,
		Version:        "",
		Committed:      mo.None[string](),
		CommittedLayer: mo.None[review.Layer](),
	}
	second := first
	second.Index, second.Worktree = "a", "bc"
	emptyHistorical := first
	emptyHistorical.Committed = mo.Some("")
	emptySource := first
	emptySource.File.Original = mo.Some("")
	zeroCounts := first
	zeroCounts.File.Index.Lines = mo.Some(review.Lines{})
	emptyLayer := first
	emptyLayer.CommittedLayer = mo.Some(review.Layer{})

	// Act and assert each projected value has its own stable version.
	version := patchVersion(first)
	for _, diff := range []*web.ReviewDiff{&second, &emptyHistorical, &emptySource, &zeroCounts, &emptyLayer} {
		require.NotEqual(t, version, patchVersion(*diff))
	}
	first.Version = version
	require.Equal(t, version, patchVersion(first))
}

// TestDiffContentsRevalidatesPatch protects reads against stale content and revoked access.
func TestDiffContentsRevalidatesPatch(t *testing.T) {
	t.Parallel()
	for _, name := range []string{
		"unchanged", "changed", "protected", "canceled", "missing", "unknown",
		"wrong_version", "absent_section", "opaque", "invalid_pair",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Arrange a task checkout and the patch that the caller saw.
			ctx := t.Context()
			ctrl := gomock.NewController(t)
			origins, files := NewMockReviewOrigins(ctrl), NewMockReviewFiles(ctrl)
			svc := NewReviewer(origins, files, nil, nil, nil, nil, mo.None[string]())
			const root, path = "/checkout", " odd\npath "
			target := web.ReviewTarget{
				Kind:       web.TargetKindTask,
				TaskID:     "task",
				SessionID:  mo.None[string](),
				ProjectKey: "",
				WorktreeID: mo.None[string](),
			}
			origin := ReviewOrigin{
				GitCommonDir:    mo.None[string](),
				SessionID:       mo.None[string](),
				PhysicalCWD:     root,
				InitialGitError: mo.None[string](),
			}
			patch := review.Diff{
				File: review.Change{
					Path:     path,
					Original: mo.None[string](),
					Index:    review.Layer{},
					Worktree: review.Layer{
						Status: "M",
						Lines:  mo.None[review.Lines](),
					},
					Preview:    review.Text,
					Diagnostic: "",
				},
				Index:    "",
				Worktree: "old to new",
			}
			if name == "opaque" || name == "absent_section" {
				patch.File.Preview = review.Binary
			}
			resolve := func() {
				origins.EXPECT().ReviewDirectories(ctx, target.TaskID).Return([]ReviewOrigin{origin}, nil)
				files.EXPECT().Worktree(ctx, root).Return(root, nil)
			}
			resolve()
			files.EXPECT().Patch(ctx, root, path).Return(patch, nil)
			none := mo.None[string]()
			diff, err := svc.Diff(ctx, target, root, path, gitops.DiffLayerLocal, none, none)
			require.NoError(t, err)
			require.Regexp(t, "^[0-9a-f]{64}$", diff.Version)

			// Arrange any intervening changes or access errors around the optional side read.
			layer, section, version := gitops.DiffLayerLocal, gitops.DiffLayerUnstaged, diff.Version
			var wantErr error
			want := review.DiffContents{
				Preview:    review.Text,
				Diagnostic: none,
				OldName:    mo.Some(path),
				OldContent: mo.Some("old"),
				NewName:    mo.Some(path),
				NewContent: mo.Some("new"),
			}
			if name != "invalid_pair" {
				resolve()
				files.EXPECT().Patch(ctx, root, path).Return(patch, nil)
			}
			switch name {
			case "invalid_pair":
				layer, wantErr = gitops.DiffLayerCommit, workspace.ErrInvalidRequest
			case "wrong_version":
				version, wantErr = "old version", review.ErrStale
			case "absent_section":
				section, wantErr = gitops.DiffLayerStaged, review.ErrStale
			case "opaque":
				want = review.DiffContents{
					Preview:    review.Binary,
					Diagnostic: none,
					OldName:    none,
					OldContent: none,
					NewName:    none,
					NewContent: none,
				}
			default:
				files.EXPECT().Contents(ctx, root, path, false).Return(want, nil)
				var afterErr error
				switch name {
				case "changed":
					patch.Worktree, wantErr = "different patch", review.ErrStale
				case "protected":
					afterErr = review.ErrProtected
				case "canceled":
					afterErr = context.Canceled
				case "missing":
					afterErr = review.ErrMissingDirectory
				case "unknown":
					afterErr = workspace.ErrWorktreeNotFound
				}
				resolve()
				files.EXPECT().Patch(ctx, root, path).Return(patch, afterErr)
				if afterErr != nil {
					wantErr = afterErr
				}
			}

			// Act and assert only current, authorized text is returned.
			actual, err := svc.DiffContents(ctx, target, root, path, layer, section, none, none, version)
			if wantErr != nil {
				require.ErrorIs(t, err, wantErr)
				require.Equal(t, review.DiffContents{}, actual)
			} else {
				require.NoError(t, err)
				require.Equal(t, want, actual)
			}
		})
	}
}

// TestChangesKeepsLocalStatusOnHistoryFailure keeps local files and available history visible when comparison fails.
func TestChangesKeepsLocalStatusOnHistoryFailure(t *testing.T) {
	t.Parallel()
	t.Run("known username", func(t *testing.T) {
		t.Parallel()
		checkTaskChangesOnHistoryFailure(t, mo.Some("daemon-user"))
	})
	t.Run("unknown username", func(t *testing.T) {
		t.Parallel()
		checkTaskChangesOnHistoryFailure(t, mo.None[string]())
	})
}

// checkTaskChangesOnHistoryFailure exercises the task review projection with either startup username.
func checkTaskChangesOnHistoryFailure(t *testing.T, hostUser mo.Option[string]) {
	t.Helper()
	// Arrange a local edit, a linked checkout with a base, and an isolated comparison failure.
	ctrl := gomock.NewController(t)
	origins, files := NewMockReviewOrigins(ctrl), NewMockReviewFiles(ctrl)
	reader, git, bindings := NewMockRootCheckoutReader(ctrl), NewMockGitInspector(ctrl), NewMockWorkspaceCheckouts(ctrl)
	reviewer := NewReviewer(origins, files, reader, nil, git, bindings, hostUser)
	target := web.ReviewTarget{
		Kind:       web.TargetKindTask,
		TaskID:     "task",
		SessionID:  mo.None[string](),
		ProjectKey: "",
		WorktreeID: mo.None[string](),
	}
	origin := ReviewOrigin{
		GitCommonDir:    mo.None[string](),
		SessionID:       target.SessionID,
		PhysicalCWD:     "/checkout/sub",
		InitialGitError: mo.None[string](),
	}
	info := workspace.CheckoutInfo{
		Root:          "/checkout",
		GitCommonDir:  mo.Some("/main/.git"),
		Branch:        mo.Some("topic"),
		HeadOID:       mo.None[string](),
		IsLinked:      true,
		Detached:      false,
		Bare:          false,
		MissingOnDisk: false,
	}
	base, commit := mo.Some("main"), mo.Some("commit")
	local := review.Status{
		Root:   info.Root,
		Branch: info.Branch,
		Unborn: false,
		Files: []review.Change{{
			Path: "local.go", Original: mo.None[string](), Index: review.Layer{},
			Worktree: review.Layer{
				Status: "M",
				Lines:  mo.None[review.Lines](),
			}, Preview: review.Text, Diagnostic: "",
		}},
		Restricted: false,
	}
	state := gitops.CheckoutState{
		HeadOID:         "commit",
		Branch:          info.Branch,
		Detached:        false,
		Unborn:          false,
		IndexHash:       "fingerprint",
		Upstream:        mo.None[string](),
		UpstreamRemote:  mo.None[string](),
		UpstreamBranch:  mo.None[string](),
		UpstreamOID:     mo.None[string](),
		UpstreamGone:    false,
		UpstreamUnknown: false,
		Remote:          mo.None[string](),
		Remotes:         nil,
		Ahead:           0,
		Behind:          0,
		HasConflicts:    false,
		ConflictFiles:   nil,
		BaseRef:         base,
		DefaultBaseRef:  base,
		CompareRefs:     nil,
		LocalBranches:   nil,
		HistoryError:    mo.None[string](),
	}
	failure := errors.New("comparison has no merge base")
	summary := gitops.CommitSummary{
		OID:           "commit",
		ShortOID:      "abc",
		Subject:       "Review",
		Author:        "Dev",
		CommittedAtMs: 1,
	}
	detail := gitops.CommitDetail{
		CommitSummary: summary,
		Files:         nil,
	}
	origins.EXPECT().ReviewDirectories(gomock.Any(), target.TaskID).Return([]ReviewOrigin{origin}, nil)
	files.EXPECT().Worktree(gomock.Any(), origin.PhysicalCWD).Return(info.Root, nil)
	reader.EXPECT().InspectCheckout(gomock.Any(), info.Root).Return(info, nil)
	files.EXPECT().Status(gomock.Any(), info.Root).Return(local, nil)
	bindings.EXPECT().ResolveCheckoutBinding(gomock.Any(), info).Return(mo.Some("project"), base, nil)
	git.EXPECT().InspectState(gomock.Any(), info.Root, base, base).Return(state, nil)
	git.EXPECT().CommittedChanges(gomock.Any(), info.Root, "main").Return(gitops.CommittedChanges{}, failure)
	git.EXPECT().
		RecentCommits(gomock.Any(), info.Root, gomock.Any()).
		Return([]gitops.CommitSummary{detail.CommitSummary}, nil)
	git.EXPECT().CommitDetail(gomock.Any(), info.Root, "commit").Return(detail, nil)

	// Act by requesting all Changes views.
	result, err := reviewer.Changes(t.Context(), target, base, commit, false)

	// Assert successful projections remain available alongside the exact history diagnostic.
	require.NoError(t, err)
	require.Equal(t, hostUser, result.HostUser)
	require.Equal(t, local, result.Status)
	require.Equal(t, mo.Some("project"), result.ProjectKey)
	require.Equal(t, mo.Some(failure.Error()), result.GitState.MustGet().HistoryError)
	require.True(t, result.Committed.IsNone())
	require.Equal(t, []gitops.CommitSummary{detail.CommitSummary}, result.RecentCommits.MustGet())
	require.Equal(t, detail, result.SelectedCommit.MustGet())

	// Arrange a pinned base that disappeared after the list was read.
	missing := mo.Some("refs/heads/gone")
	origins.EXPECT().ReviewDirectories(gomock.Any(), target.TaskID).Return([]ReviewOrigin{origin}, nil)
	files.EXPECT().Worktree(gomock.Any(), origin.PhysicalCWD).Return(info.Root, nil)
	reader.EXPECT().InspectCheckout(gomock.Any(), info.Root).Return(info, nil)
	bindings.EXPECT().ResolveCheckoutBinding(gomock.Any(), info).Return(mo.Some("project"), base, nil)
	git.EXPECT().CommittedPatch(gomock.Any(), info.Root, missing.OrEmpty(), "local.go").
		Return(gitops.CommittedFile{}, "", gitops.ErrInvalidRef)

	// Act by reopening a committed diff explicitly pinned to the disappeared ref.
	_, err = reviewer.Diff(t.Context(), target, info.Root, "local.go",
		gitops.DiffLayerCommitted, missing, mo.None[string]())

	// Assert the missing pin is stale and the original cause remains available.
	require.ErrorIs(t, err, review.ErrStale)
	require.ErrorIs(t, err, gitops.ErrInvalidRef)

	for _, tc := range []struct {
		requested mo.Option[string]
		ref       string
	}{
		{requested: mo.Some("refs/heads/topic"), ref: "refs/heads/topic"},
		{requested: mo.None[string](), ref: "main"},
	} {
		// Arrange the checkout and either a valid pin or a discovered default.
		origins.EXPECT().ReviewDirectories(gomock.Any(), target.TaskID).Return([]ReviewOrigin{origin}, nil)
		files.EXPECT().Worktree(gomock.Any(), origin.PhysicalCWD).Return(info.Root, nil)
		reader.EXPECT().InspectCheckout(gomock.Any(), info.Root).Return(info, nil)
		bindings.EXPECT().ResolveCheckoutBinding(gomock.Any(), info).Return(mo.Some("project"), base, nil)
		if tc.requested.IsNone() {
			git.EXPECT().InspectState(gomock.Any(), info.Root, tc.requested, base).Return(state, nil)
		}
		git.EXPECT().CommittedPatch(gomock.Any(), info.Root, tc.ref, "local.go").
			Return(gitops.CommittedFile{}, tc.ref, nil)

		// Act by opening the committed diff with the requested selection.
		diff, diffErr := reviewer.Diff(t.Context(), target, info.Root, "local.go",
			gitops.DiffLayerCommitted, tc.requested, mo.None[string]())

		// Assert the patch came from the selected comparison.
		require.NoError(t, diffErr)
		require.Equal(t, mo.Some(tc.ref), diff.Committed)
	}
}
