package execution

import (
	"context"
	"database/sql"

	"github.com/n-r-w/subfleet/internal/repository/execution/viewrow"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// change claims the ID only with the admitted transition. A replay returns
// before checking current availability, which may have changed since admission.
func (s *Service) change(
	ctx context.Context,
	intent mo.Option[chat.Intent],
	apply func(*sql.Tx) (chat.State, error),
) (chat.Receipt, bool, error) {
	i, web := intent.Get()
	var receipt chat.Receipt
	var replay bool
	err := s.db.Transact(ctx, func(tx *sql.Tx) error {
		if web {
			prior, current, readErr := viewrow.Receipt(tx.QueryRowContext(ctx, viewrow.ReceiptQuery, i.ID), i.ID)
			if readErr != nil {
				return readErr
			}
			if current.OperationID != "" {
				if prior != i {
					return chat.ErrConflict
				}
				replay = true
				receipt = current
				return nil
			}
			receipt.OperationID = i.ID
		}
		state, err := apply(tx)
		if err != nil || !web {
			return err
		}
		receipt.TaskID = state.ID
		receipt.Epoch = state.Epoch
		receipt.Kind = i.Kind
		receipt.Disposition = chat.Admitted
		if i.Kind == chat.Send {
			receipt.AttemptID = state.Version.AttemptID
		}
		if i.Kind == chat.Rename {
			receipt.Disposition = chat.Done
		}
		const insert = `INSERT INTO managed_operations(id,kind,target,digest,owner,epoch,attempt_id,disposition)
 VALUES(?,?,?,?,?,?,nullif(?,0),?)`
		_, err = tx.ExecContext(
			ctx,
			insert,
			i.ID,
			i.Kind,
			i.Target,
			i.Digest,
			state.ID,
			state.Epoch,
			receipt.AttemptID,
			receipt.Disposition,
		)
		return err
	})
	return receipt, replay, err
}

func finishReceipts(ctx context.Context, tx *sql.Tx, c uc.ManagedChange) error {
	v := c.Record.State
	if c.FinishOpen != "" {
		const update = `UPDATE managed_operations SET disposition=?,diagnostic=nullif(?,'')
 WHERE owner=? AND disposition=? AND kind IN (?,?)`
		if _, err := tx.ExecContext(
			ctx,
			update,
			c.FinishOpen,
			v.Diagnostic,
			v.ID,
			chat.Admitted,
			chat.Create,
			chat.Open,
		); err != nil {
			return err
		}
	}
	if c.FinishInput != "" {
		const update = `UPDATE managed_operations SET disposition=?,diagnostic=nullif(?,'')
 WHERE owner=? AND disposition=? AND attempt_id=?`
		_, err := tx.ExecContext(ctx, update, c.FinishInput, v.Diagnostic, v.ID, chat.Admitted, v.Version.AttemptID)
		return err
	}
	return nil
}
