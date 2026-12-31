//go:build !integration

package execution

import (
	"math"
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

// TestSessionCostAndUsageValidation checks independent optional fields, zero values, and invalid numbers or currencies.
func TestSessionCostAndUsageValidation(t *testing.T) {
	t.Parallel()
	// Arrange valid cost and usage variants alongside invalid shapes.
	zeroCost := SessionCost{
		Amount:   0,
		Currency: "USD",
	}
	creditsCost := SessionCost{
		Amount:   1.25,
		Currency: "credits",
	}
	tokensOnly := SessionUsage{
		TotalTokens:       mo.Some(int64(0)),
		InputTokens:       mo.None[int64](),
		OutputTokens:      mo.None[int64](),
		CachedInputTokens: mo.None[int64](),
		Cost:              mo.None[SessionCost](),
	}
	costOnly := SessionUsage{
		TotalTokens:       mo.None[int64](),
		InputTokens:       mo.None[int64](),
		OutputTokens:      mo.None[int64](),
		CachedInputTokens: mo.None[int64](),
		Cost:              mo.Some(creditsCost),
	}
	full := SessionUsage{
		TotalTokens:       mo.Some(int64(500)),
		InputTokens:       mo.Some(int64(400)),
		OutputTokens:      mo.Some(int64(100)),
		CachedInputTokens: mo.Some(int64(150)),
		Cost:              mo.Some(zeroCost),
	}

	// Act and assert valid cost and usage snapshots are accepted.
	require.True(t, zeroCost.Valid())
	require.True(t, creditsCost.Valid())
	require.True(t, tokensOnly.Valid())
	require.True(t, costOnly.Valid())
	require.True(t, full.Valid())

	// Assert invalid costs (negative, NaN, Inf, blank currency) are rejected.
	for _, invalidCost := range []SessionCost{
		{Amount: -0.01, Currency: "USD"},
		{Amount: math.NaN(), Currency: "USD"},
		{Amount: math.Inf(1), Currency: "USD"},
		{Amount: math.Inf(-1), Currency: "USD"},
		{Amount: 0.5, Currency: ""},
		{Amount: 0.5, Currency: "   "},
	} {
		require.False(t, invalidCost.Valid())
		require.False(t, (SessionUsage{
			TotalTokens:       mo.Some(int64(10)),
			InputTokens:       mo.None[int64](),
			OutputTokens:      mo.None[int64](),
			CachedInputTokens: mo.None[int64](),
			Cost:              mo.Some(invalidCost),
		}).Valid())
	}

	// Assert empty usage and any negative token field are rejected.
	require.False(t, (SessionUsage{
		TotalTokens:       mo.None[int64](),
		InputTokens:       mo.None[int64](),
		OutputTokens:      mo.None[int64](),
		CachedInputTokens: mo.None[int64](),
		Cost:              mo.None[SessionCost](),
	}).Valid())
	for _, invalidUsage := range []SessionUsage{
		{
			TotalTokens:       mo.Some(int64(-1)),
			InputTokens:       mo.None[int64](),
			OutputTokens:      mo.None[int64](),
			CachedInputTokens: mo.None[int64](),
			Cost:              mo.None[SessionCost](),
		},
		{
			TotalTokens:       mo.None[int64](),
			InputTokens:       mo.Some(int64(-1)),
			OutputTokens:      mo.None[int64](),
			CachedInputTokens: mo.None[int64](),
			Cost:              mo.None[SessionCost](),
		},
		{
			TotalTokens:       mo.None[int64](),
			InputTokens:       mo.None[int64](),
			OutputTokens:      mo.Some(int64(-1)),
			CachedInputTokens: mo.None[int64](),
			Cost:              mo.None[SessionCost](),
		},
		{
			TotalTokens:       mo.None[int64](),
			InputTokens:       mo.None[int64](),
			OutputTokens:      mo.None[int64](),
			CachedInputTokens: mo.Some(int64(-1)),
			Cost:              mo.None[SessionCost](),
		},
	} {
		require.False(t, invalidUsage.Valid())
	}
}
