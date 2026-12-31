package execution

import "github.com/samber/mo"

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
