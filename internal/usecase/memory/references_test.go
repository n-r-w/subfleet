//go:build !integration

package memory

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/pkg/projection/transcript"
	"github.com/n-r-w/subfleet/internal/usecase/mcp"
)

// TestRetainedBlockReference reopens a second same-kind slot after more history and archival.
func TestRetainedBlockReference(t *testing.T) {
	t.Parallel()
	// Arrange two independent tool results sharing one durable activity cursor.
	store := NewMockHistorySource(gomock.NewController(t))
	root := testRoot("orch-1", "work")
	child := testConversation("sf-7", "work")
	child.RootID, child.ParentID = root.RootID, mo.Some(root.RootID)
	var source DelegatedConversation
	source.Conversation = child
	first := delegatedOutput(1, execution.ToolResult, "one", "first result")
	second := delegatedOutput(2, execution.ToolResult, "two", "second result")
	source.Events = []execution.HistoryEvent{first, second}
	position := transcript.SessionPosition{
		Cursor:     11,
		Settlement: mo.None[execution.Outcome](),
	}
	source.Positions = map[int64]transcript.SessionPosition{1: position, 2: position}
	read := ConversationRead{
		Key:         child.Key,
		After:       Watermark{},
		SettledOnly: true,
	}
	store.EXPECT().ResolveConversationIdentity(gomock.Any(), child.Key).Return(mo.Some(child), nil).Times(3)
	store.EXPECT().ResolveRootEligibility(gomock.Any(), root.RootID).Return(mo.Some(root), nil)
	store.EXPECT().ReadDelegatedConversation(gomock.Any(), read).Return(source, nil)
	service := New(nil, store, nil, nil, nil, enabledMemory())
	// Act by copying the second result from the session menu.
	refs, err := service.BlockReferences(t.Context(), memory.EncodeRef(child.Key, true), 11, 1)
	// Assert the result can be selected independently of the call.
	require.NoError(t, err)
	var req mcp.GetRequest
	for _, ref := range refs {
		if ref.Kind == memory.BlockToolOutput {
			req.TargetID = mo.Some(ref.Reference)
		}
	}
	require.True(t, req.TargetID.IsSome())

	// Arrange an archived root with a later turn and no search index.
	root.Archived = true
	later := delegatedOutput(3, execution.Text, "", "later")
	later.PromptNumber = 2
	source.Events = append(source.Events, later)
	source.Positions[3] = transcript.SessionPosition{
		Cursor:     12,
		Settlement: mo.None[execution.Outcome](),
	}
	store.EXPECT().ResolveRootEligibility(gomock.Any(), root.RootID).Return(mo.Some(root), nil).Times(2)
	store.EXPECT().ReadDelegatedConversation(gomock.Any(), read).Return(source, nil)
	caller := testCaller(root, memory.ScopeCurrent)
	// Act by reading the saved token through a new service.
	reopened := New(nil, store, nil, nil, nil, enabledMemory())
	out, err := reopened.Get(t.Context(), caller, req)
	// Assert the original position, timestamp and output survive replay.
	require.NoError(t, err)
	require.Equal(t, 2, out.TotalTurns)
	require.Len(t, out.Turns, 1)
	turn := out.Turns[0]
	require.EqualValues(t, 1, turn.Turn)
	require.Equal(t, second.CreatedAt, turn.Timestamp)
	require.Len(t, turn.Blocks, 1)
	require.Equal(t, memory.BlockToolOutput, turn.Blocks[0].BlockType)
	require.Equal(t, "second result", turn.Blocks[0].Text)
	// Arrange history retaining only the neighboring result.
	source.Events = []execution.HistoryEvent{first, later}
	store.EXPECT().ReadDelegatedConversation(gomock.Any(), read).Return(source, nil)
	// Act and assert that the missing slot fails instead of selecting the neighbor.
	_, err = reopened.Get(t.Context(), caller, req)
	require.ErrorIs(t, err, memory.ErrTargetNotFound)
}
