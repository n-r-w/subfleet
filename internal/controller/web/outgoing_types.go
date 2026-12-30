package web

import (
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
)

// OutgoingOrigin distinguishes ordinary instructions from corrections.
type OutgoingOrigin string

// Outgoing origins address disjoint prompt identities.
const (
	OrdinaryOutgoing OutgoingOrigin = "ordinary"
	SteerOutgoing    OutgoingOrigin = "steer"
)

// OutgoingException describes a terminal delivery result with its original diagnostic.
type OutgoingException struct {
	Status     string // Terminal delivery classification.
	Diagnostic string // Original diagnostic.
}

// Outgoing is the committed body at a single transcript position.
type Outgoing struct {
	Origin          OutgoingOrigin               // Ordinary or correction placement.
	OperationID     string                       // Creating operation, when recorded.
	AcceptedAt      mo.Option[time.Time]         // Original server acceptance time.
	QueueRevision   int64                        // Queue revision of the claim, zero when not recorded.
	PendingDelivery bool                         // Whether ordinary native acceptance is still pending.
	Exception       mo.Option[OutgoingException] // Terminal exception, if any.
}

// OutgoingChange refers to a return or exception without carrying message content.
type OutgoingChange struct {
	Origin        OutgoingOrigin               // Scope of the update.
	AttemptID     int64                        // Original attempt.
	OperationID   string                       // Correction operation when scoped to Steer.
	TargetCursor  int64                        // Referenced placement or admission, if known.
	QueueRevision int64                        // Effective Queue revision following a safe return.
	Returned      bool                         // Whether ordinary placements were safely returned.
	Exception     mo.Option[OutgoingException] // Terminal exception, if any.
}

// PendingOrigin gives a Queue item its durable creation coordinates.
type PendingOrigin struct {
	OperationID string               // Creating submission operation.
	AcceptedAt  mo.Option[time.Time] // Original acceptance time, when recorded.
}

// SteeringQuery identifies a bounded page in admission order.
type SteeringQuery struct {
	ID          string // Task identifier.
	AfterCursor int64  // Exclusive lower bound.
	Limit       int    // Maximum result size.
}

// SteeringItem is a saved but unposted correction with authoritative actions.
type SteeringItem struct {
	Correction      chat.Correction              // Saved body and write fence.
	AdmissionCursor int64                        // Stable admission position.
	AcceptedAt      mo.Option[time.Time]         // Original acceptance time.
	CanEdit         bool                         // Whether the correction admits an edit.
	CanWithdraw     bool                         // Whether the correction admits withdrawal.
	Exception       mo.Option[OutgoingException] // Terminal exception, if any.
}

// SteeringPage is a pinned view of pending corrections.
type SteeringPage struct {
	Items    []SteeringItem // Requested slice in admission order.
	Total    int64          // Total unposted corrections at this cut.
	Revision int64          // Steering revision at the same cut.
	HasMore  bool           // Whether a later page exists.
}
