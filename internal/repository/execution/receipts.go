package execution

import (
	"context"
	"database/sql"
	"encoding/json/v2"

	"github.com/n-r-w/subfleet/internal/domain/branch"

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
	apply func(*sql.Tx, *chat.Receipt) (chat.State, error),
) (chat.Receipt, bool, error) {
	var receipt chat.Receipt
	var replay bool
	err := s.db.Transact(ctx, func(tx *sql.Tx) error {
		var err error
		receipt, replay, err = changeTx(ctx, tx, intent, apply)
		return err
	})
	return receipt, replay, err
}

// changeTx admits an operation using its caller's writer transaction.
func changeTx(
	ctx context.Context,
	tx *sql.Tx,
	intent mo.Option[chat.Intent],
	apply func(*sql.Tx, *chat.Receipt) (chat.State, error),
) (chat.Receipt, bool, error) {
	i, web := intent.Get()
	var receipt chat.Receipt
	var replay bool
	admit := func() error {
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
		state, err := apply(tx, &receipt)
		if err != nil {
			return err
		}
		receipt.TaskID = state.ID
		receipt.Epoch = state.Epoch
		receipt.CommittedSteeringRevision = state.Controls.SteeringRevision
		if !web {
			return nil
		}
		return writeAdmittedReceipt(ctx, tx, i, state, &receipt)
	}
	err := admit()
	return receipt, replay, err
}

// writeAdmittedReceipt stores the admitted intent and initial operation-specific coordinates.
func writeAdmittedReceipt(
	ctx context.Context,
	tx *sql.Tx,
	i chat.Intent,
	state chat.State,
	receipt *chat.Receipt,
) error {
	receipt.Kind = i.Kind
	receipt.Disposition = chat.Done
	var capabilityRevision int64
	var binding mo.Option[chat.PromptBinding]
	var actionText mo.Option[string]
	switch i.Kind {
	case branch.Stop:
		receipt.Disposition = branch.Stopping
	case chat.Create, chat.Open, chat.Compact:
		receipt.Disposition = chat.Admitted
	case chat.Send, chat.Resume:
		if i.Kind == chat.Resume {
			receipt.Revision = state.Controls.QueueRevision
		}
		receipt.Disposition = chat.Admitted
		receipt.AttemptID = state.Version.AttemptID
		receipt.Delivery = state.Delivery
	case chat.Steer:
		actionText = mo.Some(receipt.Text)
		capabilityRevision = state.Controls.Capabilities.Revision
		binding = receipt.Binding
		receipt.Disposition = chat.Admitted
		receipt.Text = ""
	case chat.Native:
		action := state.Active.OrEmpty()
		receipt.Text = action.Text
		// An empty string distinguishes image-only steering from ordinary input.
		actionText = mo.Some(action.Text)
		receipt.Images = action.Images
		receipt.AttemptID = action.AttemptID
		capabilityRevision = action.CapabilityRevision
		binding = action.Binding
		receipt.Disposition = chat.Admitted
	case chat.Settings:
		receipt.Revision = state.Controls.SettingsRevision
	}
	var savedImages []chat.Image
	if i.Kind == chat.Steer || i.Kind == chat.Native {
		savedImages = receipt.Images
	}
	images, err := json.Marshal(savedImages)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(binding)
	if err != nil {
		return err
	}
	const insert = `INSERT INTO managed_operations(id,kind,target,digest,owner,epoch,attempt_id,
 disposition,item_id,revision,run_id,input,capability_revision,images,binding,accepted_at_ms)
 VALUES(?,?,?,?,?,?,nullif(?,0),?,nullif(?,0),nullif(?,0),nullif(?,''),?,?,?,?,?)`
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
		receipt.ItemID,
		receipt.Revision,
		receipt.RunID,
		actionText,
		capabilityRevision,
		string(images), string(raw), receipt.AcceptedAtMS,
	)
	return err
}

// finishReceipts updates disposition and diagnostic on open create/open or input operation receipts.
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
 WHERE owner=? AND disposition=? AND attempt_id=? AND input IS NULL`
		_, err := tx.ExecContext(ctx, update, c.FinishInput, v.Diagnostic, v.ID, chat.Admitted, v.Version.AttemptID)
		return err
	}
	return nil
}
