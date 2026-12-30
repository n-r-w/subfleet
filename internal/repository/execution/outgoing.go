package execution

import (
	"context"
	"database/sql"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/repository/activity"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// Outgoing origins distinguish ordinary attempts from corrections in the activity payload.
const (
	ordinaryOrigin = "ordinary"
	steerOrigin    = "steer"
)

// postOrdinary assigns one position to every frozen member, in dispatch order.
func postOrdinary(ctx context.Context, tx *sql.Tx, r uc.ManagedRecord, stamp int64) error {
	for n := range r.Messages {
		if err := activity.ManagedAt(
			ctx,
			tx,
			r.State.ID,
			execution.OrdinaryPosted,
			r.Instruction(n),
			"",
			stamp,
		); err != nil {
			return err
		}
	}
	return nil
}

// firstOrdinaryPlacement resolves the preserved visible placement for new and upgraded attempts.
func firstOrdinaryPlacement(ctx context.Context, tx *sql.Tx, owner string, attempt int64) (int64, error) {
	const query = `SELECT a.cursor FROM managed_events e JOIN session_activity a ON a.managed_event=e.id
 WHERE e.owner=? AND e.attempt_id=? AND a.visibility=? AND e.kind IN (?,?) ORDER BY a.cursor LIMIT 1`
	var cursor int64
	err := tx.QueryRowContext(ctx, query, owner, attempt, activity.HistoryAndLive, execution.OrdinaryPosted,
		execution.InputSent).Scan(&cursor)
	return cursor, err
}

// ordinaryTerminal suppresses safe returns or emits one failure reference across all members of the attempt.
func ordinaryTerminal(ctx context.Context, tx *sql.Tx, c uc.ManagedChange, queueRevision, stamp int64) error {
	v := c.Record.State
	fact := activity.OutgoingChange{
		Origin:        ordinaryOrigin,
		AttemptID:     v.Version.AttemptID,
		OperationID:   "",
		TargetCursor:  0,
		QueueRevision: 0,
		Returned:      false,
		Exception:     nil,
	}
	if len(c.Restored) > 0 {
		const suppress = `UPDATE session_activity SET visibility=? WHERE managed_event IN (
 SELECT id FROM managed_events WHERE owner=? AND attempt_id=? AND kind=?)`
		if _, err := tx.ExecContext(
			ctx,
			suppress,
			activity.Internal,
			v.ID,
			fact.AttemptID,
			execution.OrdinaryPosted,
		); err != nil {
			return err
		}
		fact.Returned, fact.QueueRevision = true, queueRevision
	} else {
		status := chat.OrdinaryException(v.Delivery)
		if status == "" {
			return nil
		}
		cursor, err := firstOrdinaryPlacement(ctx, tx, v.ID, fact.AttemptID)
		if err != nil {
			return err
		}
		fact.TargetCursor = cursor
		fact.Exception = &activity.OutgoingException{
			Status:     status,
			Diagnostic: v.Diagnostic,
		}
	}
	return recordOutgoingChange(ctx, tx, v.ID, fact, stamp)
}

// recordOutgoingChange writes a live-only fact without entering the terminal turn-outcome feed.
func recordOutgoingChange(
	ctx context.Context,
	tx *sql.Tx,
	owner string,
	fact activity.OutgoingChange,
	stamp int64,
) error {
	body, err := fact.Encode()
	if err != nil {
		return err
	}
	var item chat.Item
	item.ID, item.AttemptID, item.Text = fact.OperationID, fact.AttemptID, string(body)
	return activity.ManagedAt(ctx, tx, owner, execution.OutgoingChange, item, "", stamp)
}

// commitCoordinates returns enough persisted information to present the newly committed input.
func commitCoordinates(
	ctx context.Context, tx *sql.Tx, receipt *chat.Receipt, c uc.ManagedChange, v chat.State, kind string, stamp int64,
) error {
	if next, ok := c.UpdatedCorrection.Get(); ok {
		receipt.Revision = next.EditRevision
	}
	switch kind {
	case chat.Send, chat.Queue:
		var msg chat.Message
		if kind == chat.Send {
			msg = c.Record.Messages[0]
			var err error
			receipt.PlacementCursor, err = firstOrdinaryPlacement(ctx, tx, v.ID, v.Version.AttemptID)
			if err != nil {
				return err
			}
		} else {
			msg = c.Pending.OrEmpty()
			receipt.QueueRevision = v.Controls.QueueRevision
		}
		const accepted = `UPDATE managed_messages SET accepted_at_ms=? WHERE owner=? AND id=? AND accepted_at_ms IS NULL`
		if _, err := tx.ExecContext(ctx, accepted, stamp, v.ID, msg.ID); err != nil {
			return err
		}
		receipt.AcceptedAtMS, receipt.Images, receipt.Binding = mo.Some(stamp), msg.Images, msg.Binding
	case chat.Steer:
		correction := c.NewCorrection.OrEmpty()
		receipt.AcceptedAtMS, receipt.EditRevision = mo.Some(stamp), mo.Some(correction.EditRevision)
		receipt.AttemptID, receipt.Text, receipt.Images, receipt.Binding = correction.AttemptID,
			correction.Text, correction.Images, correction.Binding
		const query = `SELECT a.cursor FROM managed_events e JOIN session_activity a ON a.managed_event=e.id
 WHERE e.owner=? AND e.attempt_id=? AND e.item_id=? AND e.kind=?`
		return tx.QueryRowContext(ctx, query, v.ID, correction.AttemptID, correction.ID, execution.SteerAdmitted).
			Scan(&receipt.AdmissionCursor)
	}
	return nil
}
