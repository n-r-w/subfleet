package web

import (
	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// mapOutcome converts an optional domain outcome into its Web API pointer representation.
func mapOutcome(value mo.Option[execution.Outcome]) *webapi.WebSessionOutcome {
	outcome, ok := value.Get()
	if !ok {
		return nil
	}
	return new(webapi.WebSessionOutcome(outcome))
}

// mapAction converts an optional delegation action into the Web API payload.
func mapAction(value mo.Option[delegation.Action]) *webapi.WebAction {
	a, ok := value.Get()
	if !ok {
		return nil
	}
	return new(mapActionValue(&a))
}

// mapActionValue maps verified journal facts without historical response text.
func mapActionValue(a *delegation.Action) webapi.WebAction {
	var canceled *bool
	if a.Canceled {
		canceled = new(true)
	}
	return webapi.WebAction{
		Id:              a.ID,
		Owner:           a.Owner,
		Tool:            webapi.WebActionTool(a.Tool),
		CallerSessionId: a.CallerSessionID.ToPointer(),
		CallerAttempt:   a.CallerAttempt.ToPointer(),
		CallerPrompt:    a.CallerPrompt.ToPointer(),
		Invoked:         a.Invoked,
		InvokedAt:       a.InvokedAt,
		ReturnedAt:      a.ReturnedAt.ToPointer(),
		Effect:          a.Effect.ToPointer(),
		Returned:        a.Returned.ToPointer(),
		TargetId:        a.TargetID.ToPointer(),
		TargetAttempt:   a.TargetAttempt.ToPointer(),
		TargetPrompt:    a.TargetPrompt.ToPointer(),
		TargetSeq:       a.TargetSeq.ToPointer(),
		TargetCursor:    a.TargetCursor.ToPointer(),
		Targets: lo.Map(a.Targets, func(t delegation.Target, _ int) webapi.WebActionTarget {
			var inactive *bool
			if t.Inactive {
				inactive = new(true)
			}
			return webapi.WebActionTarget{
				LocalId:    t.LocalID,
				SessionId:  t.SessionID.ToPointer(),
				Attempt:    t.Attempt.ToPointer(),
				Outcome:    mapOutcome(t.Outcome),
				StoppedBy:  t.StoppedBy.ToPointer(),
				Diagnostic: t.Diagnostic.ToPointer(),
				Inactive:   inactive,
				Response:   nil,
			}
		}),
		TimeoutSeconds: a.Timeout.Seconds(),
		TimedOut:       a.TimedOut.ToPointer(),
		Canceled:       canceled,
		Diagnostic:     a.Diagnostic.ToPointer(),
	}
}

// mapSessionActionValue adds historical answers only to the session representation.
func mapSessionActionValue(action *SessionAction) webapi.WebAction {
	mapped := mapActionValue(&action.Action)
	for i, response := range action.TargetResponses {
		mapped.Targets[i].Response = new(response)
	}
	return mapped
}

// mapChildSettlement preserves optional facts, including an explicit empty response.
func mapChildSettlement(value mo.Option[ChildSettlement]) *webapi.WebChildSettlement {
	child, ok := value.Get()
	if !ok {
		return nil
	}
	return &webapi.WebChildSettlement{
		SessionId:    child.SessionID,
		Agent:        child.Agent,
		Description:  child.Description,
		PromptNumber: child.PromptNumber,
		Outcome:      webapi.WebSessionOutcome(child.Outcome),
		StoppedBy:    child.StoppedBy.ToPointer(),
		Response:     child.Response.ToPointer(),
		Error:        child.Error.ToPointer(),
	}
}

// mapSessionHistory maps durable session activity items into Web API responses.
func mapSessionHistory(items []SessionActivity) []webapi.WebSessionActivity {
	return lo.Map(items, func(item SessionActivity, _ int) webapi.WebSessionActivity {
		var action *webapi.WebAction
		if value, ok := item.Action.Get(); ok {
			action = new(mapSessionActionValue(&value))
		}
		var entry *webapi.SessionTranscriptEntry
		if value, ok := item.Entry.Get(); ok {
			entry = new(mapSessionTranscriptEntry(&value))
		}
		return webapi.WebSessionActivity{
			Cursor:          item.Cursor,
			Seq:             item.Seq,
			PromptNumber:    item.PromptNumber,
			CreatedAt:       item.CreatedAt,
			Kind:            string(item.Kind),
			Slot:            item.Slot,
			Entry:           entry,
			ChildSettlement: mapChildSettlement(item.ChildSettlement),
			Action:          action,
			Outcome:         mapOutcome(item.Outcome),
			StoppedBy:       item.StoppedBy.ToPointer(),
		}
	})
}
