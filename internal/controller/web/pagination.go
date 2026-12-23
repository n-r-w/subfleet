package web

import (
	"fmt"

	"github.com/samber/lo"
	"github.com/samber/mo"
)

// TimelinePage selects a cursor window; absent bounds select the live tail.
type TimelinePage struct {
	Before mo.Option[int64] // Exclusive upper bound.
	After  mo.Option[int64] // Exclusive lower bound; zero selects the head.
	Limit  int              // Target number of visible logical items.
}

// SessionQuery selects an individual session and its transcript window.
type SessionQuery struct {
	ID   string       // Global session identifier.
	Page TimelinePage // Requested transcript window.
}

// parseTimelinePage validates the shared REST pagination contract without conflating zero and omission.
func parseTimelinePage(before, after *int64, rawLimit *int) (page TimelinePage, invalid string) {
	limit := lo.FromPtrOr(rawLimit, defaultSessionsLimit)
	switch {
	case before != nil && after != nil:
		return TimelinePage{}, "before and after are mutually exclusive"
	case before != nil && *before < 1:
		return TimelinePage{}, "before must be positive"
	case after != nil && *after < 0:
		return TimelinePage{}, "after must be non-negative"
	case limit < minSessionsLimit || limit > maxSessionsLimit:
		return TimelinePage{}, fmt.Sprintf("limit must be between %d and %d", minSessionsLimit, maxSessionsLimit)
	}
	return TimelinePage{
		Before: mo.PointerToOption(before),
		After:  mo.PointerToOption(after),
		Limit:  limit,
	}, ""
}
