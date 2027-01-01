//go:build !integration

package memory

import (
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
)

// TestAgentWorktreeProvenance checks the four memory views and lazy caller checkout reads.
func TestAgentWorktreeProvenance(t *testing.T) {
	t.Parallel()
	const (
		mainCheckout = "/main"
		worktreeA    = "/wt-a"
		worktreeB    = "/wt-b"
	)
	for _, tc := range []struct {
		name         string
		callerPath   string
		targetPath   string
		branch       mo.Option[string]
		active       bool
		callerListed bool
		other        bool
	}{
		{
			name: "active sibling", callerPath: worktreeA, targetPath: worktreeB,
			branch: mo.Some("topic-b"), active: true, callerListed: false, other: true,
		},
		{
			name: "main to active", callerPath: mainCheckout, targetPath: worktreeA,
			branch: mo.Some("topic-a"), active: true, callerListed: true, other: true,
		},
		{
			name: "same checkout", callerPath: worktreeA, targetPath: worktreeA,
			branch: mo.Some("topic-a"), active: true, callerListed: true, other: false,
		},
		{
			name: "removed", callerPath: mainCheckout, targetPath: worktreeA,
			branch: mo.Some("old"), active: false, callerListed: false, other: false,
		},
		{
			name: "main target", callerPath: worktreeA, targetPath: mainCheckout,
			branch: mo.None[string](), active: false, callerListed: false, other: false,
		},
		{
			name: "unknown caller path", callerPath: "", targetPath: worktreeA,
			branch: mo.Some("topic-a"), active: true, callerListed: true, other: false,
		},
		{
			name: "unknown target path", callerPath: worktreeA, targetPath: "",
			branch: mo.None[string](), active: true, callerListed: false, other: false,
		},
		{
			name: "active without branch", callerPath: mainCheckout, targetPath: worktreeA,
			branch: mo.None[string](), active: true, callerListed: false, other: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange one matching target and a caller whose checkout may already be available.
			ctx := t.Context()
			source := NewMockHistorySource(gomock.NewController(t))
			service := New(nil, source, nil, nil, nil, enabledMemory())
			self := testRoot("orch-1", "work")
			self.CheckoutPath = tc.callerPath
			root := testRoot("orch-2", self.ProjectKey)
			root.CheckoutPath, root.Branch, root.WorktreeActive = tc.targetPath, tc.branch, tc.active
			caller := testCaller(self, memory.ScopeWorkspace)
			target := testConversation(root.RootID, root.ProjectKey)
			ref := mo.Some(memory.EncodeRef(target.Key, false))
			roots := map[string]RootEligibility{root.RootID: root}
			page := []SessionSummary{{Root: root, OpeningPrompt: "", Turns: 1}}
			if tc.callerListed {
				roots[self.RootID] = self
				page = append(page, SessionSummary{
					Root:          self,
					OpeningPrompt: "",
					Turns:         0,
				})
			}
			if tc.active && tc.targetPath != "" {
				reads := 2 // Get and Sketch each need the caller.
				if !tc.callerListed {
					reads += 2 // Recall and Sessions reuse caller metadata when present.
				}
				source.EXPECT().
					ResolveRootEligibility(gomock.Any(), self.RootID).
					Return(mo.Some(self), nil).
					Times(reads)
			}
			source.EXPECT().ResolveRootEligibility(gomock.Any(), root.RootID).Return(mo.Some(root), nil).Times(2)
			source.EXPECT().ResolveConversationIdentity(gomock.Any(), target.Key).Return(mo.Some(target), nil).Times(2)
			source.EXPECT().ResolveEligibleConversations(gomock.Any(), gomock.Any()).Return(EligibleConversations{
				Watermarks:              nil,
				Conversations:           []Conversation{target},
				Roots:                   roots,
				ExcludedProjectsOmitted: false,
			}, nil)
			source.EXPECT().ListSessionsPage(gomock.Any(), gomock.Any()).Return(SessionsPage{
				Sessions: page,
				HasMore:  false,
			}, nil)
			const query = "[.*]"
			item := testItem(1, execution.EventKind(execution.Text), "text", "answer "+query)
			source.EXPECT().ReadManagedConversation(gomock.Any(), ConversationRead{
				Key:         target.Key,
				After:       Watermark{},
				SettledOnly: true,
			}).Return(ManagedConversation{
				Conversation:     target,
				Watermark:        Watermark{},
				ChildSettlements: nil,
				Attempts:         []ManagedAttempt{testAttempt(1, item)},
			}, nil).Times(4)

			// Act by recalling the target within the workspace.
			recall, err := service.Recall(ctx, caller, mcp.RecallRequest{
				TargetID:       mo.None[string](),
				ExcludeCurrent: false,
				Query:          query,
				Scope:          mo.None[memory.Scope](),
				BlockTypes:     nil,
				Subagent:       mo.None[string](),
				Since:          mo.None[time.Time](),
				Until:          mo.None[time.Time](),
				Limit:          0,
			})
			require.NoError(t, err)
			// Assert the matching hit has the expected provenance.
			require.Len(t, recall.Hits, 1)
			assert.Equal(t, tc.branch, recall.Hits[0].Branch)
			assert.Equal(t, tc.other, recall.Hits[0].OtherWorktree)

			// Act by listing the workspace sessions.
			sessions, err := service.Sessions(ctx, caller, mcp.SessionsRequest{})
			require.NoError(t, err)
			// Assert the page is unchanged apart from the added provenance.
			require.Len(t, sessions.Sessions, len(page))
			assert.Equal(t, tc.branch, sessions.Sessions[0].Branch)
			assert.Equal(t, tc.other, sessions.Sessions[0].OtherWorktree)

			// Act by reading the recalled target directly.
			get, err := service.Get(ctx, caller, mcp.GetRequest{
				TargetID:  ref,
				From:      mo.None[int64](),
				To:        mo.None[int64](),
				Tail:      mo.None[int64](),
				Cursor:    mo.None[string](),
				BlockType: "",
				MaxChars:  0,
			})
			require.NoError(t, err)
			// Assert Get carries provenance for the recalled target.
			assert.Equal(t, tc.branch, get.Branch)
			assert.Equal(t, tc.other, get.OtherWorktree)
			// Act by sketching the same target.
			sketch, err := service.Sketch(ctx, caller, mcp.SketchRequest{
				TargetID: ref,
				MaxChars: 0,
			})
			require.NoError(t, err)
			// Assert Sketch reports the same provenance.
			assert.Equal(t, tc.branch, sketch.Branch)
			assert.Equal(t, tc.other, sketch.OtherWorktree)
		})
	}
}
