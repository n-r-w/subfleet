package viewrow

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// correctionFields selects the mutable body and write fence of a saved operation.
const correctionFields = `SELECT op.id,op.kind,coalesce(op.input,''),coalesce(op.attempt_id,0),
 coalesce(op.capability_revision,0),op.images,op.binding,op.edit_revision,coalesce(op.edit_owner,''),
 op.write_authorized,op.disposition,coalesce(op.diagnostic,'') FROM managed_operations op`

// headCorrectionQuery selects candidates before walking their admission events.
const headCorrectionQuery = correctionFields + ` CROSS JOIN managed_events e
 ON e.owner=op.owner AND e.attempt_id=op.attempt_id AND e.item_id=op.id AND e.kind=?
 CROSS JOIN session_activity a ON a.managed_event=e.id
 WHERE op.owner=? AND op.attempt_id=? AND op.disposition=? AND op.kind=? ORDER BY a.cursor LIMIT 1`

// HeadCorrection reads the oldest admitted correction, including a held or authorized head.
func HeadCorrection(ctx context.Context, tx *sql.Tx, owner string, attempt int64) (mo.Option[chat.Correction], error) {
	return scanCorrection(
		tx.QueryRowContext(
			ctx,
			headCorrectionQuery,
			execution.SteerAdmitted,
			owner,
			attempt,
			chat.Admitted,
			chat.Steer,
		),
	)
}

// TargetCorrection reads a specified correction rather than inferring the target from a mutation receipt.
func TargetCorrection(ctx context.Context, tx *sql.Tx, owner, id string) (mo.Option[chat.Correction], error) {
	const query = correctionFields + ` WHERE op.owner=? AND op.id=? AND op.kind=?`
	return scanCorrection(tx.QueryRowContext(ctx, query, owner, id, chat.Steer))
}

// scanCorrection treats absence as a missing selection, preserving database errors.
func scanCorrection(row *sql.Row) (mo.Option[chat.Correction], error) {
	var c chat.Correction
	var images, binding []byte
	err := row.Scan(&c.ID, &c.Kind, &c.Text, &c.AttemptID, &c.CapabilityRevision, &images, &binding,
		&c.EditRevision, &c.EditOwner, &c.WriteAuthorized, &c.Disposition, &c.Diagnostic)
	if errors.Is(err, sql.ErrNoRows) {
		return mo.None[chat.Correction](), nil
	}
	if err != nil {
		return mo.None[chat.Correction](), err
	}
	if decodeErr := json.Unmarshal(images, &c.Images); decodeErr != nil {
		return mo.None[chat.Correction](), decodeErr
	}
	if decodeErr := json.Unmarshal(binding, &c.Binding); decodeErr != nil {
		return mo.None[chat.Correction](), decodeErr
	}
	return mo.Some(c), nil
}
