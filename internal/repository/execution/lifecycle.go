package execution

import (
	"context"
	"database/sql"

	"github.com/google/uuid"
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	uc "github.com/n-r-w/subfleet/internal/usecase/lifecycle"
)

// ReadLifecycleRoot pins the owner and descendants to the caller's transaction.
func (s *Service) ReadLifecycleRoot(
	ctx context.Context,
	tx *sql.Tx,
	id string,
	managed, archived bool,
) (uc.RootWork, error) {
	var work uc.RootWork
	work.Generation.ID = id
	if managed {
		record, err := readChatRecord(ctx, tx, id, true)
		if err != nil {
			return work, err
		}
		work.Generation = record.Generation()
		work.ChatState = record.State
		if !archived {
			const stopping = `SELECT EXISTS(SELECT 1 FROM managed_operations WHERE owner=? AND kind=? AND disposition=?)`
			if stopErr := tx.QueryRowContext(ctx, stopping, id, branch.Stop, branch.Stopping).
				Scan(&work.OwnerStopping); stopErr != nil {
				return work, stopErr
			}
		}
	}
	facts, err := lineageFacts(ctx, tx, id)
	work.Lineage = facts
	return work, err
}

// WriteLifecycleFence allocates a receipt and writes the approved transition atomically.
func (s *Service) WriteLifecycleFence(ctx context.Context, tx *sql.Tx, fence uc.LifecycleFence) error {
	id := fence.ID
	intent := chat.Intent{
		ID:     uuid.NewString(),
		Kind:   branch.Stop,
		Target: id,
		Digest: "",
	}
	_, err := changeTx(ctx, tx, mo.Some(intent), func(tx *sql.Tx, receipt *chat.Receipt) (chat.State, error) {
		return fence.NextState, writeStopAdmission(
			ctx,
			tx,
			intent.ID,
			fence.Plan,
			fence.PrevState,
			fence.NextState,
			receipt,
		)
	})
	return err
}
