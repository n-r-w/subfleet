package webmonitor

import (
	"slices"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
)

// historyPositions contains the ascending unique cursors of one committed source stream.
type historyPositions []int64

// rank returns the ordinal of a cursor or the insertion point of an exclusive upper bound.
func (p historyPositions) rank(cursor int64) int {
	index, _ := slices.BinarySearch(p, cursor)
	return index
}

// seekOrdinal converts an exact source cursor to the existing ordinal coordinate.
func (p historyPositions) seekOrdinal(page web.TimelinePage) (mo.Option[int64], error) {
	cursor, around := page.AroundCursor.Get()
	if !around {
		return page.Seek, nil
	}
	index, found := slices.BinarySearch(p, cursor)
	if !found {
		return mo.None[int64](), web.ErrAnchorNotFound
	}
	return mo.Some(int64(index)), nil
}

// seekHistory locates the inclusive seed and budgets context on either side.
func (p historyPositions) seekHistory(index int64, limit int) (seed int64, before, after int) {
	if len(p) == 0 {
		return 0, 0, 0
	}
	rank := int(min(index, int64(len(p)-1)))
	const contextHalves = 2
	before = min(rank, max(limit/contextHalves, limit-(len(p)-rank)))
	return p[rank], before, limit - before
}

// position partitions the entire source stream, absorbing uncovered facts at exhausted visible edges.
func (p historyPositions) position(
	page web.TimelinePage, indices []int64, seed int64, hasBefore, hasAfter bool,
) web.HistoryPosition {
	var selected CursorSpan
	if len(indices) > 0 {
		selected = CursorSpan{
			First: p[indices[0]],
			Last:  p[indices[len(indices)-1]],
		}
	}
	return p.taskPosition(page, indices, selected, seed, hasBefore, hasAfter)
}

// taskPosition partitions ranks against the source interval before any body folding.
func (p historyPositions) taskPosition(
	page web.TimelinePage, indices []int64, selected CursorSpan, seed int64, hasBefore, hasAfter bool,
) web.HistoryPosition {
	total := int64(len(p))
	if selected.First == 0 {
		cut := p.emptyCut(page, seed)
		return web.HistoryPosition{
			Before:  cut,
			Within:  0,
			After:   total - cut,
			Indices: indices,
		}
	}
	first, end := int64(0), total
	if hasBefore {
		first = int64(p.rank(selected.First))
	}
	if hasAfter {
		end = int64(p.rank(selected.Last)) + 1
	}
	return web.HistoryPosition{
		Before:  first,
		Within:  end - first,
		After:   total - end,
		Indices: indices,
	}
}

// emptyCut locates the requested boundary when no visible content was emitted.
func (p historyPositions) emptyCut(page web.TimelinePage, seed int64) int64 {
	if before, ok := page.Before.Get(); ok {
		return int64(p.rank(before))
	}
	if after, ok := page.After.Get(); ok {
		index, found := slices.BinarySearch(p, after)
		if found {
			index++
		}
		return int64(index)
	}
	if page.Seek.IsSome() || page.AroundCursor.IsSome() {
		return int64(p.rank(seed))
	}
	return int64(len(p))
}

// seekRows selects around the inclusive seed and uses the nearer surviving anchor for a one-item request.
func seekRows[T any](
	positions historyPositions,
	seed int64,
	before, after int,
	selectRows func(bound int64, limit int, direction ScanDirection) ([]T, bool, error),
	cursor func(T) int64,
) ([]T, error) {
	if seed == 0 {
		return nil, nil
	}
	newer, _, err := selectRows(seed-1, after, Forward)
	if err != nil {
		return nil, err
	}
	if before == 0 && len(newer) != 0 && cursor(newer[0]) == seed {
		return newer, nil
	}
	olderLimit := before
	if len(newer) == 0 {
		olderLimit += after
	}
	older, _, err := selectRows(seed, max(olderLimit, 1), Backward)
	if err != nil {
		return nil, err
	}
	if before > 0 {
		if len(older) == 0 && len(newer) > 0 {
			rows, _, forwardErr := selectRows(seed-1, before+after, Forward)
			return rows, forwardErr
		}
		return append(older, newer...), nil
	}
	if len(newer) == 0 {
		return older, nil
	}
	if len(older) > 0 {
		rank := positions.rank(seed)
		if rank-positions.rank(cursor(older[len(older)-1])) < positions.rank(cursor(newer[0]))-rank {
			return older, nil
		}
	}
	return newer, nil
}
