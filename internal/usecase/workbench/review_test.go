//go:build !integration

package workbench

import (
	"crypto/sha256"
	"encoding/hex"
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
	origins, files := NewMockWorkspaceCheckouts(ctrl), NewMockReviewFiles(ctrl)
	reviewer := NewReviewer(files, nil, origins, nil, mo.None[string]())
	ctx := t.Context()
	item := MentionEntry{
		AbsPath: "/checkout/sub/docs",
		NavPath: mo.Some("docs/"),
		Name:    "docs",
		Parent:  "",
		IsDir:   true,
	}
	gomock.InOrder(
		origins.EXPECT().TaskMentionDirectory(ctx, "task").Return("/checkout/sub", nil),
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
		origins.EXPECT().SelectReviewOrigins(ctx, "task", origin.SessionID).Return([]ReviewOrigin{origin}, 0, nil),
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

// TestProjectDiffSectionEditabilityAndHash verifies the single editability and raw-byte SHA-256 precondition matrix.
func TestProjectDiffSectionEditabilityAndHash(t *testing.T) {
	t.Parallel()
	// Arrange a neutral comparison matrix covering raw BOM/CRLF bytes, empty working text, deletions,
	// metadata/unavailable sections, and non-unstaged layers.
	none := mo.None[string]()
	hashHex := func(raw string) string {
		sum := sha256.Sum256([]byte(raw))
		return hex.EncodeToString(sum[:])
	}
	const rawBOMCRLF = "\xef\xbb\xbfhello\r\nworld\r\n"

	cases := []struct {
		name         string
		section      review.ComparisonSection
		wantEditable bool
		wantHash     mo.Option[string]
	}{
		{
			name: "unstaged text with BOM and CRLF",
			section: review.ComparisonSection{
				Layer:        "unstaged",
				Preview:      review.Text,
				Kind:         review.SectionText,
				OldName:      mo.Some("a.txt"),
				NewName:      mo.Some("a.txt"),
				OldContent:   mo.Some("old\r\n"),
				NewContent:   mo.Some(rawBOMCRLF),
				MetadataNote: none,
				PlainPatch:   none,
				Diagnostic:   none,
			},
			wantEditable: true,
			wantHash:     mo.Some(hashHex(rawBOMCRLF)),
		},
		{
			name: "unstaged empty working file",
			section: review.ComparisonSection{
				Layer:        "unstaged",
				Preview:      review.Text,
				Kind:         review.SectionText,
				OldName:      none,
				NewName:      mo.Some("empty.txt"),
				OldContent:   none,
				NewContent:   mo.Some(""),
				MetadataNote: none,
				PlainPatch:   none,
				Diagnostic:   none,
			},
			wantEditable: true,
			wantHash:     mo.Some(hashHex("")),
		},
		{
			name: "unstaged deletion without working side",
			section: review.ComparisonSection{
				Layer:        "unstaged",
				Preview:      review.Text,
				Kind:         review.SectionText,
				OldName:      mo.Some("gone.txt"),
				NewName:      none,
				OldContent:   mo.Some("bye\n"),
				NewContent:   none,
				MetadataNote: none,
				PlainPatch:   none,
				Diagnostic:   none,
			},
			wantEditable: false,
			wantHash:     none,
		},
		{
			name: "unstaged metadata fallback",
			section: review.ComparisonSection{
				Layer:        "unstaged",
				Preview:      review.Text,
				Kind:         review.SectionMetadata,
				OldName:      mo.Some("run.sh"),
				NewName:      mo.Some("run.sh"),
				OldContent:   none,
				NewContent:   none,
				MetadataNote: mo.Some("File mode changed (100644 -> 100755)"),
				PlainPatch:   mo.Some("old mode 100644\nnew mode 100755\n"),
				Diagnostic:   none,
			},
			wantEditable: false,
			wantHash:     none,
		},
		{
			name: "unstaged unavailable binary",
			section: review.ComparisonSection{
				Layer:        "unstaged",
				Preview:      review.Binary,
				Kind:         review.SectionUnavailable,
				OldName:      none,
				NewName:      none,
				OldContent:   none,
				NewContent:   none,
				MetadataNote: none,
				PlainPatch:   none,
				Diagnostic:   mo.Some("Binary file cannot be displayed as text"),
			},
			wantEditable: false,
			wantHash:     none,
		},
		{
			name: "staged text is read-only",
			section: review.ComparisonSection{
				Layer:        "staged",
				Preview:      review.Text,
				Kind:         review.SectionText,
				OldName:      mo.Some("a.go"),
				NewName:      mo.Some("a.go"),
				OldContent:   mo.Some("v0\n"),
				NewContent:   mo.Some("v1\n"),
				MetadataNote: none,
				PlainPatch:   none,
				Diagnostic:   none,
			},
			wantEditable: false,
			wantHash:     none,
		},
		{
			name: "committed text is read-only",
			section: review.ComparisonSection{
				Layer:        "committed",
				Preview:      review.Text,
				Kind:         review.SectionText,
				OldName:      mo.Some("a.go"),
				NewName:      mo.Some("a.go"),
				OldContent:   mo.Some("v0\n"),
				NewContent:   mo.Some("v1\n"),
				MetadataNote: none,
				PlainPatch:   none,
				Diagnostic:   none,
			},
			wantEditable: false,
			wantHash:     none,
		},
		{
			name: "commit text is read-only",
			section: review.ComparisonSection{
				Layer:        "commit",
				Preview:      review.Text,
				Kind:         review.SectionText,
				OldName:      mo.Some("a.go"),
				NewName:      mo.Some("a.go"),
				OldContent:   mo.Some("v0\n"),
				NewContent:   mo.Some("v1\n"),
				MetadataNote: none,
				PlainPatch:   none,
				Diagnostic:   none,
			},
			wantEditable: false,
			wantHash:     none,
		},
	}

	// Act and assert editability and SHA-256 precondition are derived together from the section facts.
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := projectDiffSection(tc.section)
			require.Equal(t, tc.section, got.Section)
			require.Equal(t, tc.wantEditable, got.Editable)
			require.Equal(t, tc.wantHash, got.ContentHash)
		})
	}
}

// TestDiffLayerSelectionAndEditability verifies exact layer routing across realistic
// combined local and historical diffs.
func TestDiffLayerSelectionAndEditability(t *testing.T) {
	t.Parallel()
	// Arrange a task checkout returning one realistic combined local diff (staged + unstaged) and a commit diff.
	ctx := t.Context()
	ctrl := gomock.NewController(t)
	origins, files, git := NewMockWorkspaceCheckouts(ctrl), NewMockReviewFiles(ctrl), NewMockGitInspector(ctrl)
	svc := NewReviewer(files, git, origins, nil, mo.None[string]())
	const root, path = "/checkout", "app.go"
	target := web.ReviewTarget{
		Kind:       web.TargetKindTask,
		TaskID:     "task",
		SessionID:  mo.None[string](),
		ProjectKey: "",
		WorktreeID: mo.None[string](),
	}

	none := mo.None[string]()
	sumV2 := sha256.Sum256([]byte("v2\n"))
	hashV2 := hex.EncodeToString(sumV2[:])

	localDiff := review.Diff{
		File: review.Change{
			Path:       path,
			Original:   none,
			Index:      review.Layer{},
			Worktree:   review.Layer{},
			Preview:    review.Text,
			Diagnostic: "",
		},
		Sections: []review.ComparisonSection{
			{
				Layer:        "staged",
				Preview:      review.Text,
				Kind:         review.SectionText,
				OldName:      mo.Some(path),
				NewName:      mo.Some(path),
				OldContent:   mo.Some("v0\n"),
				NewContent:   mo.Some("v1\n"),
				MetadataNote: none,
				PlainPatch:   none,
				Diagnostic:   none,
			},
			{
				Layer:        "unstaged",
				Preview:      review.Text,
				Kind:         review.SectionText,
				OldName:      mo.Some(path),
				NewName:      mo.Some(path),
				OldContent:   mo.Some("v1\n"),
				NewContent:   mo.Some("v2\n"),
				MetadataNote: none,
				PlainPatch:   none,
				Diagnostic:   none,
			},
		},
	}

	owner := ReviewSelection{
		TaskID:     target.TaskID,
		SessionID:  target.SessionID,
		ProjectKey: none,
		WorktreeID: none,
	}
	origins.EXPECT().
		ResolveReviewRoot(ctx, owner, mo.Some(root)).
		Return(ReviewRoot{
			Path:       root,
			ProjectKey: none,
			BaseRef:    none,
		}, nil).
		Times(4)
	files.EXPECT().Diff(ctx, root, path, review.LayerLocal).Return(localDiff, nil)
	files.EXPECT().Diff(ctx, root, path, review.LayerStaged).Return(review.Diff{
		File:     localDiff.File,
		Sections: localDiff.Sections[:1],
	}, nil)
	files.EXPECT().Diff(ctx, root, path, review.LayerUnstaged).Return(review.Diff{
		File:     localDiff.File,
		Sections: localDiff.Sections[1:2],
	}, nil)
	git.EXPECT().CommitFileDiff(ctx, root, "HEAD", path).Return(
		gitops.CommittedFile{
			Path:       path,
			OldPath:    none,
			Status:     "M",
			Added:      mo.None[int](),
			Removed:    mo.None[int](),
			Preview:    review.Text,
			Diagnostic: none,
		},
		review.ComparisonSection{
			Layer:        "commit",
			Preview:      review.Text,
			Kind:         review.SectionText,
			OldName:      mo.Some(path),
			NewName:      mo.Some(path),
			OldContent:   mo.Some("a"),
			NewContent:   mo.Some("b"),
			MetadataNote: none,
			PlainPatch:   none,
			Diagnostic:   none,
		},
		nil,
	)

	// Act across local, staged, unstaged, and commit layers.
	gotLocal, err := svc.Diff(ctx, target, root, path, gitops.DiffLayerLocal, none, none)
	require.NoError(t, err)
	gotStaged, err := svc.Diff(ctx, target, root, path, gitops.DiffLayerStaged, none, none)
	require.NoError(t, err)
	gotUnstaged, err := svc.Diff(ctx, target, root, path, gitops.DiffLayerUnstaged, none, none)
	require.NoError(t, err)
	gotCommit, err := svc.Diff(ctx, target, root, path, gitops.DiffLayerCommit, none, mo.Some("HEAD"))
	require.NoError(t, err)

	// Assert only the unstaged working-tree text section is editable and carries the derived SHA-256 hash.
	require.Len(t, gotLocal.Sections, 2)
	require.False(t, gotLocal.Sections[0].Editable)
	require.True(t, gotLocal.Sections[0].ContentHash.IsNone())
	require.True(t, gotLocal.Sections[1].Editable)
	require.Equal(t, mo.Some(hashV2), gotLocal.Sections[1].ContentHash)
	require.Len(t, gotStaged.Sections, 1)
	require.False(t, gotStaged.Sections[0].Editable)
	require.True(t, gotStaged.Sections[0].ContentHash.IsNone())
	require.Len(t, gotUnstaged.Sections, 1)
	require.True(t, gotUnstaged.Sections[0].Editable)
	require.Equal(t, mo.Some(hashV2), gotUnstaged.Sections[0].ContentHash)
	require.Len(t, gotCommit.Sections, 1)
	require.False(t, gotCommit.Sections[0].Editable)
	require.True(t, gotCommit.Sections[0].ContentHash.IsNone())
}

// TestSaveDiffFileAuthorizesCheckoutAndSaves verifies SaveDiffFile checks checkout authority before delegating writes.
func TestSaveDiffFileAuthorizesCheckoutAndSaves(t *testing.T) {
	t.Parallel()
	// Arrange a project worktree target and a mocked CheckoutFileSaver.
	ctx := t.Context()
	ctrl := gomock.NewController(t)
	files := NewMockReviewFiles(ctrl)
	bindings := NewMockWorkspaceCheckouts(ctrl)
	saver := NewMockCheckoutFileSaver(ctrl)
	svc := NewReviewer(files, nil, bindings, saver, mo.None[string]())

	target := web.ReviewTarget{
		Kind:       web.TargetKindProject,
		TaskID:     "",
		SessionID:  mo.None[string](),
		ProjectKey: "proj",
		WorktreeID: mo.Some("wt-1"),
	}
	owner := ReviewSelection{
		TaskID:     "",
		SessionID:  mo.None[string](),
		ProjectKey: mo.Some("proj"),
		WorktreeID: target.WorktreeID,
	}
	bindings.EXPECT().VerifyDiffRoot(ctx, owner, "/repo-wt1").Return(nil)
	bindings.EXPECT().VerifyDiffRoot(ctx, owner, "/wrong-root").Return(review.ErrStale)
	saver.EXPECT().SaveCheckoutFile(ctx, "/repo-wt1", "src/app.go", []byte("next\n"), "h0").Return(SavedFile{
		ContentHash: "h1",
		Size:        5,
	}, nil)

	// Act with matching root and then with a stale root.
	saved, err := svc.SaveDiffFile(ctx, web.SaveDiffFileCommand{
		Target:       target,
		ExpectedRoot: "/repo-wt1",
		Path:         "src/app.go",
		Content:      "next\n",
		ExpectedHash: "h0",
	})
	_, staleErr := svc.SaveDiffFile(ctx, web.SaveDiffFileCommand{
		Target:       target,
		ExpectedRoot: "/wrong-root",
		Path:         "src/app.go",
		Content:      "next\n",
		ExpectedHash: "h0",
	})

	// Assert authorized write returns hash/size while stale root fails before touching CheckoutFileSaver.
	require.NoError(t, err)
	require.Equal(t, web.SavedDiffFile{
		ContentHash: "h1",
		Size:        5,
	}, saved)
	require.ErrorIs(t, staleErr, review.ErrStale)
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
	files := NewMockReviewFiles(ctrl)
	git, bindings := NewMockGitInspector(ctrl), NewMockWorkspaceCheckouts(ctrl)
	reviewer := NewReviewer(files, git, bindings, nil, hostUser)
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
	bindings.EXPECT().
		SelectReviewOrigins(gomock.Any(), target.TaskID, target.SessionID).
		Return([]ReviewOrigin{origin}, 0, nil)
	bindings.EXPECT().ReviewWorktree(gomock.Any(), origin.PhysicalCWD).Return(info.Root, nil)
	bindings.EXPECT().InspectReviewCheckout(gomock.Any(), info.Root).Return(info, nil)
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
	owner := ReviewSelection{
		TaskID:     target.TaskID,
		SessionID:  target.SessionID,
		ProjectKey: mo.None[string](),
		WorktreeID: mo.None[string](),
	}
	bindings.EXPECT().
		ResolveReviewRoot(gomock.Any(), owner, mo.Some(info.Root)).
		Return(ReviewRoot{
			Path:       info.Root,
			ProjectKey: mo.None[string](),
			BaseRef:    mo.None[string](),
		}, nil)
	bindings.EXPECT().InspectReviewCheckout(gomock.Any(), info.Root).Return(info, nil)
	bindings.EXPECT().ResolveCheckoutBinding(gomock.Any(), info).Return(mo.Some("project"), base, nil)
	git.EXPECT().CommittedDiff(gomock.Any(), info.Root, missing.OrEmpty(), "local.go").
		Return(gitops.CommittedFile{}, review.ComparisonSection{}, gitops.ErrInvalidRef)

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
		bindings.EXPECT().
			ResolveReviewRoot(gomock.Any(), owner, mo.Some(info.Root)).
			Return(ReviewRoot{
				Path:       info.Root,
				ProjectKey: mo.None[string](),
				BaseRef:    mo.None[string](),
			}, nil)
		bindings.EXPECT().InspectReviewCheckout(gomock.Any(), info.Root).Return(info, nil)
		bindings.EXPECT().ResolveCheckoutBinding(gomock.Any(), info).Return(mo.Some("project"), base, nil)
		if tc.requested.IsNone() {
			git.EXPECT().InspectState(gomock.Any(), info.Root, tc.requested, base).Return(state, nil)
		}
		git.EXPECT().CommittedDiff(gomock.Any(), info.Root, tc.ref, "local.go").
			Return(gitops.CommittedFile{
				Path:       "local.go",
				OldPath:    mo.None[string](),
				Status:     "M",
				Added:      mo.None[int](),
				Removed:    mo.None[int](),
				Preview:    review.Text,
				Diagnostic: mo.None[string](),
			}, review.ComparisonSection{
				Layer:        "committed",
				Preview:      review.Text,
				Kind:         review.SectionText,
				OldName:      mo.None[string](),
				NewName:      mo.Some("local.go"),
				OldContent:   mo.None[string](),
				NewContent:   mo.Some(tc.ref),
				MetadataNote: mo.None[string](),
				PlainPatch:   mo.None[string](),
				Diagnostic:   mo.None[string](),
			}, nil)

		// Act by opening the committed diff with the requested selection.
		diff, diffErr := reviewer.Diff(t.Context(), target, info.Root, "local.go",
			gitops.DiffLayerCommitted, tc.requested, mo.None[string]())

		// Assert the section came from the selected comparison and stays read-only.
		require.NoError(t, diffErr)
		require.Len(t, diff.Sections, 1)
		require.Equal(t, mo.Some(tc.ref), diff.Sections[0].Section.NewContent)
		require.False(t, diff.Sections[0].Editable)
	}
}
