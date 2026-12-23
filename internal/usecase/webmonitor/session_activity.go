package webmonitor

import (
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// sessionItem initializes a SessionActivity entry with empty optional metadata fields.
func sessionItem(cursor, seq, prompt int64, kind execution.EventKind, at time.Time) web.SessionActivity {
	return web.SessionActivity{
		Cursor:          cursor,
		Seq:             seq,
		PromptNumber:    prompt,
		Kind:            kind,
		CreatedAt:       at,
		Slot:            0,
		Entry:           mo.None[web.TranscriptEntry](),
		ChildSettlement: mo.None[web.ChildSettlement](),
		Action:          mo.None[web.SessionAction](),
		Outcome:         mo.None[execution.Outcome](),
		StoppedBy:       mo.None[string](),
	}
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
