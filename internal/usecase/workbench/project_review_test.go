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
			reviewer := NewReviewer(nil, files, nil, nil, NewMockGitInspector(ctrl), bindings)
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
				WorktreeID:   target.WorktreeID,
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
				_, err = reviewer.Changes(ctx, target, mo.None[string](), mo.None[string]())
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
