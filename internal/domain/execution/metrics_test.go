//go:build !integration

package execution

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
)

// TestContextUsageValidationAndClear checks valid known, zero, overfull, cleared, and invalid context snapshots.
func TestContextUsageValidationAndClear(t *testing.T) {
	t.Parallel()
	// Arrange valid known, zero, overfull, and post-compaction cleared snapshots alongside invalid shapes.
	known := ContextUsage{
		UsedTokens:  mo.Some(int64(72000)),
		LimitTokens: 100000,
	}
	zero := ContextUsage{
		UsedTokens:  mo.Some(int64(0)),
		LimitTokens: 100000,
	}
	overfull := ContextUsage{
		UsedTokens:  mo.Some(int64(105000)),
		LimitTokens: 100000,
	}
	cleared := known.Cleared()

	// Act and assert valid snapshots preserve capacity while cleared drops only used tokens.
	require.True(t, known.Valid())
	require.True(t, zero.Valid())
	require.True(t, overfull.Valid())
	require.True(t, cleared.Valid())
	require.True(t, cleared.UsedTokens.IsNone())
	require.EqualValues(t, 100000, cleared.LimitTokens)
	require.False(t, (ContextUsage{
		UsedTokens:  mo.Some(int64(-1)),
		LimitTokens: 100000,
	}).Valid())
	require.False(t, (ContextUsage{
		UsedTokens:  mo.None[int64](),
		LimitTokens: 0,
	}).Valid())
	require.False(t, (ContextUsage{
		UsedTokens:  mo.Some(int64(0)),
		LimitTokens: 0,
	}).Valid())
	require.False(t, (ContextUsage{
		UsedTokens:  mo.Some(int64(10)),
		LimitTokens: -100,
	}).Valid())
}
