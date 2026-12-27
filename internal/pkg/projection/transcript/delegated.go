package transcript

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// SessionPosition associates a native event with its activity cursor and settlement.
type SessionPosition struct {
	Cursor     int64                        // Task cursor of the event.
	Settlement mo.Option[execution.Outcome] // Committed turn outcome, when present.
}

// SessionPoint identifies a verified invocation or immediate child settlement without its body.
type SessionPoint struct {
	Cursor    int64               // Task cursor of the independent fact.
	ID        string              // Call ID or child session ID.
	Seq       int64               // Child event sequence, or zero for a call.
	CreatedAt time.Time           // Time the fact was committed.
	Kind      execution.EventKind // Journal invocation or terminal execution event.
}

// SessionRow is a finalized delegated timeline entry, settlement, or independent fact.
type SessionRow struct {
	Cursor       int64                        // Task cursor locating the row.
	Slot         int                          // Stable row offset at this cursor, including hidden rows.
	Seq          int64                        // Native event sequence, or zero for an independent point.
	PromptNumber int64                        // Native prompt number, or zero for an independent point.
	Kind         execution.EventKind          // Event that appended the row.
	CreatedAt    time.Time                    // Time of the append event or independent fact.
	Entry        mo.Option[Entry]             // Finalized native transcript entry.
	Point        mo.Option[SessionPoint]      // Independent call or child terminal fact.
	Outcome      mo.Option[execution.Outcome] // Committed turn outcome, if present.
	StoppedBy    mo.Option[string]            // Stop attribution of the outcome, if present.
	EchoOf       mo.Option[EchoTarget]        // Verified visible counterpart for a hidden native echo.
}

// EchoTarget identifies the journal point or native workflow entry representing a hidden echo.
type EchoTarget struct {
	ActionID   mo.Option[string] // Verified journal action ID for a delegation echo.
	EntryIndex mo.Option[int]    // Projected workflow entry index for a workflow echo.
}

// VisibleSessionRow counts actionable or semantic rows rather than routine markers or hidden echoes.
func VisibleSessionRow(projected mo.Option[Entry], independent bool, outcome mo.Option[execution.Outcome]) bool {
	if independent {
		return true
	}
	if entry, ok := projected.Get(); ok {
		if entry.Hidden {
			return false
		}
		// Routine handle releases have blank detail after projection; fault diagnostics remain visible.
		if entry.Kind == SessionSuspended {
			return strings.TrimSpace(entry.Detail) != ""
		}
		return entry.Kind != Thinking || strings.TrimSpace(entry.Text) != ""
	}
	return outcome.IsSome() && outcome.OrEmpty() != execution.Completed
}

// sessionEntryRef preserves the append position of an entry updated in place during replay.
type sessionEntryRef struct {
	row   SessionRow     // Original timeline event and its cursor.
	index mo.Option[int] // Projector entry index, absent for an outcome-only marker.
}

// SessionReplay collects a complete replay interval before exposing its finalized entries.
type SessionReplay struct {
	projector Projector         // Native transcript projector, including verified action correlation.
	refs      []sessionEntryRef // Stable append positions in native sequence order.
}

// NewSessionReplay starts a fresh interval with verified delegation evidence and optional display argument cleaning.
func NewSessionReplay(actions []delegation.Action, cleanArguments func(map[string]any)) *SessionReplay {
	r := &SessionReplay{}
	r.projector.cleanArguments = cleanArguments
	r.projector.SetVerifiedActions(actions)
	return r
}

// Apply replays the next event in native sequence order and retains the original append position.
func (r *SessionReplay) Apply(event execution.HistoryEvent, position SessionPosition) {
	patches := r.projector.Apply(event).Patches
	row := SessionRow{
		Cursor:       position.Cursor,
		Slot:         0,
		Seq:          event.Seq,
		PromptNumber: event.PromptNumber,
		Kind:         event.Kind,
		CreatedAt:    event.CreatedAt,
		Entry:        mo.None[Entry](),
		Point:        mo.None[SessionPoint](),
		Outcome:      mo.None[execution.Outcome](),
		StoppedBy:    mo.None[string](),
		EchoOf:       mo.None[EchoTarget](),
	}
	start := len(r.refs)
	for i := range patches {
		if patches[i].Op == PatchAppend {
			r.refs = append(r.refs, sessionEntryRef{
				row:   row,
				index: mo.Some(patches[i].Entry.Index),
			})
		}
	}
	if position.Settlement.IsSome() {
		if len(r.refs) == start {
			r.refs = append(r.refs, sessionEntryRef{
				row:   row,
				index: mo.None[int](),
			})
		}
		last := &r.refs[len(r.refs)-1].row
		last.Outcome, last.StoppedBy = position.Settlement, event.Facts.StoppedBy
	}
}

// Rows finalizes replay patches, merges independent facts and assigns slots before visibility filtering.
// A zero replay can be used for intervals containing only independent facts.
func (r *SessionReplay) Rows(points []SessionPoint) []SessionRow {
	var rows []SessionRow
	if len(r.refs) != 0 {
		rows = make([]SessionRow, 0, len(r.refs)+len(points))
	}
	entries := r.projector.Entries()
	for i := range r.refs {
		ref := &r.refs[i]
		row := ref.row
		if index, ok := ref.index.Get(); ok {
			row.Entry = mo.Some(entries[index])
			row.EchoOf = r.projector.meta[index].echoOf
		}
		rows = append(rows, row)
	}
	for _, point := range points {
		rows = append(rows, SessionRow{
			Cursor:       point.Cursor,
			Slot:         0,
			Seq:          0,
			PromptNumber: 0,
			Kind:         point.Kind,
			CreatedAt:    point.CreatedAt,
			Entry:        mo.None[Entry](),
			Point:        mo.Some(point),
			Outcome:      mo.None[execution.Outcome](),
			StoppedBy:    mo.None[string](),
			EchoOf:       mo.None[EchoTarget](),
		})
	}
	slices.SortStableFunc(rows, func(a, b SessionRow) int { return cmp.Compare(a.Cursor, b.Cursor) })
	for i := 1; i < len(rows); i++ {
		if rows[i].Cursor == rows[i-1].Cursor {
			rows[i].Slot = rows[i-1].Slot + 1
		}
	}
	return rows
}
