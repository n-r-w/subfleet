package webmonitor

import (
	"context"
	"math"

	"github.com/n-r-w/subfleet/internal/controller/web"
)

// seekTaskWindow chooses nearby context, then closes both edges without treating the seed as a clip.
func seekTaskWindow(
	ctx context.Context, read SessionReadSnapshot, id string, positions historyPositions, seed int64, before, after int,
) (taskWindow, error) {
	batch := TaskBatch{
		ID:        id,
		Boundary:  0,
		Through:   math.MaxInt64,
		Limit:     historyPageSize,
		Direction: Forward,
		Evidence:  make(map[int64]AttemptEvidence),
	}
	selectRows := func(bound int64, limit int, direction ScanDirection) ([]taskWindowRow, bool, error) {
		batch.Boundary, batch.Direction = bound, direction
		// Seek and edge probes only need a destination-sized batch plus lookahead.
		batch.Limit = min(limit, historyPageSize-1) + 1
		return selectTaskRows(ctx, read, batch, limit)
	}
	rows, err := seekRows(positions, seed, before, after, selectRows, taskWindowRow.cursor)
	if err != nil || len(rows) == 0 {
		return taskWindow{}, err
	}
	span := CursorSpan{
		First: rows[0].cursor(),
		Last:  rows[len(rows)-1].cursor(),
	}
	spans, err := read.ReadTaskItemSpans(ctx, id)
	if err != nil {
		return taskWindow{}, err
	}
	closed := closeTaskSeekSpan(span, spans)
	// Reproject the continuous closed range so facts between the two selections are not dropped.
	if closed != span || (span.First < seed && span.Last >= seed) {
		batch.Through = closed.Last
		rows, _, err = selectRows(closed.First-1, math.MaxInt, Forward)
		batch.Through = math.MaxInt64
		if err != nil {
			return taskWindow{}, err
		}
	}
	_, hasBefore, err := selectRows(closed.First, 0, Backward)
	if err != nil {
		return taskWindow{}, err
	}
	_, hasAfter, err := selectRows(closed.Last, 0, Forward)
	if err != nil {
		return taskWindow{}, err
	}
	return taskWindow{
		rows:      rows,
		hasBefore: hasBefore,
		hasAfter:  hasAfter,
		position:  web.HistoryPosition{},
	}, nil
}

// closeTaskSeekSpan widens the range over every connected managed span touching it.
func closeTaskSeekSpan(window CursorSpan, spans []CursorSpan) CursorSpan {
	var cluster CursorSpan
	for _, span := range spans {
		if span.First <= cluster.Last {
			cluster.Last = max(cluster.Last, span.Last)
			continue
		}
		window = includeTaskSeekCluster(window, cluster)
		if window.Last < span.First {
			return window
		}
		cluster = span
	}
	return includeTaskSeekCluster(window, cluster)
}

// includeTaskSeekCluster widens the window only when an indivisible cluster intersects it.
func includeTaskSeekCluster(window, cluster CursorSpan) CursorSpan {
	if window.First <= cluster.Last && cluster.First <= window.Last {
		window.First = min(window.First, cluster.First)
		window.Last = max(window.Last, cluster.Last)
	}
	return window
}
