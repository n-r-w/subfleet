package status

import (
	"context"
	"errors"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
)

//go:generate go tool mockgen -destination=interfaces_mock_test.go -package=status -build_constraint=!integration . SessionReader,LiveObserver,DeliveryClaimer

// ErrClaimContended reports that a competing observer delivered part of the batch.
var ErrClaimContended = errors.New("wait delivery claim contended")

// DeliveryClaim identifies the durable attempt owning one visible outcome.
type DeliveryClaim struct {
	// SessionID identifies the session globally.
	SessionID string
	// AttemptID identifies the result within the session.
	AttemptID int64
}

// DeliveryClaimer records an entire batch or returns an error without delivering any part of it.
type DeliveryClaimer interface {
	ClaimDeliveries(ctx context.Context, claims []DeliveryClaim, at time.Time) error
}

// SessionReader reads committed owner-scoped session snapshots.
type SessionReader interface {
	ReadSessions(ctx context.Context, owner, localID string) ([]delegation.View, error)
}

// LiveObserver exposes live write-fault overlays and committed-state wakeups.
//
// Temporal invariant: callers waiting on changes must call SubscribeChanges before ReadSessions
// so no commit or write fault can be missed between reading and sleeping. When overlaying a live
// write fault during Wait, callers must apply it only when view.Outcome.IsNone() &&
// view.Version == fault.Version so a fault from a newer turn cannot settle an older snapshot;
// the pre-subscribed wake channel guarantees Wait will reread the newer committed state.
type LiveObserver interface {
	WriteFault(sessionID string) (delegation.View, bool)
	SubscribeChanges() <-chan struct{}
}
