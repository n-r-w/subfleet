//go:build !integration

package workbench

import (
	"testing"

	"github.com/n-r-w/subfleet/internal/domain/workspace"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/gitops"
	"github.com/n-r-w/subfleet/internal/domain/review"
)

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
			reviewer := NewReviewer(files, git, bindings, nil, tc.user)
			none := mo.None[string]()
			target := web.ReviewTarget{
				WorktreePath: mo.None[string](),
				Kind:         web.TargetKindProject,
				TaskID:       "",
				SessionID:    none,
				ProjectKey:   "project",
				WorktreeID:   none,
			}
			selected := ReviewRoot{
				Checkout:   mo.None[workspace.CheckoutInfo](),
				ProjectKey: mo.Some(target.ProjectKey),
				Path:       "/registered",
				BaseRef:    none,
			}
			owner := ReviewSelection{
				WorktreePath: mo.None[string](),
				TaskID:       "",
				SessionID:    none,
				ProjectKey:   mo.Some(target.ProjectKey),
				WorktreeID:   none,
			}
			bindings.EXPECT().ResolveReviewRoot(gomock.Any(), owner, none).Return(selected, nil)
			files.EXPECT().Status(gomock.Any(), selected.Path).Return(review.Status{}, nil)
			git.EXPECT().InspectState(gomock.Any(), selected.Path, none, none).
				Return(gitops.CheckoutState{}, review.ErrNotRepository)

			// Act through the shared review entry point with a project target.
			got, err := reviewer.Changes(t.Context(), target, none, none)

			// Assert the optional username survives the project projection.
			require.NoError(t, err)
			require.Equal(t, tc.user, got.HostUser)
		})
	}
}
