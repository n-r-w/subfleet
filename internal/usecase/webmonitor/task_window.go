package webmonitor

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// Task history limits cap selection width and discount one contiguous run of intermediate steps.
const (
	maxSummaryRawRows  = 250
	maxFoldedRunCredit = 60
)

// taskWindowRow retains file-resolution and keyed tool coverage until the selected interval is known.
type taskWindowRow struct {
	activity  web.TaskActivity // Projected item and correlation outcome.
	cwd       string           // Durable working directory for managed paths.
	toolFirst int64            // First committed fact of a keyed tool.
	toolLast  int64            // Last committed fact of a keyed tool.
}

// cursor returns the source position of the projected fact.
func (r taskWindowRow) cursor() int64 { return r.activity.Cursor }

// taskWindow carries selected logical rows and directional visibility at its source edges.
type taskWindow struct {
	rows           []taskWindowRow     // Chronological emitted items.
	hasBefore      bool                // At least one earlier visible item exists.
	hasAfter       bool                // At least one later visible item exists.
	position       web.HistoryPosition // Source positions of emitted items and edges.
	resolvedAnchor mo.Option[int64]    // Exact folded anchor for the requested interior cursor.
}

// taskItemKey distinguishes folded managed items, verified invocations, and standalone events.
type taskItemKey struct {
	attempt int64              // Owning managed attempt (zero for standalone rows).
	id      string             // Tool, managed, or journal identifier.
	tool    bool               // Tool identity uses the driver tool ID rather than the managed item ID.
	cursor  int64              // Standalone identity when no durable folding key applies.
	prompt  web.OutgoingOrigin // Distinguishes an outgoing placement from other singleton facts.
}

// taskKey follows the existing task replay identities for paired facts and standalone events.
func taskKey(row *web.TaskActivity) taskItemKey {
	// Outgoing placement cursors identify singleton prompts independently of mutable items.
	if outgoing, ok := row.Outgoing.Get(); ok {
		return taskItemKey{
			attempt: 0,
			id:      "",
			tool:    false,
			cursor:  row.Cursor,
			prompt:  outgoing.Origin,
		}
	}
	fact := row.Chat.OrEmpty()
	if fact.ToolID != "" &&
		(row.Kind == execution.EventKind(execution.ToolCall) || row.Kind == execution.EventKind(execution.ToolResult)) {
		return taskItemKey{
			attempt: fact.AttemptID,
			id:      fact.ToolID,
			tool:    true,
			cursor:  0,
			prompt:  "",
		}
	}
	if action, ok := row.Action.Get(); ok {
		return taskItemKey{
			attempt: 0,
			id:      action.ID,
			tool:    false,
			cursor:  0,
			prompt:  "",
		}
	}
	if fact.ID != "" && fact.AttemptID != 0 && fact.CallID == "" &&
		row.Kind != execution.EventKind(execution.ToolCall) && row.Kind != execution.EventKind(execution.ToolResult) &&
		(row.Kind != execution.TurnFinished || fact.Text != "") {
		return taskItemKey{
			attempt: fact.AttemptID,
			id:      fact.ID,
			tool:    false,
			cursor:  0,
			prompt:  "",
		}
	}
	return taskItemKey{
		attempt: 0,
		id:      "",
		tool:    false,
		cursor:  row.Cursor,
		prompt:  "",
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
		execution.SessionSuspended,
		execution.SteerAdmitted,
		execution.OutgoingChange:
		return false
	case execution.SessionCreated,
		execution.InputSent,
		execution.TurnAccepted,
		execution.Output,
		execution.TurnFinished,
		execution.SteeringFailed,
		execution.InputQueued,
		execution.TurnSteered,
		execution.OrdinaryPosted,
		execution.SteerPosted,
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
		fact.ToolSubject != "" || fact.ToolArgs != nil || fact.ToolFailed
}

// readTaskWindow selects, folds, and summarizes one task page inside a pinned snapshot.
func readTaskWindow(ctx context.Context, read SessionReadSnapshot, q web.TaskQuery) (taskWindow, error) {
	cursors, err := read.ReadTaskCursors(ctx, q.ID)
	if err != nil {
		return taskWindow{}, err
	}
	positions := historyPositions(cursors)
	ordinal, err := positions.seekOrdinal(q.Page)
	if err != nil {
		return taskWindow{}, err
	}
	spans, err := read.ReadTaskItemSpans(ctx, q.ID)
	if err != nil {
		return taskWindow{}, err
	}
	cut := newTaskCut(positions, spans)
	var window taskWindow
	var seed int64
	if seek, ok := ordinal.Get(); ok {
		var before, after int
		seed, before, after = positions.seekHistory(seek, q.Page.Limit)
		err = seekTaskWindow(ctx, read, q.ID, &cut, &window, seed, before, after)
	} else {
		err = readTaskCursorWindow(ctx, read, q, &cut, &window)
	}
	if err != nil {
		return taskWindow{}, err
	}
	if cut.selected.First != 0 {
		window.rows, err = cut.selectedRows(ctx, read, q.ID)
		if err != nil {
			return taskWindow{}, err
		}
		window.rows, window.resolvedAnchor = foldTaskProse(window.rows, q.Page.AroundCursor)
		summarizeTaskRows(window.rows, cut.selected)
	}
	indices := make([]int64, 0, len(window.rows))
	for i := range window.rows {
		indices = append(indices, int64(positions.rank(window.rows[i].cursor())))
	}
	// The wire rows can omit hidden facts and fold prose, but the history counts describe source ranks.
	window.position = positions.taskPosition(q.Page, indices, cut.selected, seed, window.hasBefore, window.hasAfter)
	return window, nil
}

// readTaskCursorWindow probes both visible edges without clipping mandatory non-tool items.
func readTaskCursorWindow(
	ctx context.Context, read SessionReadSnapshot, q web.TaskQuery, cut *taskCut, window *taskWindow,
) error {
	boundary := q.Page.Before.OrElse(math.MaxInt64)
	direction := Backward
	if after, ok := q.Page.After.Get(); ok {
		boundary, direction = after, Forward
	}
	more, err := selectTaskRows(ctx, read, q.ID, cut, boundary, q.Page.Limit, direction, true)
	if err != nil {
		return err
	}
	if direction == Backward {
		window.hasBefore = more
		if q.Page.Before.IsNone() {
			return nil
		}
		edge := boundary - 1
		if cut.selected.First != 0 {
			edge = cut.selected.Last
		}
		window.hasAfter, err = selectTaskRows(ctx, read, q.ID, cut, edge, 0, Forward, true)
		return err
	}
	window.hasAfter = more
	if boundary == 0 {
		return nil
	}
	edge := boundary
	if cut.selected.First != 0 {
		edge = cut.selected.First
	} else if edge < math.MaxInt64 {
		edge++
	}
	window.hasBefore, err = selectTaskRows(ctx, read, q.ID, cut, edge, 0, Backward, true)
	return err
}

// taskCut shares the source-rank budget and cached projections across both directions.
type taskCut struct {
	positions      historyPositions          // Candidate source ranks in the pinned snapshot.
	tools          []TaskItemSpan            // Splittable spans ordered by their first cursor.
	mandatorySpans []CursorSpan              // Disjoint connected components of mandatory spans.
	selected       CursorSpan                // Contiguous selected source interval.
	rows           map[int64]taskWindowRow   // Projected facts already loaded within the selection.
	evidence       map[int64]AttemptEvidence // Pinned correlation evidence reused across reads.
}

// newTaskCut builds the mandatory components once instead of rescanning every item at each page edge.
func newTaskCut(positions historyPositions, spans []TaskItemSpan) taskCut {
	cut := taskCut{
		positions:      positions,
		tools:          nil,
		mandatorySpans: nil,
		selected:       CursorSpan{},
		rows:           make(map[int64]taskWindowRow),
		evidence:       make(map[int64]AttemptEvidence),
	}
	for _, span := range spans {
		if span.IsTool {
			cut.tools = append(cut.tools, span)
			continue
		}
		n := len(cut.mandatorySpans)
		if n > 0 && span.First <= cut.mandatorySpans[n-1].Last {
			cut.mandatorySpans[n-1].Last = max(span.Last, cut.mandatorySpans[n-1].Last)
			continue
		}
		cut.mandatorySpans = append(cut.mandatorySpans, CursorSpan{
			First: span.First,
			Last:  span.Last,
		})
	}
	return cut
}

// rankWidth returns the inclusive width of one proposed window in source rows, not cursor units.
func (c *taskCut) rankWidth(span CursorSpan) int {
	return c.positions.rank(span.Last) - c.positions.rank(span.First) + 1
}

// mandatory closes all connected non-tool spans without admitting adjacent items.
func (c *taskCut) mandatory(span CursorSpan) CursorSpan {
	begin, _ := slices.BinarySearchFunc(c.mandatorySpans, span.First, func(item CursorSpan, first int64) int {
		return cmp.Compare(item.Last, first)
	})
	for _, item := range c.mandatorySpans[begin:] {
		if item.First > span.Last {
			break
		}
		span.First, span.Last = min(span.First, item.First), max(span.Last, item.Last)
	}
	return span
}

// include tests the complete union before adding an observation or widening a tool.
func (c *taskCut) include(cursor int64, tools []TaskItemSpan, optionalMin, optionalMax int64) bool {
	proposal := CursorSpan{
		First: cursor,
		Last:  cursor,
	}
	if c.selected.First != 0 {
		proposal.First, proposal.Last = min(proposal.First, c.selected.First), max(proposal.Last, c.selected.Last)
	}
	if proposal != c.selected {
		proposal = c.mandatory(proposal)
		if c.selected.First != 0 && c.rankWidth(proposal) > maxSummaryRawRows {
			return false
		}
	}
	// Only the unavoidable seed closure may exceed the cap. A rejected tool leaves its observations pageable.
	for len(tools) > 0 && c.rankWidth(proposal) < maxSummaryRawRows {
		prev := proposal
		for _, item := range tools {
			if item.First > proposal.Last {
				break
			}
			if !item.IsTool || item.Last < proposal.First || item.First < optionalMin || item.Last > optionalMax {
				continue
			}
			union := c.mandatory(CursorSpan{
				First: min(item.First, proposal.First),
				Last:  max(item.Last, proposal.Last),
			})
			if c.rankWidth(union) <= maxSummaryRawRows {
				proposal = union
			}
		}
		if proposal == prev {
			break
		}
	}
	c.selected = proposal
	return true
}

// scanRow returns true at a visible lookahead, retaining only projected facts inside the accepted interval.
func (c *taskCut) scanRow(row *taskWindowRow, density *taskDensity, limit int, optionalMin, optionalMax int64) bool {
	cursor := row.cursor()
	if visibleTaskRow(&row.activity) {
		inside := c.selected.First != 0 && c.selected.First <= cursor && cursor <= c.selected.Last
		if limit == 0 || (!inside && !density.allows(&row.activity, limit)) {
			return true
		}
		var tools []TaskItemSpan
		if row.toolFirst != 0 && row.toolFirst < row.toolLast {
			tools = []TaskItemSpan{{First: row.toolFirst, Last: row.toolLast, IsTool: true}}
		}
		if !c.include(cursor, tools, optionalMin, optionalMax) {
			return true
		}
		density.add(&row.activity)
	}
	if limit != 0 && c.selected.First <= cursor && cursor <= c.selected.Last {
		c.rows[cursor] = *row
	}
	return false
}

// selectedRows fills any clipped portion of the accepted interval, without reconsidering rejected spans.
func (c *taskCut) selectedRows(ctx context.Context, read SessionReadSnapshot, id string) ([]taskWindowRow, error) {
	batch := TaskBatch{
		ID:        id,
		Boundary:  c.selected.First - 1,
		Through:   c.selected.Last,
		Limit:     historyPageSize,
		Direction: Forward,
		Evidence:  c.evidence,
	}
	indices := c.positions[c.positions.rank(c.selected.First) : c.positions.rank(c.selected.Last)+1]
	var selected []taskWindowRow
	for _, cursor := range indices {
		if _, ok := c.rows[cursor]; !ok {
			batch.Boundary = cursor - 1
			page, err := read.ReadTaskBatch(ctx, batch)
			if err != nil {
				return nil, err
			}
			projected := projectTaskHistory(page)
			for i := range projected {
				c.rows[projected[i].cursor()] = projected[i]
			}
		}
		if row, ok := c.rows[cursor]; ok && !row.activity.Hidden {
			selected = append(selected, row)
		}
	}
	return selected, nil
}

// taskDensity estimates visible rows while counting each folded intermediate step once.
type taskDensity struct {
	seen map[taskItemKey]struct{} // Logical steps observed in this direction.
	run  int                      // Consecutive foldable steps since the last nonfoldable item.
	cost int                      // Estimated rendered rows, including a bounded discount for each run.
}

// add records a visible fact's contribution to display density.
func (d *taskDensity) add(row *web.TaskActivity) {
	key := taskKey(row)
	if _, found := d.seen[key]; found {
		return
	}
	d.seen[key] = struct{}{}
	if foldableTaskStep(row) {
		d.run++
		if d.run > 1 && d.run <= maxFoldedRunCredit {
			return
		}
	} else {
		d.run = 0
	}
	d.cost++
}

// allows tests lookahead against display density without splitting a foldable run after its first step.
func (d *taskDensity) allows(row *web.TaskActivity, limit int) bool {
	_, seen := d.seen[taskKey(row)]
	return d.cost < limit || seen || (d.run > 0 && d.run < maxFoldedRunCredit && foldableTaskStep(row))
}

// selectTaskRows scans until the next visible fact would exceed either budget.
// A zero limit probes visibility without adding to the selection.
func selectTaskRows(
	ctx context.Context, read SessionReadSnapshot, id string, cut *taskCut,
	boundary int64, limit int, direction ScanDirection, clipped bool,
) (bool, error) {
	batch := TaskBatch{
		ID:        id,
		Boundary:  boundary,
		Through:   math.MaxInt64,
		Limit:     historyPageSize,
		Direction: direction,
		Evidence:  cut.evidence,
	}
	optionalMin, optionalMax := int64(0), int64(math.MaxInt64)
	if !clipped || limit == 0 {
		// Start bounded around the target or edge probe, then widen only if folding or hiding needs another batch.
		batch.Limit = min(historyPageSize, limit+1)
	}
	if clipped && direction == Forward {
		optionalMin = boundary + 1
	} else if clipped {
		optionalMax = boundary - 1
	}
	density := taskDensity{
		seen: make(map[taskItemKey]struct{}),
		run:  0,
		cost: 0,
	}
	for {
		page, err := read.ReadTaskBatch(ctx, batch)
		if err != nil {
			return false, err
		}
		if len(page.Rows) == 0 {
			return false, nil
		}
		projected := projectTaskHistory(page)
		if direction == Backward {
			slices.Reverse(projected)
		}
		for i := range projected {
			if cut.scanRow(&projected[i], &density, limit, optionalMin, optionalMax) {
				return true, nil
			}
		}
		if !page.More {
			return false, nil
		}
		batch.Boundary = projected[len(projected)-1].cursor()
		batch.Limit = historyPageSize
	}
}

// setTaskToolAnchor records the durable invocation cursor on isolated or later tool observations.
func setTaskToolAnchor(row *web.TaskActivity, firstCursor int64) {
	if row.Chat.IsNone() || row.Action.IsSome() || firstCursor <= 0 || firstCursor >= row.Cursor {
		return
	}
	if row.Kind == execution.EventKind(execution.ToolCall) || row.Kind == execution.EventKind(execution.ToolResult) {
		row.ToolAnchorCursor = mo.Some(firstCursor)
	}
}

// projectTaskHistory applies known terminal data only after the shared visibility and diagnostic projection.
func projectTaskHistory(page ActivityPage) []taskWindowRow {
	projected, _ := projectTaskPage(page)
	rows := make([]taskWindowRow, len(projected))
	for i := range projected {
		row, fact := &projected[i], &page.Rows[i]
		setTaskToolAnchor(row, fact.ToolFirstCursor)
		if item, ok := row.Chat.Get(); ok && fact.ToolCompletedAt.IsSome() && genericTaskTool(row) {
			row.CompletedAt = fact.ToolCompletedAt
			item.ToolFailed = fact.ToolResultFailed
			row.Chat = mo.Some(item)
		}
		rows[i] = taskWindowRow{
			activity:  *row,
			cwd:       fact.ManagedCWD,
			toolFirst: fact.ToolFirstCursor,
			toolLast:  fact.ToolLastCursor,
		}
	}
	return rows
}
