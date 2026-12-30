package inspection

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/repository/activity"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// decodeOutgoingChange translates the stored reference without loading the target body.
func decodeOutgoingChange(raw string) (webmonitor.OutgoingChangeFact, error) {
	body, err := activity.DecodeOutgoingChange(raw)
	var exception activity.OutgoingException
	if body.Exception != nil {
		exception = *body.Exception
	}
	return webmonitor.OutgoingChangeFact{
		Origin:        body.Origin,
		AttemptID:     body.AttemptID,
		OperationID:   body.OperationID,
		TargetCursor:  body.TargetCursor,
		QueueRevision: body.QueueRevision,
		Returned:      body.Returned,
		Status:        exception.Status,
		Diagnostic:    exception.Diagnostic,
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
 AND e.item_id=op.id AND e.kind='` + string(execution.SteerAdmitted) + `'
 JOIN session_activity a ON a.managed_event=e.id
 WHERE op.owner=?1 AND op.attempt_id=?2 AND op.kind='steer' AND op.disposition!='withdrawn'
 AND NOT EXISTS (SELECT 1 FROM managed_events p WHERE p.owner=e.owner AND p.attempt_id=e.attempt_id
 AND p.item_id=e.item_id AND p.kind='` + string(execution.SteerPosted) + `')
 ), totals AS (SELECT count(*) AS total,count(*) FILTER (WHERE cursor>?3)>?4 AS more FROM pending),
 page AS MATERIALIZED (SELECT operation,cursor FROM pending WHERE cursor>?3 ORDER BY cursor LIMIT ?4)
 SELECT totals.total,totals.more,page.cursor,coalesce(op.id,''),coalesce(op.input,''),op.accepted_at_ms,
 coalesce(op.edit_revision,0),coalesce(op.edit_owner,''),coalesce(op.write_authorized,0),
 coalesce(op.disposition,''),coalesce(op.diagnostic,''),op.images,op.binding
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
