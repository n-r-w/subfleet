package webmonitor

import (
	"context"
	"math"
	"slices"
	"strings"

	"github.com/samber/lo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// taskWindowRow retains file-resolution context without granting access to probe rows.
type taskWindowRow struct {
	activity web.TaskActivity // Projected item and correlation outcome.
	cwd      string           // Durable working directory for managed paths.
}

// cursor returns the source position of the projected fact.
func (r taskWindowRow) cursor() int64 { return r.activity.Cursor }

// taskWindow carries selected raw facts and directional visibility at its edges.
type taskWindow struct {
	rows      []taskWindowRow     // Chronological emitted facts.
	hasBefore bool                // At least one earlier visible item exists.
	hasAfter  bool                // At least one later visible item exists.
	position  web.HistoryPosition // Source positions of the emitted facts and edges.
}

// taskItemKey distinguishes folded managed items, verified invocations, and standalone events.
type taskItemKey struct {
	attempt int64  // Owning managed attempt (zero for standalone rows).
	id      string // Tool, managed, or journal identifier.
	tool    bool   // Tool identity uses the driver tool ID rather than the managed item ID.
	cursor  int64  // Standalone identity when no durable folding key applies.
}

// taskKey follows the existing task replay identities for paired facts and standalone events.
func taskKey(row *web.TaskActivity) taskItemKey {
	fact := row.Chat.OrEmpty()
	if fact.ToolID != "" &&
		(row.Kind == execution.EventKind(execution.ToolCall) || row.Kind == execution.EventKind(execution.ToolResult)) {
		return taskItemKey{
			attempt: fact.AttemptID,
			id:      fact.ToolID,
			tool:    true,
			cursor:  0,
		}
	}
	if action, ok := row.Action.Get(); ok {
		return taskItemKey{
			attempt: 0,
			id:      action.ID,
			tool:    false,
			cursor:  0,
		}
	}
	if fact.ID != "" && fact.AttemptID != 0 && fact.CallID == "" &&
		(row.Kind != execution.TurnFinished || fact.Text != "") {
		return taskItemKey{
			attempt: fact.AttemptID,
			id:      fact.ID,
			tool:    false,
			cursor:  0,
		}
	}
	return taskItemKey{
		attempt: 0,
		id:      "",
		tool:    false,
		cursor:  row.Cursor,
	}
}

// visibleTaskRow suppresses correlation echoes, internal lifecycle events, and empty reasoning fragments.
func visibleTaskRow(row *web.TaskActivity) bool {
	if row.Hidden {
		return false
	}
	// Match the task timeline client's INTERNAL_LIFECYCLE_KINDS filter so edge flags and limits count visible items.
	switch row.Kind {
	case execution.BackendBound,
		execution.CheckpointSaved,
		execution.InterruptIntent,
		execution.LaunchBound,
		execution.ObservationLost,
		execution.RuntimeBound,
		execution.RuntimeReleased,
		execution.SessionSuspended:
		return false
	case execution.SessionCreated,
		execution.InputSent,
		execution.TurnAccepted,
		execution.Output,
		execution.TurnFinished,
		execution.SteeringFailed,
		execution.InputQueued,
		execution.TurnSteered,
		execution.ProcessExited,
		execution.SubmissionFailed,
		execution.RuntimeCleanupBlocked,
		execution.RuntimeReleaseFailed,
		execution.WorkflowEvent:
		return true
	default:
	}
	if row.Kind != execution.EventKind(execution.Thinking) {
		return true
	}
	fact := row.Chat.OrEmpty()
	return strings.TrimSpace(fact.Text) != "" || fact.Diagnostic != "" || fact.Tool != "" ||
		fact.ToolSubject != "" || len(fact.ToolArgs) != 0 || fact.ToolFailed
}

// readTaskWindow selects a page and probes its opposite edge inside one pinned snapshot.
func readTaskWindow(ctx context.Context, read SessionReadSnapshot, q web.TaskQuery) (taskWindow, error) {
	cursors, err := read.ReadTaskCursors(ctx, q.ID)
	if err != nil {
		return taskWindow{}, err
	}
	positions := historyPositions(cursors)
	var window taskWindow
	var seed int64
	ordinal, err := positions.seekOrdinal(q.Page)
	if err != nil {
		return taskWindow{}, err
	}
	if seek, ok := ordinal.Get(); ok {
		var before, after int
		seed, before, after = positions.seekHistory(seek, q.Page.Limit)
		window, err = seekTaskWindow(ctx, read, q.ID, positions, seed, before, after)
	} else {
		window, err = readTaskCursorWindow(ctx, read, q)
	}
	if err != nil {
		return taskWindow{}, err
	}
	indices := lo.Map(window.rows, func(row taskWindowRow, _ int) int64 { return int64(positions.rank(row.cursor())) })
	window.position = positions.position(q.Page, indices, seed, window.hasBefore, window.hasAfter)
	return window, nil
}

// readTaskCursorWindow preserves exclusive clipping for ordinary cursor pagination.
func readTaskCursorWindow(ctx context.Context, read SessionReadSnapshot, q web.TaskQuery) (taskWindow, error) {
	boundary := q.Page.Before.OrElse(math.MaxInt64)
	direction := Backward
	if after, ok := q.Page.After.Get(); ok {
		boundary, direction = after, Forward
	}
	batch := TaskBatch{
		ID:        q.ID,
		Boundary:  boundary,
		Through:   math.MaxInt64,
		Limit:     historyPageSize,
		Direction: direction,
		Evidence:  make(map[int64]AttemptEvidence),
	}
	rows, more, err := selectTaskRows(ctx, read, batch, q.Page.Limit)
	if err != nil {
		return taskWindow{}, err
	}
	window := taskWindow{
		rows:      rows,
		hasBefore: direction == Backward && more,
		hasAfter:  direction == Forward && more,
		position:  web.HistoryPosition{},
	}
	switch {
	case q.Page.Before.IsSome():
		batch.Boundary, batch.Direction = boundary-1, Forward
		if len(rows) != 0 {
			batch.Boundary = rows[len(rows)-1].activity.Cursor
		}
		_, window.hasAfter, err = selectTaskRows(ctx, read, batch, 0)
	case q.Page.After.OrEmpty() > 0:
		batch.Boundary, batch.Direction = boundary, Backward
		if boundary < math.MaxInt64 {
			batch.Boundary++
		}
		if len(rows) != 0 {
			batch.Boundary = rows[0].activity.Cursor
		}
		_, window.hasBefore, err = selectTaskRows(ctx, read, batch, 0)
	}
	return window, err
}

// taskCut accumulates a contiguous cluster until the next complete logical item would exceed the target.
type taskCut struct {
	seen    map[taskItemKey]struct{} // Logical items already counted.
	span    CursorSpan               // Complete selected cursor range.
	bound   int64                    // Immutable requested edge.
	limit   int                      // Target logical count, or zero for a probe.
	forward bool                     // True when scanning in ascending cursor order.
}

// lookahead tests whether a visible fact belongs outside the completed selection.
func (c *taskCut) lookahead(cursor int64) bool {
	past := (c.forward && cursor > c.span.Last) || (!c.forward && cursor < c.span.First)
	return c.limit == 0 || (len(c.seen) >= c.limit && past)
}

// include extends the active cluster to the item's remaining span within the caller's bound.
func (c *taskCut) include(ctx context.Context, read SessionReadSnapshot, task string, row *web.TaskActivity) error {
	key := taskKey(row)
	if _, ok := c.seen[key]; ok {
		return nil
	}
	c.seen[key] = struct{}{}
	item := CursorSpan{
		First: row.Cursor,
		Last:  row.Cursor,
	}
	if key.attempt != 0 {
		span, err := read.TaskItemSpan(ctx, task, key.attempt, key.id, key.tool)
		if err != nil {
			return err
		}
		if span.First != 0 {
			item = span
		}
	}
	if c.forward {
		item.First = max(item.First, c.bound+1)
	} else {
		item.Last = min(item.Last, c.bound-1)
	}
	if c.span.First == 0 {
		c.span = item
	} else {
		c.span.First, c.span.Last = min(c.span.First, item.First), max(c.span.Last, item.Last)
	}
	return nil
}

// selectTaskRows closes every overlapping cursor span before stopping at a distinct visible lookahead.
// A zero limit probes visibility only, without selecting or hydrating any rows.
func selectTaskRows(
	ctx context.Context,
	read SessionReadSnapshot,
	batch TaskBatch,
	limit int,
) ([]taskWindowRow, bool, error) {
	cut := taskCut{
		seen:    make(map[taskItemKey]struct{}),
		span:    CursorSpan{},
		bound:   batch.Boundary,
		limit:   limit,
		forward: batch.Direction == Forward,
	}
	var rows []taskWindowRow
	for {
		page, err := read.ReadTaskBatch(ctx, batch)
		if err != nil {
			return nil, false, err
		}
		if len(page.Rows) == 0 {
			return finishTaskCut(rows, &cut), false, nil
		}
		projected, _ := projectTaskPage(page)
		if !cut.forward {
			slices.Reverse(projected)
			slices.Reverse(page.Rows)
		}
		for i := range projected {
			row := &projected[i]
			if visibleTaskRow(row) {
				if cut.lookahead(row.Cursor) {
					return finishTaskCut(rows, &cut), true, nil
				}
				if includeErr := cut.include(ctx, read, batch.ID, row); includeErr != nil {
					return nil, false, includeErr
				}
			}
			if limit > 0 && !row.Hidden {
				rows = append(rows, taskWindowRow{
					activity: *row,
					cwd:      page.Rows[i].ManagedCWD,
				})
			}
		}
		if !page.More {
			return finishTaskCut(rows, &cut), false, nil
		}
		batch.Boundary = projected[len(projected)-1].Cursor
	}
}

// finishTaskCut drops non-visible facts outside the selected span and restores chronological order.
func finishTaskCut(rows []taskWindowRow, cut *taskCut) []taskWindowRow {
	rows = slices.DeleteFunc(rows, func(row taskWindowRow) bool {
		return row.activity.Cursor < cut.span.First || row.activity.Cursor > cut.span.Last
	})
	if !cut.forward {
		slices.Reverse(rows)
	}
	return rows
}
