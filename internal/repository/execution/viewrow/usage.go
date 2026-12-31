package viewrow

import (
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// sessionUsageColumns holds nullable SQLite session usage columns for shared domain reconstruction.
type sessionUsageColumns struct {
	// totalTokens is the scanned cumulative total token count column.
	totalTokens mo.Option[int64]
	// inputTokens is the scanned cumulative input token count column.
	inputTokens mo.Option[int64]
	// outputTokens is the scanned cumulative output token count column.
	outputTokens mo.Option[int64]
	// cachedInputTokens is the scanned cumulative cached input token count column.
	cachedInputTokens mo.Option[int64]
	// costAmount is the scanned cumulative cost amount column.
	costAmount mo.Option[float64]
	// costCurrency is the scanned cumulative cost currency column.
	costCurrency mo.Option[string]
}

// sessionUsage reconstructs a validated cumulative SessionUsage snapshot from nullable columns.
func (c sessionUsageColumns) sessionUsage() mo.Option[execution.SessionUsage] {
	cost := mo.None[execution.SessionCost]()
	if amount, hasAmount := c.costAmount.Get(); hasAmount {
		if currency, hasCurrency := c.costCurrency.Get(); hasCurrency {
			candidate := execution.SessionCost{
				Amount:   amount,
				Currency: currency,
			}
			if candidate.Valid() {
				cost = mo.Some(candidate)
			}
		}
	}
	usage := execution.SessionUsage{
		TotalTokens:       c.totalTokens,
		InputTokens:       c.inputTokens,
		OutputTokens:      c.outputTokens,
		CachedInputTokens: c.cachedInputTokens,
		Cost:              cost,
	}
	return mo.TupleToOption(usage, usage.Valid())
}
