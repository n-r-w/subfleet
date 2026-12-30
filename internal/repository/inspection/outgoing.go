package inspection

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// outgoingChangeBody is the compact JSON journal record for a live-only update.
type outgoingChangeBody struct {
	Origin        string                `json:"origin"`         // Ordinary or correction scope.
	AttemptID     int64                 `json:"attempt_id"`     // Original attempt.
	OperationID   string                `json:"operation_id"`   // Affected correction.
	TargetCursor  int64                 `json:"target_cursor"`  // Referenced placement or admission.
	QueueRevision int64                 `json:"queue_revision"` // Effective Queue revision following a safe return.
	Returned      bool                  `json:"returned"`       // Whether claim positions were withdrawn.
	Exception     outgoingExceptionBody `json:"exception"`      // Terminal exception, if present.
}

// outgoingExceptionBody retains the exact diagnostic in the journal reference.
type outgoingExceptionBody struct {
	Status     string `json:"status"`     // Terminal delivery classification.
	Diagnostic string `json:"diagnostic"` // Original cause.
}

// decodeOutgoingChange translates the stored reference without loading the target body.
func decodeOutgoingChange(raw string) (webmonitor.OutgoingChangeFact, error) {
	var body outgoingChangeBody
	err := json.Unmarshal([]byte(raw), &body)
	return webmonitor.OutgoingChangeFact{
		Origin:        body.Origin,
		AttemptID:     body.AttemptID,
		OperationID:   body.OperationID,
		TargetCursor:  body.TargetCursor,
		QueueRevision: body.QueueRevision,
		Returned:      body.Returned,
		Status:        body.Exception.Status,
		Diagnostic:    body.Exception.Diagnostic,
	}, err
}

// optionalTime translates stored acceptance timestamps without inventing legacy times.
func optionalTime(value sql.NullInt64) mo.Option[time.Time] {
	return mo.TupleToOption(time.UnixMilli(value.Int64).UTC(), value.Valid)
}

// ReadReturnedAttempt checks the sole positive evidence for a safe return at the detached anchor.
func (s *readSnapshot) ReadReturnedAttempt(ctx context.Context, id string, before int64) (mo.Option[int64], error) {
	const query = `SELECT e.attempt_id FROM session_activity a JOIN managed_events e ON e.id=a.managed_event
 WHERE a.cursor=? AND a.task_id=? AND a.visibility=2 AND e.kind='ordinary_posted'`
	var attempt int64
	err := s.tx.QueryRowContext(ctx, query, before-1, id).Scan(&attempt)
	if errors.Is(err, sql.ErrNoRows) {
		return mo.None[int64](), nil
	}
	return mo.TupleToOption(attempt, err == nil), err
}

// ReadPendingOrigins reads immutable Queue coordinates without fetching message bodies again.
func (s *readSnapshot) ReadPendingOrigins(
	ctx context.Context,
	id string,
) (_ map[int64]webmonitor.PendingOrigin, err error) {
	const query = `SELECT msg.id,coalesce(original.id,''),msg.accepted_at_ms FROM managed_messages msg ` +
		managedOrdinaryOrigin + ` WHERE msg.owner=? AND msg.pending=1`
	rows, err := s.tx.QueryContext(ctx, query, id)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	out := make(map[int64]webmonitor.PendingOrigin)
	for rows.Next() {
		var message int64
		var operation string
		var accepted sql.NullInt64
		if scanErr := rows.Scan(&message, &operation, &accepted); scanErr != nil {
			return nil, scanErr
		}
		out[message] = webmonitor.PendingOrigin{
			OperationID: operation,
			AcceptedAt:  optionalTime(accepted),
		}
	}
	return out, rows.Err()
}

// readSteeringSQL materializes membership coordinates before joining body or image fields.
const readSteeringSQL = `WITH pending AS MATERIALIZED (
 SELECT op.rowid AS operation, a.cursor FROM managed_operations op INDEXED BY managed_operation_attempt
 JOIN managed_events e ON e.owner=op.owner AND e.attempt_id=op.attempt_id
 AND e.item_id=op.id AND e.kind='steer_admitted'
 JOIN session_activity a ON a.managed_event=e.id
 WHERE op.owner=?1 AND op.attempt_id=?2 AND op.kind='steer' AND op.disposition!='withdrawn'
 AND NOT EXISTS (SELECT 1 FROM managed_events p WHERE p.owner=e.owner AND p.attempt_id=e.attempt_id
 AND p.item_id=e.item_id AND p.kind='steer_posted')
 ), totals AS (SELECT count(*) AS total,count(*) FILTER (WHERE cursor>?3)>?4 AS more FROM pending),
 page AS MATERIALIZED (SELECT operation,cursor FROM pending WHERE cursor>?3 ORDER BY cursor LIMIT ?4)
 SELECT totals.total,totals.more,page.cursor,coalesce(op.id,''),coalesce(op.input,''),op.accepted_at_ms,
 coalesce(op.edit_revision,0),coalesce(op.edit_owner,''),coalesce(op.write_authorized,0),
 coalesce(op.disposition,''),coalesce(op.diagnostic,''),op.images,op.binding,coalesce(op.capability_revision,0)
 FROM totals LEFT JOIN page ON 1 LEFT JOIN managed_operations op ON op.rowid=page.operation ORDER BY page.cursor`

// ReadSteering reads the exact total and at most limit saved correction bodies in admission order.
func (s *readSnapshot) ReadSteering(
	ctx context.Context,
	id string,
	attempt, after int64,
	limit int,
) (_ webmonitor.SteeringFacts, err error) {
	rows, err := s.tx.QueryContext(ctx, readSteeringSQL, id, attempt, after, limit)
	if err != nil {
		return webmonitor.SteeringFacts{}, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var page webmonitor.SteeringFacts
	for rows.Next() {
		var fact webmonitor.SteeringFact
		var cursor, accepted sql.NullInt64
		var images, binding []byte
		c := &fact.Correction
		if scanErr := rows.Scan(
			&page.Total,
			&page.HasMore,
			&cursor,
			&c.ID,
			&c.Text,
			&accepted,
			&c.EditRevision,
			&c.EditOwner,
			&c.WriteAuthorized,
			&c.Disposition,
			&c.Diagnostic,
			&images,
			&binding,
			&c.CapabilityRevision,
		); scanErr != nil {
			return webmonitor.SteeringFacts{}, scanErr
		}
		if !cursor.Valid {
			continue
		}
		fact.AdmissionCursor, fact.AcceptedAt = cursor.Int64, optionalTime(accepted)
		c.Kind, c.AttemptID = chat.Steer, attempt
		if decodeErr := json.Unmarshal(images, &c.Images); decodeErr != nil {
			return webmonitor.SteeringFacts{}, decodeErr
		}
		if decodeErr := json.Unmarshal(binding, &c.Binding); decodeErr != nil {
			return webmonitor.SteeringFacts{}, decodeErr
		}
		page.Items = append(page.Items, fact)
	}
	return page, rows.Err()
}
