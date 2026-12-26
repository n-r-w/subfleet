//go:build !integration

package workbench

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/controller/web"
)

// TestMentionsSelectVerifiedBase covers default task and explicit member paths independently.
func TestMentionsSelectVerifiedBase(t *testing.T) {
	t.Parallel()
	// Arrange a verified registered task and an explicitly selected member in another directory.
	ctrl := gomock.NewController(t)
	tasks, origins, files := NewMockTaskDirectoryVerifier(ctrl), NewMockReviewOrigins(ctrl), NewMockReviewFiles(ctrl)
	reviewer := NewReviewer(origins, files, nil, tasks)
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
		TaskID:    "task",
		SessionID: mo.None[string](),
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
		TaskID:    "task",
		SessionID: mo.Some("member"),
	}, "")
	// Assert completion uses the member's checked origin, not the registered task base.
	require.NoError(t, err)
	require.Equal(t, "/member", member.BasePath)
	require.Empty(t, member.Items)
}
