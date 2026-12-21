package execution

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/n-r-w/subfleet/internal/usecase/status"
)

// ClaimDeliveries claims the entire wait batch or rolls back on the first contention.
func (s *Service) ClaimDeliveries(ctx context.Context, claims []status.DeliveryClaim, at time.Time) error {
	return s.db.Transact(ctx, func(tx *sql.Tx) error {
		for _, claim := range claims {
			claimed, err := markAttemptDelivered(ctx, tx, claim.SessionID, claim.AttemptID, at.UnixMilli())
			if err != nil {
				return err
			}
			if !claimed {
				return status.ErrClaimContended
			}
		}
		return ctx.Err()
	})
}

// ConsumeDelivery marks an observed stop without changing an existing delivery timestamp.
func (s *Service) ConsumeDelivery(ctx context.Context, sessionID string, attemptID int64, at time.Time) error {
	return s.db.Transact(ctx, func(tx *sql.Tx) error {
		_, err := markAttemptDelivered(ctx, tx, sessionID, attemptID, at.UnixMilli())
		return err
	})
}

// markAttemptDelivered marks one durable attempt only when it has not been delivered.
func markAttemptDelivered(ctx context.Context, tx *sql.Tx, sessionID string, attemptID, atMs int64) (bool, error) {
	const update = `UPDATE execution_attempts SET delivered_at_ms=?
 WHERE session_id=? AND attempt_id=? AND delivered_at_ms IS NULL`
	result, err := tx.ExecContext(ctx, update, atMs, sessionID, attemptID)
	if err != nil {
		return false, fmt.Errorf("mark session %s attempt %d delivered: %w", sessionID, attemptID, err)
	}
	n, err := result.RowsAffected()
	return n == 1, err
}
