package execution

import (
	"math"
	"strings"

	"github.com/samber/mo"
)

// ContextUsage estimates the current footprint, not cumulative session cost.
// UsedTokens is absent after compaction until the backend reports a fresh count.
type ContextUsage struct {
	UsedTokens  mo.Option[int64] // Tokens in the latest request when known.
	LimitTokens int64            // Active model's window size.
}

// Valid accepts empty, overfull, and cleared windows with a positive capacity.
func (u ContextUsage) Valid() bool {
	if u.LimitTokens <= 0 {
		return false
	}
	used, known := u.UsedTokens.Get()
	return !known || used >= 0
}

// Cleared drops the latest token count while preserving the known window capacity.
func (u ContextUsage) Cleared() ContextUsage {
	return ContextUsage{
		UsedTokens:  mo.None[int64](),
		LimitTokens: u.LimitTokens,
	}
}

// SessionCost holds cumulative backend-reported session spend and its currency or unit.
type SessionCost struct {
	Amount   float64 // Non-negative finite cumulative cost amount.
	Currency string  // Currency code or unit reported by the backend (for example, "USD" or "credits").
}

// Valid reports whether the cost amount is finite and non-negative with a non-empty currency.
func (c SessionCost) Valid() bool {
	return !math.IsNaN(c.Amount) && !math.IsInf(c.Amount, 0) && c.Amount >= 0 && strings.TrimSpace(c.Currency) != ""
}

// SessionUsage holds cumulative backend-reported token counts and cost for a conversation.
// Each metric field is independently optional; absent fields are unknown rather than zero.
type SessionUsage struct {
	TotalTokens       mo.Option[int64]       // Cumulative total tokens processed when reported.
	InputTokens       mo.Option[int64]       // Cumulative total input tokens (including cached input) when reported.
	OutputTokens      mo.Option[int64]       // Cumulative output tokens when reported.
	CachedInputTokens mo.Option[int64]       // Cumulative cached input read tokens when reported.
	Cost              mo.Option[SessionCost] // Cumulative session cost when reported.
}

// Valid reports whether at least one metric is present and every present token count and cost is valid.
func (u SessionUsage) Valid() bool {
	hasAny := false
	for _, count := range []mo.Option[int64]{
		u.TotalTokens, u.InputTokens, u.OutputTokens, u.CachedInputTokens,
	} {
		n, ok := count.Get()
		if !ok {
			continue
		}
		if n < 0 {
			return false
		}
		hasAny = true
	}
	if cost, ok := u.Cost.Get(); ok {
		if !cost.Valid() {
			return false
		}
		hasAny = true
	}
	return hasAny
}
