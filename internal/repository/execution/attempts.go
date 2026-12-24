package execution

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/repository/activity"
	"github.com/n-r-w/subfleet/internal/repository/execution/viewrow"
)

// AdmitAttempt fences a follow-up before preparation, without publishing an input or changing the result.
func (s *Service) AdmitAttempt(
	ctx context.Context, state execution.State, promptNumber int64, callID mo.Option[string],
) error {
	const admit = `UPDATE sessions SET execution_revision=?, attempt_id=?
 WHERE id=? AND execution_revision=? AND attempt_id=?`
	return s.db.Transact(ctx, func(tx *sql.Tx) error {
		if err := sessionFence(ctx, tx, state.ID); err != nil {
			return err
		}
		const checkout = "SELECT orchestrator_id, physical_cwd FROM sessions WHERE id=?"
		var owner, physicalCWD string
		if err := tx.QueryRowContext(ctx, checkout, state.ID).Scan(&owner, &physicalCWD); err != nil {
			return err
		}
		if err := checkOwnerCheckout(ctx, tx, owner, physicalCWD); err != nil {
			return err
		}
		const current = "SELECT " + viewrow.Columns + viewrow.CurrentResult + " WHERE s.id=?"
		view, err := viewrow.Scan(tx.QueryRowContext(ctx, current, state.ID))
		if err != nil {
			return fmt.Errorf("read current result before admitting attempt: %w", err)
		}
		if view.Current().DeliverableForWait() {
			return delegation.UnreadResult.WithDiagnostic("session has an unread result")
		}
		result, err := tx.ExecContext(
			ctx,
			admit,
			state.Version.Revision,
			state.Version.AttemptID,
			state.ID,
			state.Version.Revision-1,
			state.Version.AttemptID-1,
		)
		if err != nil {
			return fmt.Errorf("admit attempt for %s: %w", state.ID, err)
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return fmt.Errorf(
				"session %s stale at revision %d attempt %d",
				state.ID,
				state.Version.Revision-1,
				state.Version.AttemptID-1,
			)
		}
		if callID.IsSome() {
			if effectErr := activity.Effect(ctx, tx, callID, owner, state.ID); effectErr != nil {
				return effectErr
			}
		}
		return insertAttempt(ctx, tx, state, promptNumber)
	})
}

// insertAttempt creates the durable row for a newly admitted execution attempt.
func insertAttempt(ctx context.Context, tx *sql.Tx, state execution.State, promptNumber int64) error {
	const insert = `INSERT INTO execution_attempts(session_id,attempt_id,prompt_number,phase) VALUES (?,?,?,?)`
	if _, err := tx.ExecContext(
		ctx,
		insert,
		state.ID,
		state.Version.AttemptID,
		promptNumber,
		state.Attempt,
	); err != nil {
		return fmt.Errorf("insert attempt %d for %s: %w", state.Version.AttemptID, state.ID, err)
	}
	return nil
}

// advanceAttempt retains the exact evidence for the latest phase, not later output of the accepted turn.
func advanceAttempt(ctx context.Context, tx *sql.Tx, state execution.State, seq int64) error {
	const advance = `UPDATE execution_attempts SET phase=?,evidence_seq=?,stopped_by=?
 WHERE session_id=? AND attempt_id=? AND phase<>?`
	if _, err := tx.ExecContext(
		ctx,
		advance,
		state.Attempt,
		seq,
		state.CandidateStop,
		state.ID,
		state.Version.AttemptID,
		state.Attempt,
	); err != nil {
		return fmt.Errorf("advance attempt %d for %s: %w", state.Version.AttemptID, state.ID, err)
	}
	return nil
}
