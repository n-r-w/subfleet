//go:build !integration

package mcp

import (
	"testing"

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
		Query:    "needle",
		TargetID: mo.None[string](),
		Limit:    0,
	}).Return(ScanResponse{
		TargetID:     "conversation",
		TotalMatches: 0,
		Truncated:    false,
		Hits:         nil,
	}, nil)
	m.orchestrators.EXPECT().ResolveManagedRoot(t.Context(), binding.Owner).Return("project", true, nil)
	actor.RootProjectExcluded = true
	m.catalog.EXPECT().MemoryAccess(actor).Return(memory.ScopeNone)

	// Act and assert the unchanged binding first finds its conversation and then loses access.
	request := mcpcontroller.ScanRequest{
		Query:    "needle",
		TargetID: mo.None[string](),
		Limit:    0,
	}
	got, err := m.service.Scan(t.Context(), caller, request)
	require.NoError(t, err)
	require.Equal(t, "conversation", got.TargetID)
	_, err = m.service.Scan(t.Context(), caller, request)
	require.ErrorIs(t, err, memory.ErrScopeDenied)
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
