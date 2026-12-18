package viewrow

import (
	"database/sql"
	"encoding/json/v2"
	"errors"

	"github.com/n-r-w/subfleet/internal/domain/chat"
)

// ReceiptQuery is shared by independent reconciliation and transactional admission.
const ReceiptQuery = `SELECT op.kind,op.target,op.digest,op.owner,op.epoch,coalesce(op.attempt_id,0),op.disposition,
 coalesce(op.diagnostic,''),coalesce(op.item_id,0),coalesce(op.revision,0),coalesce(op.run_id,''),
 coalesce(op.input,msg.body,''),coalesce(a.delivery,''),coalesce(msg.images,op.images),
 (SELECT json_group_array(json_object('ID',m.id,'Name',m.name,'Attempt',m.attempt,'Disposition',m.disposition,
 'Diagnostic',m.diagnostic,'StoppedBy',m.stopped_by,'Retained',json(CASE WHEN m.retained THEN 'true' ELSE 'false' END)))
 FROM stop_members m WHERE m.operation=op.id)
 FROM managed_operations op
 LEFT JOIN managed_attempts a ON op.input IS NULL AND a.owner=op.owner AND a.id=op.attempt_id
 LEFT JOIN managed_messages msg ON op.kind='` + chat.Send + `' AND op.disposition='` + chat.Failed + `'
 AND msg.owner=a.owner AND msg.id=a.message_id
 WHERE op.id=?`

// Receipt treats an unclaimed operation as absent, not a rejected command.
func Receipt(row *sql.Row, id string) (chat.Intent, chat.Receipt, error) {
	var i chat.Intent
	var r chat.Receipt
	var images, members []byte
	err := row.Scan(
		&i.Kind,
		&i.Target,
		&i.Digest,
		&r.TaskID,
		&r.Epoch,
		&r.AttemptID,
		&r.Disposition,
		&r.Diagnostic,
		&r.ItemID,
		&r.Revision,
		&r.RunID,
		&r.Text,
		&r.Delivery, &images, &members,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return i, r, nil
	}
	if err != nil {
		return i, r, err
	}
	if decodeErr := json.Unmarshal(images, &r.Images); decodeErr != nil {
		return i, r, decodeErr
	}
	if decodeErr := json.Unmarshal(members, &r.Members); decodeErr != nil {
		return i, r, decodeErr
	}
	i.ID = id
	r.OperationID = id
	r.Kind = i.Kind
	return i, r, err
}
