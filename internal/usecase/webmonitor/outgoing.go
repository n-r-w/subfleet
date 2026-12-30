package webmonitor

import (
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/web"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// OutgoingFact carries original acceptance and delivery information for a placement.
type OutgoingFact struct {
	QueueRevision int64                // Queue revision of the claim, zero when not recorded.
	OperationID   string               // Creating operation.
	AcceptedAt    mo.Option[time.Time] // Original acceptance time, if known.
	Active        bool                 // Attempt has not settled.
	Disposition   string               // Correction disposition.
	Diagnostic    string               // Original delivery diagnostic.
}

// OutgoingChangeFact contains the committed exception or safe return reference.
type OutgoingChangeFact struct {
	Origin        string // Ordinary or correction scope.
	AttemptID     int64  // Original attempt.
	OperationID   string // Affected correction.
	TargetCursor  int64  // Referenced placement or admission.
	QueueRevision int64  // Queue revision after safe return.
	Returned      bool   // Whether claim positions were withdrawn.
	Status        string // Terminal delivery classification, if present.
	Diagnostic    string // Original delivery diagnostic.
}

// PendingOrigin gives a queued message its immutable creation coordinates.
type PendingOrigin struct {
	OperationID string               // Creating operation.
	AcceptedAt  mo.Option[time.Time] // Original acceptance time, if known.
}

// SteeringFacts is the bounded membership and exact total from one pinned cut.
type SteeringFacts struct {
	Items   []SteeringFact // Bodies loaded only for the requested page.
	Total   int64          // Exact unposted membership count.
	HasMore bool           // Whether another page follows.
}

// SteeringFact records a saved correction before it is posted.
type SteeringFact struct {
	Correction      chat.Correction      // Saved body and eligibility state.
	AdmissionCursor int64                // Stable admission position.
	AcceptedAt      mo.Option[time.Time] // Original acceptance time, if known.
}

// Terminal delivery classifications are shared by the pending and posted views.
const (
	notDelivered = "not_delivered"
	canceled     = "canceled"
	uncertain    = "uncertain"
)

// correctionException maps a persisted correction result without using its saved text.
func correctionException(disposition, diagnostic string) mo.Option[web.OutgoingException] {
	switch disposition {
	case chat.Failed:
		return outgoingException(notDelivered, diagnostic)
	case chat.Uncertain:
		return outgoingException(uncertain, diagnostic)
	default:
		return mo.None[web.OutgoingException]()
	}
}

// outgoingException preserves an original diagnostic when a terminal classification exists.
func outgoingException(status, diagnostic string) mo.Option[web.OutgoingException] {
	return mo.TupleToOption(web.OutgoingException{
		Status:     status,
		Diagnostic: diagnostic,
	}, status != "")
}

// promptOrigin identifies durable outgoing kinds, including preserved legacy placements.
func promptOrigin(kind execution.EventKind) web.OutgoingOrigin {
	if kind == execution.OrdinaryPosted || kind == execution.InputSent {
		return web.OrdinaryOutgoing
	}
	if kind == execution.SteerPosted || kind == execution.TurnSteered {
		return web.SteerOutgoing
	}
	return ""
}

// projectOutgoing derives the read state from persisted delivery without altering its saved body.
func projectOutgoing(row *ActivityRow) mo.Option[web.Outgoing] {
	fact := row.Outgoing
	origin := promptOrigin(row.Kind)
	var exception mo.Option[web.OutgoingException]
	var pending bool
	switch origin {
	case web.OrdinaryOutgoing:
		switch row.Chat.OrEmpty().Delivery {
		case execution.Preparing, execution.Dispatching:
			pending = fact.Active
		case execution.Refused:
			exception = outgoingException(notDelivered, fact.Diagnostic)
		case execution.Canceled:
			exception = outgoingException(canceled, fact.Diagnostic)
		case execution.Uncertain:
			exception = outgoingException(uncertain, fact.Diagnostic)
		case execution.Queued, execution.Acknowledged:
		}
	case web.SteerOutgoing:
		exception = correctionException(fact.Disposition, fact.Diagnostic)
	default:
		return mo.None[web.Outgoing]()
	}
	return mo.Some(web.Outgoing{
		Origin:          origin,
		OperationID:     fact.OperationID,
		AcceptedAt:      fact.AcceptedAt,
		QueueRevision:   fact.QueueRevision,
		PendingDelivery: pending,
		Exception:       exception,
	})
}

// projectOutgoingChange keeps transport progress distinct from the referenced position.
func projectOutgoingChange(row *ActivityRow) mo.Option[web.OutgoingChange] {
	fact, ok := row.OutgoingChange.Get()
	if !ok {
		return mo.None[web.OutgoingChange]()
	}
	return mo.Some(web.OutgoingChange{
		Origin:        web.OutgoingOrigin(fact.Origin),
		AttemptID:     fact.AttemptID,
		OperationID:   fact.OperationID,
		TargetCursor:  fact.TargetCursor,
		QueueRevision: fact.QueueRevision,
		Returned:      fact.Returned,
		Exception:     outgoingException(fact.Status, fact.Diagnostic),
	})
}
