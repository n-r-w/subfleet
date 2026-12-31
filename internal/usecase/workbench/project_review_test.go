//go:build !integration

package workbench

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/review"
	gitopsuc "github.com/n-r-w/subfleet/internal/usecase/gitops"
)

// TestProjectReviewRejectsRedirectedGitRoot rejects a registered checkout before any Git read or mutation is admitted.
func TestProjectReviewRejectsRedirectedGitRoot(t *testing.T) {
	t.Parallel()
	for _, operation := range []string{"Changes", "Diff", "AuthorizeCheckout"} {
		t.Run(operation, func(t *testing.T) {
			t.Parallel()
			// Arrange a single successful registry lookup whose live Git top level has moved.
			ctrl := gomock.NewController(t)
			files, bindings := NewMockReviewFiles(ctrl), NewMockWorkspaceCheckouts(ctrl)
			reviewer := NewReviewer(nil, files, nil, nil, NewMockGitInspector(ctrl), bindings, nil, mo.None[string]())
			ctx := t.Context()
			target := web.ReviewTarget{
				Kind:       web.TargetKindProject,
				TaskID:     "",
				SessionID:  mo.None[string](),
				ProjectKey: "project",
				WorktreeID: mo.None[string](),
			}
			selected := ProjectCheckout{
				ProjectKey:   target.ProjectKey,
				PhysicalCWD:  "/registered",
				GitCommonDir: mo.Some("/registered/.git"),
				BaseRef:      mo.None[string](),
			}
			gomock.InOrder(
				bindings.EXPECT().
					ResolveProjectCheckout(gomock.Any(), target.ProjectKey, target.WorktreeID).
					Return(selected, nil),
				files.EXPECT().Worktree(gomock.Any(), selected.PhysicalCWD).Return("/redirected", nil),
			)

			// Act on the originally registered path, not the redirected location.
			var err error
			switch operation {
			case "Changes":
				_, err = reviewer.Changes(ctx, target, mo.None[string](), mo.None[string](), false)
			case "Diff":
				_, err = reviewer.Diff(ctx, target, selected.PhysicalCWD, "tracked.txt", gitops.DiffLayerLocal,
					mo.None[string](), mo.None[string]())
			case "AuthorizeCheckout":
				_, err = reviewer.AuthorizeCheckout(ctx, gitopsuc.CheckoutAuthTarget{
					TaskID:       mo.None[string](),
					SessionID:    target.SessionID,
					ProjectKey:   mo.Some(target.ProjectKey),
					WorktreeID:   target.WorktreeID,
					ExpectedRoot: selected.PhysicalCWD,
				})
			}

			// Assert stale is returned without requesting status, history, a patch, or authorization for mutation.
			require.ErrorIs(t, err, review.ErrStale)
		})
	}
}

// TestProjectChangesHostUser verifies project-only reviews report the optional daemon username.
func TestProjectChangesHostUser(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		user mo.Option[string]
	}{
		{"known username", mo.Some("daemon-user")},
		{"unknown username", mo.None[string]()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange a verified registered checkout and its local status.
			ctrl := gomock.NewController(t)
			files, bindings, git := NewMockReviewFiles(ctrl), NewMockWorkspaceCheckouts(ctrl), NewMockGitInspector(ctrl)
			reviewer := NewReviewer(nil, files, nil, nil, git, bindings, nil, tc.user)
			none := mo.None[string]()
			target := web.ReviewTarget{
				Kind:       web.TargetKindProject,
				TaskID:     "",
				SessionID:  none,
				ProjectKey: "project",
				WorktreeID: none,
			}
			selected := ProjectCheckout{
				ProjectKey:   target.ProjectKey,
				PhysicalCWD:  "/registered",
				GitCommonDir: mo.Some("/registered/.git"),
				BaseRef:      none,
			}
			bindings.EXPECT().ResolveProjectCheckout(gomock.Any(), target.ProjectKey, none).Return(selected, nil)
			files.EXPECT().Worktree(gomock.Any(), selected.PhysicalCWD).Return(selected.PhysicalCWD, nil)
			files.EXPECT().Status(gomock.Any(), selected.PhysicalCWD).Return(review.Status{}, nil)
			git.EXPECT().InspectState(gomock.Any(), selected.PhysicalCWD, none, none).
				Return(gitops.CheckoutState{}, review.ErrNotRepository)

			// Act through the shared review entry point with a project target.
			got, err := reviewer.Changes(t.Context(), target, none, none, false)

			// Assert the optional username survives the project projection.
			require.NoError(t, err)
			require.Equal(t, tc.user, got.HostUser)
		})
	}
}
