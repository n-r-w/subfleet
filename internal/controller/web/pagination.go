package web

import (
	"fmt"

	"github.com/samber/lo"
	"github.com/samber/mo"
)

// TimelinePage selects a cursor or ordinal window; no position selects the live tail.
type TimelinePage struct {
	Before mo.Option[int64] // Exclusive upper bound.
	After  mo.Option[int64] // Exclusive lower bound; zero selects the head.
	Seek   mo.Option[int64] // Inclusive zero-based source rank.
	Limit  int              // Target number of visible logical items.
}

// HistoryPosition locates a page in the committed source stream, independently of visibility.
type HistoryPosition struct {
	Before  int64   // Source cursors preceding the window.
	Within  int64   // Source cursors covered by the window.
	After   int64   // Source cursors following the window.
	Indices []int64 // Source rank of each emitted activity in chronological order.
}

// SessionQuery selects an individual session and its transcript window.
type SessionQuery struct {
	ID   string       // Global session identifier.
	Page TimelinePage // Requested transcript window.
}

// parseTimelinePage validates the shared REST pagination contract without conflating zero and omission.
func parseTimelinePage(before, after, seek *int64, rawLimit *int) (page TimelinePage, invalid string) {
	limit := lo.FromPtrOr(rawLimit, defaultSessionsLimit)
	switch {
	case before != nil && after != nil:
		return TimelinePage{}, "before and after are mutually exclusive"
	case seek != nil && (before != nil || after != nil):
		return TimelinePage{}, "seek cannot be combined with before or after"
	case seek != nil && *seek < 0:
		return TimelinePage{}, "seek must be non-negative"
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
		Seek:   mo.PointerToOption(seek),
		Limit:  limit,
	}, ""
}
