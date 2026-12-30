package webmonitor

import (
	"context"
	"math"
)

// seekTaskWindow shares one budget around the exact seed and probes only outside the accepted interval.
func seekTaskWindow(
	ctx context.Context, read SessionReadSnapshot, id string, cut *taskCut, window *taskWindow,
	seed int64, before, after int,
) error {
	if seed == 0 {
		return nil
	}
	cut.include(seed, cut.tools, 0, math.MaxInt64)
	if _, err := selectTaskRows(ctx, read, id, cut, seed-1, after, Forward, false); err != nil {
		return err
	}
	if before > 0 {
		if _, err := selectTaskRows(ctx, read, id, cut, seed, before, Backward, false); err != nil {
			return err
		}
	}
	// An internal seed still needs the closest surviving visible context.
	if before == 0 && len(cut.rows) == 1 {
		if row, ok := cut.rows[seed]; ok && !visibleTaskRow(&row.activity) {
			if _, err := selectTaskRows(ctx, read, id, cut, seed, 1, Backward, false); err != nil {
				return err
			}
		}
	}
	var err error
	window.hasBefore, err = selectTaskRows(ctx, read, id, cut, cut.selected.First, 0, Backward, false)
	if err != nil {
		return err
	}
	window.hasAfter, err = selectTaskRows(ctx, read, id, cut, cut.selected.Last, 0, Forward, false)
	return err
}
