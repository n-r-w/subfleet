package webmonitor

import (
	"context"
	"math"
	"slices"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
	"github.com/n-r-w/subfleet/internal/pkg/subfleetmcp"
	"github.com/n-r-w/subfleet/internal/usecase/transcript"
)

// sessionPage carries the emitted window and exact visibility at both cursor edges.
type sessionPage struct {
	rows      []sessionWindowRow // Chronological rows after projection and hydration.
	hasBefore bool               // Earlier visible items exist.
	hasAfter  bool               // Later visible items exist.
}

// sessionPageReader reuses finalized intervals when probing both edges of one pinned read.
type sessionPageReader struct {
	read      SessionReadSnapshot        // Transaction-bound source of immutable facts.
	id        string                     // Inspected session.
	intervals []replayInterval           // Cursor-ordered disjoint replay ranges.
	projected map[int][]sessionWindowRow // Cache of intervals already replayed for this request.
}

// readSessionPage selects complete cursor groups before loading any independent point's body.
func readSessionPage(
	ctx context.Context, read SessionReadSnapshot, query web.SessionQuery, window *SessionWindow,
) (sessionPage, error) {
	r := sessionPageReader{
		read:      read,
		id:        query.ID,
		intervals: buildReplayIntervals(window.Prompts, window.Points),
		projected: make(map[int][]sessionWindowRow),
	}
	bound := query.Page.Before.OrElse(math.MaxInt64)
	direction := Backward
	if after, ok := query.Page.After.Get(); ok {
		direction, bound = Forward, after
	}
	rows, more, err := r.selectRows(ctx, bound, query.Page.Limit, direction)
	if err != nil {
		return sessionPage{}, err
	}
	page := sessionPage{
		rows:      rows,
		hasBefore: direction == Backward && more,
		hasAfter:  direction == Forward && more,
	}
	switch {
	case query.Page.Before.IsSome():
		edge := bound - 1
		if len(rows) != 0 {
			edge = rows[len(rows)-1].activity.Cursor
		}
		_, page.hasAfter, err = r.selectRows(ctx, edge, 0, Forward)
	case query.Page.After.OrEmpty() > 0:
		edge := bound
		if bound != math.MaxInt64 {
			edge++
		}
		if len(rows) != 0 {
			edge = rows[0].activity.Cursor
		}
		_, page.hasBefore, err = r.selectRows(ctx, edge, 0, Backward)
	}
	if err != nil {
		return sessionPage{}, err
	}
	return page, hydrateSessionPoints(ctx, read, page.rows)
}

// sessionCut tracks the last visible cursor and retains its zero-based slots as one group.
type sessionCut struct {
	rows   []sessionWindowRow // Rows in scan order, including eligible hidden markers.
	cursor int64              // Last visible cursor, which can still accept more slots.
	count  int                // Visible count including all slots of the current group.
	keep   int                // End of the last retained cursor group.
	limit  int                // Visible-item target; zero means probe only.
}

// add reports lookahead once a different visible cursor would exceed the target.
func (c *sessionCut) add(row *sessionWindowRow) bool {
	cursor := row.activity.Cursor
	if visibleSessionRow(row) {
		if c.limit == 0 || (c.count >= c.limit && cursor != c.cursor) {
			return true
		}
		c.rows = append(c.rows, *row)
		c.cursor = cursor
		c.count++
		c.keep = len(c.rows)
	} else if c.limit > 0 && row.entry.OrEmpty().Hidden {
		// Hidden markers are retained only within the visible cursor span.
		c.rows = append(c.rows, stripHiddenSessionRow(*row))
		if c.count > 0 && c.cursor == cursor {
			c.keep = len(c.rows)
		}
	}
	return false
}

// selectRows walks touched intervals only and stops at one visible lookahead.
func (r *sessionPageReader) selectRows(
	ctx context.Context, bound int64, limit int, direction ScanDirection,
) ([]sessionWindowRow, bool, error) {
	cut := sessionCut{
		rows:   nil,
		cursor: 0,
		count:  0,
		keep:   0,
		limit:  limit,
	}
	step, begin := 1, 0
	forward := direction == Forward
	if !forward {
		step, begin = -1, len(r.intervals)-1
	}
	for n := begin; n >= 0 && n < len(r.intervals); n += step {
		interval := &r.intervals[n]
		if !pastSessionBoundary(interval.cursor, bound, forward) {
			continue
		}
		projected, err := r.intervalRows(ctx, n)
		if err != nil {
			return nil, false, err
		}
		for k := range projected {
			i := k
			if !forward {
				i = len(projected) - 1 - k
			}
			row := &projected[i]
			cursor := row.activity.Cursor
			if pastSessionBoundary(CursorSpan{
				First: cursor,
				Last:  cursor,
			}, bound, forward) && cut.add(row) {
				return finishSessionCut(cut.rows[:cut.keep], forward), true, nil
			}
		}
	}
	return finishSessionCut(cut.rows[:cut.keep], forward), false, nil
}

// pastSessionBoundary reports whether any cursor in a span is strictly beyond the scan edge.
func pastSessionBoundary(span CursorSpan, bound int64, forward bool) bool {
	return (forward && span.Last > bound) || (!forward && span.First < bound)
}

// intervalRows reuses projected results on the opposite edge without decoding the interval twice.
func (r *sessionPageReader) intervalRows(ctx context.Context, i int) ([]sessionWindowRow, error) {
	if rows, ok := r.projected[i]; ok {
		return rows, nil
	}
	rows, err := replaySessionInterval(ctx, r.read, r.id, &r.intervals[i])
	if err == nil {
		r.projected[i] = rows
	}
	return rows, err
}

// finishSessionCut restores chronological order and drops hidden-only prefixes outside the visible boundaries.
func finishSessionCut(rows []sessionWindowRow, forward bool) []sessionWindowRow {
	if len(rows) == 0 {
		return nil
	}
	for i := range rows {
		if visibleSessionRow(&rows[i]) {
			for i > 0 && rows[i-1].activity.Cursor == rows[i].activity.Cursor {
				i--
			}
			rows = rows[i:]
			break
		}
	}
	if !forward {
		slices.Reverse(rows)
	}
	return rows
}

// stripHiddenSessionRow preserves stable identity and omits unrendered bodies and grant candidates.
func stripHiddenSessionRow(row sessionWindowRow) sessionWindowRow {
	entry := row.entry.OrEmpty()
	entry.Text, entry.Detail, entry.Subject, entry.Result = "", "", "", ""
	entry.ToolArgs, entry.SoleResult = nil, false
	entry.Workflow = mo.None[workflow.Event]()
	entry.WorkflowCall = mo.None[subfleetmcp.WorkflowCall]()
	entry.Subagent = mo.None[transcript.SubagentCall]()
	row.entry = mo.Some(entry)
	return row
}

// hydrateSessionPoints loads only the action and direct child bodies that will be emitted.
func hydrateSessionPoints(ctx context.Context, read SessionReadSnapshot, rows []sessionWindowRow) error {
	var ids []string
	for i := range rows {
		point, ok := rows[i].point.Get()
		if ok && point.Seq == 0 {
			ids = append(ids, point.ID)
		}
	}
	var byID map[string]delegation.Action
	var responses map[WaitTargetKey]string
	if len(ids) != 0 {
		actions, observed, err := read.ReadSessionActions(ctx, ids)
		if err != nil {
			return err
		}
		responses = observed
		byID = make(map[string]delegation.Action, len(actions))
		for i := range actions {
			byID[actions[i].ID] = actions[i]
		}
	}
	for i := range rows {
		row := &rows[i]
		point, ok := row.point.Get()
		if !ok {
			continue
		}
		if point.Seq != 0 {
			child, err := read.ReadChildSettlement(ctx, point.ID, point.Seq)
			if err != nil {
				return err
			}
			row.activity.ChildSettlement = mo.Some(web.ChildSettlement(child))
		} else if action, found := byID[point.ID]; found {
			row.activity.PromptNumber = action.CallerPrompt.OrEmpty()
			row.activity.Action = mo.Some(web.SessionAction{
				Action:          action,
				TargetResponses: sessionWaitResponses(action.Targets, responses),
			})
		}
	}
	return nil
}
