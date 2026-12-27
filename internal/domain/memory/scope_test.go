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

// TestBlockFilters verifies single-category filters, multi-category block sets, and prose eligibility.
func TestBlockFilters(t *testing.T) {
	t.Parallel()
	// Arrange allowed kinds and the selected kinds for each single-category filter.
	kinds := []BlockKind{BlockUser, BlockAssistant, BlockThinking, BlockToolCall, BlockToolOutput, BlockOutcome}
	filters := map[BlockFilter][]BlockKind{
		BlockFilterAll:          kinds,
		BlockFilterConversation: {BlockUser, BlockAssistant, BlockOutcome},
		BlockFilterThinking:     {BlockThinking},
		BlockFilterToolCall:     {BlockToolCall},
		BlockFilterToolOutput:   {BlockToolOutput},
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

	// Act by evaluating prose eligibility across all durable kinds.
	for _, kind := range kinds {
		expectedProse := kind == BlockUser || kind == BlockAssistant || kind == BlockOutcome
		// Assert only conversation messages and outcomes are embeddable prose.
		require.Equal(t, expectedProse, kind.IsProse())
	}
	require.False(t, BlockKind("unknown").IsProse())

	// Act by parsing nil, mixed, auxiliary-only, and all-category search sets.
	def, err := ParseSearchBlockSet(nil)
	mixed, mixedErr := ParseSearchBlockSet([]BlockFilter{
		BlockFilterConversation,
		BlockFilterToolOutput,
		BlockFilterToolOutput,
	})
	auxOnly, auxErr := ParseSearchBlockSet([]BlockFilter{BlockFilterThinking, BlockFilterToolCall})
	all, allErr := ParseSearchBlockSet([]BlockFilter{
		BlockFilterConversation,
		BlockFilterThinking,
		BlockFilterToolCall,
		BlockFilterToolOutput,
	})

	// Assert default admits only prose and pool splitting triggers only when mixing prose with auxiliary blocks.
	require.NoError(t, err)
	require.True(t, def.HasProse())
	require.False(t, def.SplitsPools())
	for _, kind := range kinds {
		require.Equal(t, kind.IsProse(), def.Matches(kind))
	}

	require.NoError(t, mixedErr)
	require.True(t, mixed.HasProse())
	require.True(t, mixed.SplitsPools())
	require.True(t, mixed.Matches(BlockUser))
	require.True(t, mixed.Matches(BlockOutcome))
	require.True(t, mixed.Matches(BlockToolOutput))
	require.False(t, mixed.Matches(BlockThinking))
	require.False(t, mixed.Matches(BlockToolCall))

	require.NoError(t, auxErr)
	require.False(t, auxOnly.HasProse())
	require.False(t, auxOnly.SplitsPools())
	require.True(t, auxOnly.Matches(BlockThinking))
	require.True(t, auxOnly.Matches(BlockToolCall))
	require.False(t, auxOnly.Matches(BlockUser))

	require.NoError(t, allErr)
	require.True(t, all.HasProse())
	require.True(t, all.SplitsPools())
	for _, kind := range kinds {
		require.True(t, all.Matches(kind))
	}

	// Act by parsing explicit empty slices and retired or unknown category names.
	_, emptyErr := ParseSearchBlockSet([]BlockFilter{})
	_, retiredErr := ParseSearchBlockSet([]BlockFilter{BlockFilterAll})
	_, unknownErr := ParseSearchBlockSet([]BlockFilter{"unknown"})

	// Assert invalid multi-category inputs fail with ErrInvalidQuery.
	require.ErrorIs(t, emptyErr, ErrInvalidQuery)
	require.ErrorIs(t, retiredErr, ErrInvalidQuery)
	require.ErrorIs(t, unknownErr, ErrInvalidQuery)
}
