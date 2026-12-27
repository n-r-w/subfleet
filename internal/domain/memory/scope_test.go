//go:build !integration

package memory

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestScope verifies spellings and the complete ordered access matrix.
func TestScope(t *testing.T) {
	t.Parallel()
	// Arrange scopes in grant order.
	names := []string{"none", "current", "workspace", "all"}
	for granted, name := range names {
		// Act by parsing the scope and comparing every request.
		scope, err := ParseScope(name)
		// Assert the round trip and grant bounds.
		require.NoError(t, err)
		require.Equal(t, Scope(granted), scope)
		require.Equal(t, name, scope.String())
		for requested := range names {
			require.Equal(t, requested <= granted, scope.Allows(Scope(requested)))
			require.Equal(t, Scope(min(granted, requested)), scope.Clamp(Scope(requested)))
		}
	}

	// Act and assert that unknown scope values do not widen access.
	_, err := ParseScope("unknown")
	require.Error(t, err)
	invalid := Scope(255)
	require.Empty(t, invalid.String())
	require.False(t, invalid.Allows(ScopeCurrent))
	require.False(t, ScopeAll.Allows(invalid))
	require.Equal(t, ScopeNone, invalid.Clamp(ScopeCurrent))
	require.Equal(t, ScopeNone, ScopeAll.Clamp(invalid))
}

// TestBlockFilters verifies the retrieval category selection matrix and invalid filter rejection.
func TestBlockFilters(t *testing.T) {
	t.Parallel()
	// Arrange allowed kinds and the selected kinds for each filter.
	kinds := []BlockKind{BlockUser, BlockAssistant, BlockThinking, BlockToolCall, BlockToolOutput, BlockOutcome}
	filters := map[BlockFilter][]BlockKind{
		BlockFilterAll:          kinds,
		BlockFilterConversation: {BlockUser, BlockAssistant},
		BlockFilterThinking: {
			BlockThinking,
		},
		BlockFilterToolCall:   {BlockToolCall},
		BlockFilterToolOutput: {BlockToolOutput},
	}
	for filter, selected := range filters {
		// Act and assert filter parsing and matching.
		parsed, err := ParseBlockFilter(string(filter))
		require.NoError(t, err)
		require.Equal(t, filter, parsed)
		for _, kind := range kinds {
			require.Equal(t, slices.Contains(selected, kind), parsed.Matches(kind))
		}
	}
	// Act and assert invalid input is rejected rather than widening retrieval.
	_, err := ParseBlockFilter("outcome")
	require.ErrorIs(t, err, ErrInvalidQuery)
	require.False(t, BlockFilter("unknown").Matches(BlockUser))

	// Act and assert prose eligibility distinguishes conversation prose from tool traffic.
	for _, kind := range kinds {
		expectedProse := kind != BlockToolCall && kind != BlockToolOutput
		require.Equal(t, expectedProse, kind.IsProse())
	}
	require.False(t, BlockKind("unknown").IsProse())
	require.True(t, BlockFilterAll.HasProse())
	require.True(t, BlockFilterConversation.HasProse())
	require.True(t, BlockFilterThinking.HasProse())
	require.False(t, BlockFilterToolCall.HasProse())
	require.False(t, BlockFilterToolOutput.HasProse())
	require.False(t, BlockFilter("unknown").HasProse())
}
