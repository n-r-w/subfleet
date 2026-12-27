package webmonitor

import (
	"context"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/pkg/projection/transcript"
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

// replaySessionInterval reads one bounded interval, then maps its finalized rows to Web metadata.
func replaySessionInterval(
	ctx context.Context, read SessionReadSnapshot, id string, interval *replayInterval,
) ([]sessionWindowRow, error) {
	replay := &transcript.SessionReplay{}
	if interval.first != 0 {
		var err error
		replay, err = replaySessionEvents(ctx, read, id, interval)
		if err != nil {
			return nil, err
		}
	}
	projected := replay.Rows(interval.points)
	rows := make([]sessionWindowRow, 0, len(projected))
	for i := range projected {
		row := &projected[i]
		activity := sessionItem(row.Cursor, row.Seq, row.PromptNumber, row.Kind, row.CreatedAt)
		activity.Slot, activity.Outcome, activity.StoppedBy = row.Slot, row.Outcome, row.StoppedBy
		rows = append(rows, sessionWindowRow{
			activity: activity,
			entry:    row.Entry,
			point:    row.Point,
		})
	}
	return rows, nil
}

// replaySessionEvents streams native events from the pinned snapshot in sequence order.
func replaySessionEvents(
	ctx context.Context, read SessionReadSnapshot, id string, interval *replayInterval,
) (*transcript.SessionReplay, error) {
	after := interval.first - 1
	positions, err := read.ReadPositions(ctx, id, after, interval.last)
	if err != nil {
		return nil, err
	}
	actions, err := read.ReadCorrelationActions(ctx, id, interval.prompts)
	if err != nil {
		return nil, err
	}
	replay := transcript.NewSessionReplay(actions, nil)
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
			replay.Apply(*event, positions[event.Seq])
			after = event.Seq
		}
	}
	return replay, nil
}

// visibleSessionRow uses the same visibility rule as verbatim history retrieval.
func visibleSessionRow(row *sessionWindowRow) bool {
	return transcript.VisibleSessionRow(row.entry, row.point.IsSome(), row.activity.Outcome)
}
