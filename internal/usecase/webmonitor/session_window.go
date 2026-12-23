package webmonitor

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/usecase/transcript"
)

// replayInterval describes an indivisible native replay range and any independent points inside it.
type replayInterval struct {
	cursor  CursorSpan     // Inclusive activity bounds, also used to order point-only intervals.
	first   int64          // First native sequence, or zero for a point-only interval.
	last    int64          // Last native sequence, or zero for a point-only interval.
	prompts []int64        // Prompts whose native entries can be affected by this replay.
	points  []SessionPoint // Independent points merged at their own cursors.
}

// sessionWindowRow delays Web mapping and file grants until a row has been selected.
type sessionWindowRow struct {
	activity web.SessionActivity         // Timeline identity and event metadata.
	entry    mo.Option[transcript.Entry] // Finalized native transcript entry.
	point    mo.Option[SessionPoint]     // Independent call or child terminal fact.
}

// sessionEntryRef preserves the append position of an entry updated in place during replay.
type sessionEntryRef struct {
	activity web.SessionActivity // Original timeline event and its cursor.
	index    mo.Option[int]      // Projector entry index, absent for an outcome-only marker.
}

// buildReplayIntervals transitively merges overlapping prompt spans before assigning independent points.
func buildReplayIntervals(prompts []PromptSpan, points []SessionPoint) []replayInterval {
	var native []replayInterval
	for _, span := range prompts {
		if len(native) > 0 {
			last := &native[len(native)-1]
			if span.First <= last.last {
				last.last = max(last.last, span.Last)
				last.cursor.First = min(last.cursor.First, span.Cursor.First)
				last.cursor.Last = max(last.cursor.Last, span.Cursor.Last)
				last.prompts = append(last.prompts, span.Prompt)
				continue
			}
		}
		native = append(native, replayInterval{
			cursor:  span.Cursor,
			first:   span.First,
			last:    span.Last,
			prompts: []int64{span.Prompt},
			points:  nil,
		})
	}

	var intervals []replayInterval
	n := 0
	for _, point := range points {
		for n < len(native) && native[n].cursor.Last < point.Cursor {
			intervals = append(intervals, native[n])
			n++
		}
		switch {
		case n < len(native) && native[n].cursor.First <= point.Cursor:
			native[n].points = append(native[n].points, point)
		case len(intervals) > 0 && intervals[len(intervals)-1].first == 0 &&
			intervals[len(intervals)-1].cursor.First == point.Cursor:
			intervals[len(intervals)-1].points = append(intervals[len(intervals)-1].points, point)
		default:
			intervals = append(intervals, replayInterval{
				cursor: CursorSpan{
					First: point.Cursor,
					Last:  point.Cursor,
				},
				first:   0,
				last:    0,
				prompts: nil,
				points:  []SessionPoint{point},
			})
		}
	}
	return append(intervals, native[n:]...)
}

// replaySessionInterval finalizes all updates before resolving append references and assigning cursor slots.
func replaySessionInterval(
	ctx context.Context, read SessionReadSnapshot, id string, interval *replayInterval,
) ([]sessionWindowRow, error) {
	var rows []sessionWindowRow
	if interval.first != 0 {
		native, err := replaySessionEvents(ctx, read, id, interval)
		if err != nil {
			return nil, err
		}
		rows = native
	}
	for _, point := range interval.points {
		rows = append(rows, sessionWindowRow{
			activity: sessionItem(point.Cursor, 0, 0, point.Kind, point.CreatedAt),
			entry:    mo.None[transcript.Entry](),
			point:    mo.Some(point),
		})
	}
	slices.SortStableFunc(
		rows,
		func(a, b sessionWindowRow) int { return cmp.Compare(a.activity.Cursor, b.activity.Cursor) },
	)
	for i := 1; i < len(rows); i++ {
		if rows[i].activity.Cursor == rows[i-1].activity.Cursor {
			rows[i].activity.Slot = rows[i-1].activity.Slot + 1
		}
	}
	return rows, nil
}

// replaySessionEvents reads each event once in sequence order and resolves patches against finalized entries.
func replaySessionEvents(
	ctx context.Context, read SessionReadSnapshot, id string, interval *replayInterval,
) ([]sessionWindowRow, error) {
	after := interval.first - 1
	positions, err := read.ReadPositions(ctx, id, after, interval.last)
	if err != nil {
		return nil, err
	}
	actions, err := read.ReadCorrelationActions(ctx, id, interval.prompts)
	if err != nil {
		return nil, err
	}
	var projector transcript.Projector
	projector.SetVerifiedActions(actions)
	var refs []sessionEntryRef
	for after < interval.last {
		page, pageErr := read.ReadWebEventPage(ctx, WebEventQuery{
			ID:    id,
			After: after,
			Upper: interval.last,
			Limit: historyPageSize,
		})
		if pageErr != nil {
			return nil, pageErr
		}
		if len(page) == 0 {
			break
		}
		for i := range page {
			event := &page[i]
			changes := projector.Apply(*event)
			refs = appendSessionRefs(refs, positions[event.Seq], event, changes.Patches)
			after = event.Seq
		}
	}
	entries := projector.Entries()
	rows := make([]sessionWindowRow, 0, len(refs))
	for i := range refs {
		ref := &refs[i]
		var entry mo.Option[transcript.Entry]
		if index, ok := ref.index.Get(); ok {
			entry = mo.Some(entries[index])
		}
		rows = append(rows, sessionWindowRow{
			activity: ref.activity,
			entry:    entry,
			point:    mo.None[SessionPoint](),
		})
	}
	return rows, nil
}

// appendSessionRefs records only appends; a settlement without a new entry keeps its own position.
func appendSessionRefs(
	refs []sessionEntryRef, position SessionPosition, event *execution.HistoryEvent, patches []transcript.Patch,
) []sessionEntryRef {
	activity := sessionItem(position.Cursor, event.Seq, event.PromptNumber, event.Kind, event.CreatedAt)
	start := len(refs)
	for i := range patches {
		if patches[i].Op == transcript.PatchAppend {
			refs = append(refs, sessionEntryRef{
				activity: activity,
				index:    mo.Some(patches[i].Entry.Index),
			})
		}
	}
	if position.Settlement.IsSome() {
		if len(refs) == start {
			refs = append(refs, sessionEntryRef{
				activity: activity,
				index:    mo.None[int](),
			})
		}
		last := &refs[len(refs)-1].activity
		last.Outcome, last.StoppedBy = position.Settlement, event.Facts.StoppedBy
	}
	return refs
}

// visibleSessionRow counts actionable or semantic rows rather than routine markers or hidden echoes.
func visibleSessionRow(row *sessionWindowRow) bool {
	if row.point.IsSome() {
		return true
	}
	if entry, ok := row.entry.Get(); ok {
		if entry.Hidden {
			return false
		}
		// Routine stop/idle_ttl/daemon_shutdown releases have empty detail after projection; fault details stay visible.
		if entry.Kind == transcript.SessionSuspended {
			return strings.TrimSpace(entry.Detail) != ""
		}
		return entry.Kind != transcript.Thinking || strings.TrimSpace(entry.Text) != ""
	}
	return row.activity.Outcome.IsSome() && row.activity.Outcome.OrEmpty() != execution.Completed
}
