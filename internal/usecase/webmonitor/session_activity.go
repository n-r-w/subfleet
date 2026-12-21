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
		Action:       mo.None[web.SessionAction](),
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
func mergeActions(items []web.SessionActivity, actions []web.SessionAction) []web.SessionActivity {
	if len(actions) == 0 {
		return items
	}
	for i := range actions {
		a := &actions[i].Action
		item := sessionItem(
			a.Invoked,
			0,
			a.CallerPrompt.OrEmpty(),
			execution.EventKind(execution.ToolCall),
			a.InvokedAt,
		)
		item.Action = mo.Some(actions[i])
		items = append(items, item)
	}
	slices.SortStableFunc(items, func(a, b web.SessionActivity) int { return cmp.Compare(a.Cursor, b.Cursor) })
	return items
}

// sessionActions enriches the verified timeline without modifying its journal facts.
func sessionActions(history *SessionHistory) []web.SessionAction {
	if len(history.Actions) == 0 {
		return nil
	}
	actions := make([]web.SessionAction, len(history.Actions))
	for i := range history.Actions {
		action := &history.Actions[i]
		var responses map[int]string
		if action.Tool == delegation.Wait && len(history.WaitResponses) != 0 {
			responses = sessionWaitResponses(action.Targets, history.WaitResponses)
		}
		actions[i] = web.SessionAction{
			Action:          *action,
			TargetResponses: responses,
		}
	}
	return actions
}

// sessionWaitResponses assigns answers only to targets that returned a completed attempt.
func sessionWaitResponses(targets []delegation.Target, history map[WaitTargetKey]string) map[int]string {
	var responses map[int]string
	for i := range targets {
		target := &targets[i]
		id, hasID := target.SessionID.Get()
		attempt, hasAttempt := target.Attempt.Get()
		if !hasID || !hasAttempt || target.Outcome.OrEmpty() != execution.Completed {
			continue
		}
		if response, ok := history[WaitTargetKey{
			SessionID: id,
			Attempt:   attempt,
		}]; ok {
			if responses == nil {
				responses = make(map[int]string)
			}
			responses[i] = response
		}
	}
	return responses
}
