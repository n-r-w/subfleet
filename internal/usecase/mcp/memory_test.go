//go:build !integration

package mcp

import (
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	mcpcontroller "github.com/n-r-w/subfleet/internal/controller/mcp"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/memory"
)

// TestManagedMemoryRechecksProjectPolicy verifies each call resolves policy even with the same binding.
func TestManagedMemoryRechecksProjectPolicy(t *testing.T) {
	t.Parallel()
	// Arrange one binding and two successive project-policy reads.
	m := newTestMocks(t)
	binding := delegation.ManagedBinding{
		Owner:             "orch-1",
		Epoch:             1,
		AutomaticDelivery: false,
	}
	caller := mcpcontroller.Caller{
		Credentials: delegation.Credentials{},
		Binding:     mo.Some(binding),
		WaitPolicy:  delegation.WaitPolicy{},
	}
	actor := managedActor(binding)
	actor.ManagedRootID, actor.RootProjectKey = mo.Some(binding.Owner), "project"
	m.orchestrators.EXPECT().ResolveManagedRoot(t.Context(), binding.Owner).Return("project", false, nil)
	m.catalog.EXPECT().MemoryAccess(actor).Return(memory.ScopeAll)
	m.memory.EXPECT().Scan(t.Context(), CallerContext{
		ConversationKey:     binding.Owner,
		RootID:              binding.Owner,
		RootProjectKey:      "project",
		RootProjectExcluded: false,
		MaxScope:            memory.ScopeAll,
	}, ScanRequest{
		Offset:    0,
		BlockType: "",
		From:      mo.None[int64](),
		To:        mo.None[int64](),
		Query:     "needle",
		TargetID:  mo.None[string](),
		Limit:     0,
	}).Return(ScanResponse{
		HasMore:      true,
		TotalMatches: 2,
		Hits: []ScanHit{
			{
				SubagentTargetID: mo.Some(
					"mref_child",
				),
				Turn:      1,
				BlockType: memory.BlockToolCall,
				Timestamp: time.Time{},
				Snippet:   "needle",
			},
		},
	}, nil)
	m.orchestrators.EXPECT().ResolveManagedRoot(t.Context(), binding.Owner).Return("project", true, nil)
	actor.RootProjectExcluded = true
	m.catalog.EXPECT().MemoryAccess(actor).Return(memory.ScopeNone)

	// Act and assert the unchanged binding returns scan results and then loses access.
	request := mcpcontroller.ScanRequest{
		Offset:    0,
		BlockType: "",
		From:      mo.None[int64](),
		To:        mo.None[int64](),
		Query:     "needle",
		TargetID:  mo.None[string](),
		Limit:     0,
	}
	got, err := m.service.Scan(t.Context(), caller, request)
	require.NoError(t, err)
	require.Equal(t, 2, got.TotalMatches)
	require.True(t, got.HasMore)
	require.Len(t, got.Hits, 1)
	require.Equal(t, mo.Some("mref_child"), got.Hits[0].SubagentTargetID)
	_, err = m.service.Scan(t.Context(), caller, request)
	require.ErrorIs(t, err, memory.ErrScopeDenied)
}

// TestRecallMappingPreservesWorktreeProvenance checks independent branch and checkout metadata on hits.
func TestRecallMappingPreservesWorktreeProvenance(t *testing.T) {
	t.Parallel()
	// Arrange recall hits from a different active worktree, the same worktree, and a main checkout.
	const branch = "topic"
	sibling := RecallHit{
		Branch:        mo.Some(branch),
		OtherWorktree: true,
		TargetID:      "",
		Title:         "",
		Project:       mo.None[string](),
		Subagent:      mo.None[string](),
		Archived:      false,
		BlockType:     memory.BlockAssistant,
		Turn:          1,
		Timestamp:     time.Time{},
		Snippet:       "",
	}
	same := sibling
	same.OtherWorktree = false
	main := same
	main.Branch = mo.None[string]()

	// Act by projecting the recall response to the MCP controller contract.
	out := mapRecallResponse(RecallResponse{
		HasMore: false,
		Hits:    []RecallHit{sibling, same, main},
	})

	// Assert that a known branch does not depend on the caller being in another checkout.
	require.Len(t, out.Hits, 3)
	require.Equal(t, mo.Some(branch), out.Hits[0].Branch)
	require.True(t, out.Hits[0].OtherWorktree)
	require.Equal(t, mo.Some(branch), out.Hits[1].Branch)
	require.False(t, out.Hits[1].OtherWorktree)
	require.True(t, out.Hits[2].Branch.IsNone())
	require.False(t, out.Hits[2].OtherWorktree)
}

// TestDelegatedMemoryRequiresAcceptance checks discovery does not grant permission to invoke a tool.
func TestDelegatedMemoryRequiresAcceptance(t *testing.T) {
	t.Parallel()
	// Arrange a starting delegated session that has not accepted its first input.
	m := newTestMocks(t)
	id := mo.Some("sf-1")
	pending := delegation.PendingSession.WithDiagnostic("first input not accepted")
	m.orchestrators.EXPECT().Identify(t.Context(), id).Return(delegation.Identity{}, pending)
	caller := mcpcontroller.Caller{
		Credentials: delegation.Credentials{
			SessionID: id,
			Token:     "",
		},
		Binding:    mo.None[delegation.ManagedBinding](),
		WaitPolicy: delegation.WaitPolicy{},
	}

	// Act and assert that the original rejection is propagated without reading history.
	_, err := m.service.Sessions(t.Context(), caller, mcpcontroller.SessionsRequest{})
	require.ErrorIs(t, err, pending)
}
