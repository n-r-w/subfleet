package execution

import (
	"context"
	"database/sql"
	"encoding/json/v2"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/repository/activity"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// Outgoing origins and exception status values form the compact activity payload.
const (
	ordinaryOrigin = "ordinary"
	steerOrigin    = "steer"
	notDelivered   = "not_delivered"
	canceled       = "canceled"
	uncertain      = "uncertain"
)

// outgoingException records the message's exceptional delivery result and original diagnostic.
type outgoingException struct {
	Status     string `json:"status"`     // Delivery status, independent of the reply result.
	Diagnostic string `json:"diagnostic"` // Complete original cause.
}

// outgoingChange is a cursor-bearing live update with no copy of the message body.
type outgoingChange struct {
	Origin        string             `json:"origin"`                  // Ordinary attempt or correction scope.
	AttemptID     int64              `json:"attempt_id"`              // Original reply attempt.
	OperationID   string             `json:"operation_id,omitempty"`  // Affected Steer operation, if any.
	TargetCursor  int64              `json:"target_cursor,omitzero"`  // Cursor used to locate the exception.
	QueueRevision int64              `json:"queue_revision,omitzero"` // Membership revision on safe return.
	Returned      bool               `json:"returned,omitzero"`       // Positive safe-return fact.
	Exception     *outgoingException `json:"exception,omitempty"`     // Terminal delivery exception, if any.
}

// postOrdinary assigns one position to every frozen member, in dispatch order.
func postOrdinary(ctx context.Context, tx *sql.Tx, r uc.ManagedRecord, stamp int64) error {
	for n := range r.Messages {
		if _, err := activity.ManagedCursor(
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
	fact := outgoingChange{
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
		var status string
		switch v.Delivery {
		case execution.Refused:
			status = notDelivered
		case execution.Canceled:
			status = canceled
		case execution.Uncertain:
			status = uncertain
		case execution.Preparing, execution.Dispatching, execution.Queued, execution.Acknowledged:
			return nil
		}
		if status == "" {
			return nil
		}
		cursor, err := firstOrdinaryPlacement(ctx, tx, v.ID, fact.AttemptID)
		if err != nil {
			return err
		}
		fact.TargetCursor = cursor
		fact.Exception = &outgoingException{
			Status:     status,
			Diagnostic: v.Diagnostic,
		}
	}
	return recordOutgoingChange(ctx, tx, v.ID, fact, stamp)
}

// recordOutgoingChange writes a live-only fact without entering the terminal turn-outcome feed.
func recordOutgoingChange(ctx context.Context, tx *sql.Tx, owner string, fact outgoingChange, stamp int64) error {
	body, err := json.Marshal(fact)
	if err != nil {
		return err
	}
	var item chat.Item
	item.ID, item.AttemptID, item.Text = fact.OperationID, fact.AttemptID, string(body)
	_, err = activity.ManagedCursor(ctx, tx, owner, execution.OutgoingChange, item, "", stamp)
	return err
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
