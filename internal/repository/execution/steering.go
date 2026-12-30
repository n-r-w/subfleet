package execution

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/repository/activity"
	uc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// expiredCorrection diagnoses non-delivery after the original reply's native target ends.
const expiredCorrection = "original reply ended before correction delivery was confirmed"

// storeSteering applies grants, saved-content changes and placements under the conversation writer lock.
func storeSteering(
	ctx context.Context,
	tx *sql.Tx,
	prev uc.ManagedRecord,
	c uc.ManagedChange,
	stamp int64,
) (bool, error) {
	v, p := c.Record.State, prev.State
	terminal := c.FinishInput != ""
	closed := v.ClosedToCorrections && !p.ClosedToCorrections
	changed, err := mutateSteering(ctx, tx, prev, c, stamp)
	if err != nil {
		return false, err
	}
	changed = changed || closed || steeringReadinessChanged(prev, c)
	if !reconcileCorrections(c, closed) {
		return changed, nil
	}
	corrections, err := unpostedCorrections(ctx, tx, p.ID, p.Version.AttemptID)
	if err != nil {
		return false, err
	}
	settled, err := settleCorrections(ctx, tx, prev, c, corrections, stamp)
	if err != nil {
		return false, err
	}
	if terminal || c.PlaceCorrections {
		posted, postErr := postCorrections(ctx, tx, p, corrections, stamp)
		return changed || settled || posted, postErr
	}
	return changed || settled, nil
}

// steeringReadinessChanged invalidates controls for a retained head on recovery bind or readiness.
func steeringReadinessChanged(prev uc.ManagedRecord, c uc.ManagedChange) bool {
	p, v := prev.State, c.Record.State
	return prev.HeadCorrection.IsSome() && (c.Bind != "" ||
		p.Status == chat.Starting && v.Status == chat.Working && v.Version.AttemptID == p.Version.AttemptID)
}

// reconcileCorrections indicates when compact unposted metadata is needed by the writer.
func reconcileCorrections(c uc.ManagedChange, closed bool) bool {
	return c.FinishInput != "" || c.ActionResult != "" || c.PlaceCorrections || closed
}

// mutateSteering persists a new admission, an edit, or a one-shot grant.
func mutateSteering(
	ctx context.Context,
	tx *sql.Tx,
	prev uc.ManagedRecord,
	c uc.ManagedChange,
	stamp int64,
) (bool, error) {
	v := c.Record.State
	var changed bool
	if admitted, ok := c.NewCorrection.Get(); ok {
		var item chat.Item
		item.ID, item.AttemptID = admitted.ID, admitted.AttemptID
		if _, err := activity.ManagedCursor(ctx, tx, v.ID, execution.SteerAdmitted, item, "", stamp); err != nil {
			return false, err
		}
		changed = true
	}
	if edit, ok := c.UpdatedCorrection.Get(); ok {
		if err := writeCorrection(ctx, tx, v.ID, prev.TargetCorrection.OrEmpty(), edit); err != nil {
			return false, err
		}
		changed = true
	}
	if c.AuthorizeCorrection != "" {
		if err := authorizeCorrection(ctx, tx, v.ID, prev.HeadCorrection.OrEmpty(), c.AuthorizeCorrection); err != nil {
			return false, err
		}
		changed = true
	}
	return changed, nil
}

// settleCorrections applies the individual outcome and the terminal or closure classification for the rest.
func settleCorrections(
	ctx context.Context,
	tx *sql.Tx,
	prev uc.ManagedRecord,
	c uc.ManagedChange,
	corrections []correctionMeta,
	stamp int64,
) (bool, error) {
	v := c.Record.State
	var changed bool
	for i := range corrections {
		meta := &corrections[i]
		if meta.disposition != chat.Admitted {
			continue
		}
		var result, cause string
		switch {
		case c.ActionResult != "" && meta.id == prev.HeadCorrection.OrEmpty().ID:
			result, cause = c.ActionResult, c.ActionError
		case c.FinishInput != "" || v.ClosedToCorrections && !meta.authorized:
			result, cause = chat.ExpireCorrection(meta.authorized), v.Diagnostic
			if cause == "" {
				cause = expiredCorrection
			}
		default:
			continue
		}
		if err := finishCorrection(
			ctx,
			tx,
			prev.State.ID,
			prev.State.Version.AttemptID,
			*meta,
			result,
			cause,
			stamp,
		); err != nil {
			return false, err
		}
		meta.disposition = result
		changed = true
	}
	return changed, nil
}

// postCorrections appends only the resolved prefix, in admission order.
func postCorrections(
	ctx context.Context,
	tx *sql.Tx,
	v chat.State,
	corrections []correctionMeta,
	stamp int64,
) (bool, error) {
	var posted bool
	for _, meta := range corrections {
		if meta.disposition == chat.Admitted {
			break
		}
		var item chat.Item
		item.ID, item.AttemptID = meta.id, v.Version.AttemptID
		if _, err := activity.ManagedCursor(ctx, tx, v.ID, execution.SteerPosted, item, "", stamp); err != nil {
			return false, err
		}
		posted = true
	}
	return posted, nil
}

// correctionMeta is sufficient to settle or place a correction without loading its attachments or body.
type correctionMeta struct {
	id          string // Operation identity.
	cursor      int64  // Original admission cursor.
	authorized  bool   // True if a native write may have happened.
	disposition string // Current delivery status.
}

// unpostedCorrections reads the complete ordered set of non-withdrawn corrections for one attempt.
func unpostedCorrections(ctx context.Context, tx *sql.Tx, owner string, attempt int64) (_ []correctionMeta, err error) {
	const query = `SELECT op.id,a.cursor,op.write_authorized,op.disposition FROM managed_operations op
 CROSS JOIN managed_events e ON e.owner=op.owner AND e.attempt_id=op.attempt_id AND e.item_id=op.id AND e.kind=?
 CROSS JOIN session_activity a ON a.managed_event=e.id WHERE op.owner=? AND op.attempt_id=? AND op.kind=?
 AND op.disposition<>? AND NOT EXISTS (SELECT 1 FROM managed_events p
 WHERE p.owner=e.owner AND p.attempt_id=e.attempt_id AND p.item_id=e.item_id AND p.kind=?) ORDER BY a.cursor`
	rows, err := tx.QueryContext(
		ctx,
		query,
		execution.SteerAdmitted,
		owner,
		attempt,
		chat.Steer,
		chat.Withdrawn,
		execution.SteerPosted,
	)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	var corrections []correctionMeta
	for rows.Next() {
		var c correctionMeta
		if readErr := rows.Scan(&c.id, &c.cursor, &c.authorized, &c.disposition); readErr != nil {
			return nil, readErr
		}
		corrections = append(corrections, c)
	}
	return corrections, rows.Err()
}

// finishCorrection records a single terminal outcome and references the exception in the live stream.
func finishCorrection(
	ctx context.Context,
	tx *sql.Tx,
	owner string,
	attempt int64,
	meta correctionMeta,
	result, cause string,
	stamp int64,
) error {
	const finish = `UPDATE managed_operations SET disposition=?,diagnostic=nullif(?,''),edit_owner=NULL
 WHERE owner=? AND id=? AND attempt_id=? AND disposition=?`
	if _, err := tx.ExecContext(ctx, finish, result, cause, owner, meta.id, attempt, chat.Admitted); err != nil {
		return err
	}
	if result == chat.Done {
		return nil
	}
	status := notDelivered
	if result == chat.Uncertain {
		status = uncertain
	}
	return recordOutgoingChange(ctx, tx, owner, outgoingChange{
		Origin:        steerOrigin,
		AttemptID:     attempt,
		OperationID:   meta.id,
		TargetCursor:  meta.cursor,
		QueueRevision: 0,
		Returned:      false,
		Exception: &outgoingException{
			Status:     status,
			Diagnostic: cause,
		},
	}, stamp)
}

// authorizeCorrection compare-and-sets the write fence for the selected revision and owner.
func authorizeCorrection(ctx context.Context, tx *sql.Tx, owner string, head chat.Correction, id string) error {
	const grant = `UPDATE managed_operations SET write_authorized=1 WHERE owner=? AND id=? AND attempt_id=?
 AND kind=? AND disposition=? AND edit_revision=? AND edit_owner IS NULL AND write_authorized=0`
	if head.ID != id {
		return uc.ErrStaleHandle
	}
	res, err := tx.ExecContext(ctx, grant, owner, id, head.AttemptID, chat.Steer, chat.Admitted, head.EditRevision)
	return checkSteeringWrite(res, err)
}

// writeCorrection applies a validated edit and removes only blobs replaced or withdrawn by that edit.
func writeCorrection(ctx context.Context, tx *sql.Tx, owner string, old, next chat.Correction) error {
	images, err := json.Marshal(next.Images)
	if err != nil {
		return err
	}
	binding, err := json.Marshal(next.Binding)
	if err != nil {
		return err
	}
	const update = `UPDATE managed_operations SET edit_revision=?,edit_owner=nullif(?,''),disposition=?,
 input=?,images=?,binding=? WHERE owner=? AND id=? AND kind=? AND attempt_id=? AND disposition=?
 AND edit_revision=? AND write_authorized=0`
	res, err := tx.ExecContext(
		ctx,
		update,
		next.EditRevision,
		next.EditOwner,
		next.Disposition,
		next.Text,
		string(images),
		string(binding),
		owner,
		old.ID,
		chat.Steer,
		old.AttemptID,
		chat.Admitted,
		old.EditRevision,
	)
	if writeErr := checkSteeringWrite(res, err); writeErr != nil {
		return writeErr
	}
	const remove = `DELETE FROM managed_image_blobs WHERE owner=? AND part_id=?`
	for _, part := range old.Images {
		if !slices.Contains(next.Images, part) {
			if _, cleanupErr := tx.ExecContext(ctx, remove, owner, part.ID); cleanupErr != nil {
				return cleanupErr
			}
		}
	}
	return nil
}

// checkSteeringWrite prevents a failed compare-and-set from crossing the authorization barrier.
func checkSteeringWrite(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("read correction update count: %w", err)
	}
	if n != 1 {
		return uc.ErrStaleHandle
	}
	return nil
}
