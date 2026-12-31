package web

import (
	"time"

	"github.com/samber/lo"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/api/operator/webapi"
)

// mapTaskChat adds read-only Queue and Steering facts sampled with the task history.
func mapTaskChat(view *TaskSnapshot) *webapi.WebChat {
	mapped := mapChat(view.Chat, view.Task.Worktree.OrEmpty().Removed)
	if mapped == nil {
		return nil
	}
	mapped.StartupStatus = view.StartupStatus.ToPointer()
	controls := mapped.Controls
	controls.CanRefreshModels = new(view.CanRefreshModels)
	for i := range controls.Queue {
		item := &controls.Queue[i]
		origin := view.PendingOrigins[item.Id]
		item.OperationId, item.AcceptedAt = origin.OperationID, origin.AcceptedAt.ToPointer()
	}
	controls.Steering = mapSteeringItems(view.Steering.Items)
	controls.SteeringTotal = view.Steering.Total
	controls.HasMoreSteering = view.Steering.HasMore
	controls.SteeringRevision = view.Steering.Revision
	return mapped
}

// acceptedTime translates a recorded acceptance timestamp to its UTC wire value.
func acceptedTime(ms mo.Option[int64]) mo.Option[time.Time] {
	value, ok := ms.Get()
	return mo.TupleToOption(time.UnixMilli(value).UTC(), ok)
}

// mapOutgoingException retains the classification and original diagnostic of the failure.
func mapOutgoingException(exception mo.Option[OutgoingException]) *webapi.WebOutgoingException {
	e, ok := exception.Get()
	if !ok {
		return nil
	}
	return &webapi.WebOutgoingException{
		Status:     webapi.WebOutgoingExceptionStatus(e.Status),
		Diagnostic: e.Diagnostic,
	}
}

// mapOutgoing combines the saved body and placement facts without duplicating them in chat.
func mapOutgoing(item *TaskActivity) *webapi.WebOutgoing {
	outgoing, ok := item.Outgoing.Get()
	if !ok {
		return nil
	}
	fact := item.Chat.OrEmpty()
	links := lo.FromPtrOr(mapFileLinks(item.FileLinks), []webapi.TranscriptFileLink{})
	return &webapi.WebOutgoing{
		Origin:          webapi.WebOutgoingOrigin(outgoing.Origin),
		OperationId:     outgoing.OperationID,
		AttemptId:       fact.AttemptID,
		ItemId:          fact.ID,
		MessageId:       mo.EmptyableToOption(fact.MessageID).ToPointer(),
		QueueRevision:   mo.EmptyableToOption(outgoing.QueueRevision).ToPointer(),
		Text:            fact.Text,
		Images:          mapImages(fact.Images),
		FileLinks:       links,
		AcceptedAt:      outgoing.AcceptedAt.ToPointer(),
		PendingDelivery: mo.EmptyableToOption(outgoing.PendingDelivery).ToPointer(),
		Exception:       mapOutgoingException(outgoing.Exception),
	}
}

// mapOutgoingChange preserves the reference independently of its transport cursor.
func mapOutgoingChange(change mo.Option[OutgoingChange]) *webapi.WebOutgoingChange {
	c, ok := change.Get()
	if !ok {
		return nil
	}
	return &webapi.WebOutgoingChange{
		Origin:        webapi.WebOutgoingOrigin(c.Origin),
		AttemptId:     c.AttemptID,
		OperationId:   mo.EmptyableToOption(c.OperationID).ToPointer(),
		TargetCursor:  mo.EmptyableToOption(c.TargetCursor).ToPointer(),
		QueueRevision: mo.EmptyableToOption(c.QueueRevision).ToPointer(),
		Returned:      mo.EmptyableToOption(c.Returned).ToPointer(),
		Exception:     mapOutgoingException(c.Exception),
	}
}

// mapSteeringItems uses the same item payload for the pinned and continuation slices.
func mapSteeringItems(items []SteeringItem) []webapi.WebSteeringItem {
	return lo.Map(items, func(item SteeringItem, _ int) webapi.WebSteeringItem {
		return mapSteeringItem(&item)
	})
}

// mapSteeringItem maps a pending correction and its authoritative action availability.
func mapSteeringItem(item *SteeringItem) webapi.WebSteeringItem {
	c := &item.Correction
	return webapi.WebSteeringItem{
		OperationId:     c.ID,
		AttemptId:       c.AttemptID,
		AdmissionCursor: item.AdmissionCursor,
		AcceptedAt:      item.AcceptedAt.ToPointer(),
		EditRevision:    c.EditRevision,
		EditOwner:       mo.EmptyableToOption(c.EditOwner).ToPointer(),
		Text:            c.Text,
		Images:          mapImages(c.Images),
		Binding:         mapBinding(c.Binding),
		Sending:         c.WriteAuthorized && item.Exception.IsNone(),
		CanEdit:         item.CanEdit,
		CanWithdraw:     item.CanWithdraw,
		Exception:       mapOutgoingException(item.Exception),
	}
}
