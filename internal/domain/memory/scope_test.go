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

	// Act and assert prose eligibility covers conversation messages and outcomes, excluding thinking and tools.
	for _, kind := range kinds {
		expectedProse := kind == BlockUser || kind == BlockAssistant || kind == BlockOutcome
		require.Equal(t, expectedProse, kind.IsProse())
	}
	require.False(t, BlockKind("unknown").IsProse())
	require.True(t, BlockFilterAll.HasProse())
	require.True(t, BlockFilterConversation.HasProse())
	require.False(t, BlockFilterThinking.HasProse())
	require.False(t, BlockFilterToolCall.HasProse())
	require.False(t, BlockFilterToolOutput.HasProse())
	require.False(t, BlockFilter("unknown").HasProse())

	// Act and assert multi-category search sets default to messages and split pools only when mixing prose and auxiliary.
	def, err := ParseSearchBlockSet(nil)
	require.NoError(t, err)
	require.Equal(t, DefaultSearchBlocks(), def)
	require.True(t, def.HasProse())
	require.False(t, def.HasAuxiliary())
	require.False(t, def.SplitsPools())
	for _, kind := range kinds {
		require.Equal(t, kind.IsProse(), def.Matches(kind))
	}

	mixed, err := ParseSearchBlockSet([]BlockFilter{
		BlockFilterConversation,
		BlockFilterToolOutput,
		BlockFilterToolOutput,
	})
	require.NoError(t, err)
	require.True(t, mixed.HasProse())
	require.True(t, mixed.HasAuxiliary())
	require.True(t, mixed.SplitsPools())
	require.True(t, mixed.Matches(BlockUser))
	require.True(t, mixed.Matches(BlockOutcome))
	require.True(t, mixed.Matches(BlockToolOutput))
	require.False(t, mixed.Matches(BlockThinking))
	require.False(t, mixed.Matches(BlockToolCall))

	auxOnly, err := ParseSearchBlockSet([]BlockFilter{BlockFilterThinking, BlockFilterToolCall})
	require.NoError(t, err)
	require.False(t, auxOnly.HasProse())
	require.True(t, auxOnly.HasAuxiliary())
	require.False(t, auxOnly.SplitsPools())
	require.True(t, auxOnly.Matches(BlockThinking))
	require.True(t, auxOnly.Matches(BlockToolCall))
	require.False(t, auxOnly.Matches(BlockUser))

	all := AllBlocks()
	require.True(t, all.SplitsPools())
	for _, kind := range kinds {
		require.True(t, all.Matches(kind))
	}

	// Act and assert explicit empty slices and retired or unknown category names are rejected.
	_, err = ParseSearchBlockSet([]BlockFilter{})
	require.ErrorIs(t, err, ErrInvalidQuery)
	_, err = ParseSearchBlockSet([]BlockFilter{BlockFilterAll})
	require.ErrorIs(t, err, ErrInvalidQuery)
	_, err = ParseSearchBlockSet([]BlockFilter{"unknown"})
	require.ErrorIs(t, err, ErrInvalidQuery)
}
