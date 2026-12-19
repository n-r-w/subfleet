package webmonitor

import (
	"cmp"
	"slices"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/usecase/transcript"
)

// sessionItem initializes a SessionActivity entry with empty optional metadata fields.
func sessionItem(cursor, seq, prompt int64, kind execution.EventKind, at time.Time) web.SessionActivity {
	return web.SessionActivity{
		Cursor:       cursor,
		Seq:          seq,
		PromptNumber: prompt,
		Kind:         kind,
		CreatedAt:    at,
		EntryIndex:   mo.None[int](),
		Action:       mo.None[delegation.Action](),
		Outcome:      mo.None[execution.Outcome](),
		StoppedBy:    mo.None[string](),
	}
}

// Patches update an existing entry in place. Settlement also needs its own
// position when the answer was already streamed and there is no new entry.
func appendActivity(
	items []web.SessionActivity,
	position SessionPosition,
	event *execution.HistoryEvent,
	patches []transcript.Patch,
) []web.SessionActivity {
	item := sessionItem(position.Cursor, event.Seq, event.PromptNumber, event.Kind, event.CreatedAt)
	start := len(items)
	for i := range patches {
		if patches[i].Op == transcript.PatchAppend {
			item.EntryIndex = mo.Some(patches[i].Entry.Index)
			items = append(items, item)
		}
	}
	if position.Settlement.IsSome() {
		if len(items) == start {
			items = append(items, item)
		}
		last := &items[len(items)-1]
		last.Outcome = position.Settlement
		last.StoppedBy = event.Facts.StoppedBy
	}
	return items
}

// mergeActions appends delegation actions to the session activity slice and stably sorts by cursor.
func mergeActions(items []web.SessionActivity, actions []delegation.Action) []web.SessionActivity {
	if len(actions) == 0 {
		return items
	}
	for i := range actions {
		a := &actions[i]
		item := sessionItem(
			a.Invoked,
			0,
			a.CallerPrompt.OrEmpty(),
			execution.EventKind(execution.ToolCall),
			a.InvokedAt,
		)
		item.Action = mo.Some(*a)
		items = append(items, item)
	}
	slices.SortStableFunc(items, func(a, b web.SessionActivity) int { return cmp.Compare(a.Cursor, b.Cursor) })
	return items
}
