package viewrow

import (
	"database/sql"
	"encoding/json/v2"
	"errors"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// ReceiptQuery is shared by independent reconciliation and transactional admission.
const ReceiptQuery = `WITH coordinates AS (
 SELECT op.*,
 coalesce((SELECT s.cursor FROM managed_events e JOIN session_activity s ON s.managed_event=e.id
  WHERE e.owner=op.owner AND e.attempt_id=op.attempt_id AND e.item_id=op.id
   AND e.kind='` + string(execution.SteerAdmitted) + `' AND op.kind='` + chat.Steer + `'),0) AS admission_cursor,
 coalesce((SELECT s.cursor FROM managed_events e JOIN session_activity s ON s.managed_event=e.id
  WHERE e.owner=op.owner AND e.attempt_id=op.attempt_id AND e.item_id=op.id
   AND e.kind='` + string(execution.SteerPosted) + `' AND s.visibility=0
   AND op.kind='` + chat.Steer + `'),0) AS steer_placement,
 coalesce((SELECT s.cursor FROM managed_members m JOIN managed_events e
  ON e.owner=m.owner AND e.attempt_id=m.attempt_id AND e.item_id=m.item_id
  JOIN session_activity s ON s.managed_event=e.id WHERE m.owner=op.owner AND m.attempt_id=op.attempt_id
  AND m.message_id=op.item_id AND op.kind='` + chat.Send + `' AND s.visibility=0 AND e.kind IN ('` +
	string(
		execution.OrdinaryPosted,
	) + `','` + string(execution.InputSent) + `') ORDER BY s.cursor LIMIT 1),0) AS send_placement
 FROM managed_operations op WHERE op.id=?), snapshot AS (
 SELECT *,kind='` + chat.Steer + `' AND disposition='` + chat.Admitted + `' AND steer_placement=0 AS hydrate
 FROM coordinates
 ) SELECT op.kind,op.target,op.digest,op.owner,op.epoch,coalesce(op.attempt_id,0),op.disposition,
 coalesce(op.diagnostic,''),coalesce(op.item_id,0),coalesce(op.revision,0),coalesce(op.run_id,''),
 CASE WHEN op.hydrate OR op.kind='` + chat.Native + `' THEN coalesce(op.input,'')
 WHEN op.disposition='` + chat.Failed + `' THEN coalesce(msg.body,'') ELSE '' END,
 coalesce(nullif(a.delivery,'returned'),''),
 CASE WHEN op.hydrate OR op.kind='` + chat.Native + `' THEN op.images ELSE coalesce(msg.images,'[]') END,
 op.accepted_at_ms,op.admission_cursor,op.steer_placement+op.send_placement,
 op.hydrate,CASE WHEN op.hydrate THEN op.edit_revision END,CASE WHEN op.hydrate THEN op.binding ELSE 'null' END,
 (SELECT json_group_array(json_object('ID',m.id,'Name',m.name,'Attempt',m.attempt,'Disposition',m.disposition,
 'Diagnostic',m.diagnostic,'StoppedBy',m.stopped_by,'Retained',json(CASE WHEN m.retained THEN 'true' ELSE 'false' END)))
 FROM stop_members m WHERE m.operation=op.id)
 FROM snapshot op
 LEFT JOIN managed_attempts a ON op.kind<>'` + chat.Steer + `' AND a.owner=op.owner AND a.id=op.attempt_id
 LEFT JOIN managed_messages msg ON op.kind='` + chat.Send + `' AND msg.owner=op.owner AND msg.id=op.item_id`

// Receipt treats an unclaimed operation as absent, not a rejected command.
func Receipt(row *sql.Row, id string) (chat.Intent, chat.Receipt, error) {
	var i chat.Intent
	var r chat.Receipt
	var images, binding, members []byte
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
		&r.Delivery,
		&images,
		&r.AcceptedAtMS,
		&r.AdmissionCursor,
		&r.PlacementCursor,
		&r.Hydrated,
		&r.EditRevision,
		&binding,
		&members,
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
	if decodeErr := json.Unmarshal(binding, &r.Binding); decodeErr != nil {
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
