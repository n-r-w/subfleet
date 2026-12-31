package execution

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

const (
	// recoveryCause records the interruption independently of the available backend facts.
	recoveryCause = "daemon exited before the session released its backend"
	// pendingCause identifies a crash before committed acknowledgment, without claiming native delivery.
	pendingCause = "daemon exited before input acknowledgment was committed"
	// stdioLost identifies why a pipe-based turn cannot be observed by a new daemon.
	stdioLost = "the saved backend has no recoverable observation stream"
)

// Restore reconciles durable sessions before the daemon accepts requests.
func (s *Service) Restore(ctx context.Context) error {
	if err := s.restoreChats(ctx); err != nil {
		return err
	}
	records, err := s.repo.ReadRecovery(ctx)
	if err != nil {
		return err
	}
	for i := range records {
		if contextErr := ctx.Err(); contextErr != nil {
			return contextErr
		}
		restoreErr := s.restoreSession(ctx, records[i])
		if restoreErr != nil {
			return fmt.Errorf("restore session %s: %w", records[i].View.ID, restoreErr)
		}
	}
	if contextErr := ctx.Err(); contextErr != nil {
		return contextErr
	}
	if len(records) > 0 {
		slog.LogAttrs(ctx, slog.LevelInfo, sessionRestoredAll,
			slog.Int("total", len(records)),
		)
	}
	return nil
}

// restoreSession settles unfinished input without launching or resuming a backend.
func (s *Service) restoreSession(ctx context.Context, record RecoveryRecord) error {
	a := newActor(s, record.View)
	a.pendingRunID = record.PendingRunID
	a.adapter = s.drivers[record.Saved.Prepared.Driver]
	a.startedAt = record.StartedAt
	record.LaunchError = errors.Join(record.LaunchError, a.validateSaved(record.Saved.Prepared))
	a.saved = record.Saved

	if handled, err := a.restoreInterruption(ctx); handled || err != nil {
		return err
	}
	// Retire an unsubmitted candidate before settling the previous turn.
	if a.view.Attempt == execution.Preparing && a.view.Status != execution.Starting {
		failure := execution.Preparing.Failure(
			execution.CodeLaunch, errors.Join(errors.New(recoveryCause), record.LaunchError),
		)
		candidate := a.update(execution.SubmissionFailed).rejected(failure)
		candidate.cancelCandidate("", false)
		if err := a.commit(ctx, candidate); err != nil {
			return err
		}
	}
	record.View = a.view
	cause := record.LaunchError
	if a.view.HasRuntime || a.view.Outcome.IsNone() && a.view.Status == execution.Running {
		cause = errors.Join(cause, errors.New(stdioLost))
	}
	if err := a.recordRecovery(ctx, record, cause); err != nil {
		return err
	}
	a.logRecovered(ctx, cause)
	return ctx.Err()
}

// restoreInterruption retires a fenced candidate before settling its turn.
func (a *actor) restoreInterruption(ctx context.Context) (bool, error) {
	store := a.manager.managed.services.Stops
	if store == nil || (!a.view.Attempt.Pending() && a.view.Outcome.IsSome()) {
		return false, nil
	}
	err := store.Fenced(ctx, a.view.ID)
	if !errors.Is(err, branch.ErrFenced) {
		return false, err
	}
	a.stoppedBy = branch.User
	// Queued steering has its own release settlement. An unacknowledged
	// steer must not shadow the stopped turn when no handle can drain it.
	steering := !a.view.HasRuntime && a.view.Status == execution.Running && a.view.Attempt != execution.Queued
	if a.view.Attempt.Pending() && (a.view.Outcome.IsSome() || steering) {
		candidate := a.update(execution.SubmissionFailed).rejected(a.submissionFailure(context.Canceled))
		candidate.cancelCandidate(a.stoppedBy, steering)
		if writeErr := a.commit(ctx, candidate); writeErr != nil {
			return false, writeErr
		}
	}
	if a.view.HasRuntime {
		return false, nil
	}
	return true, a.commitRelease(ctx, releaseStop, nil, workerResult{})
}

// validateSaved checks the binding without resolving it against the current catalog or starting a CLI.
func (a *actor) validateSaved(saved PreparedLaunch) error {
	if a.adapter == nil {
		return fmt.Errorf("no driver for saved launch %q", saved.Driver)
	}
	return a.adapter.ValidateSaved(saved)
}

// recordRecovery commits the failure while preserving prior outcomes.
func (a *actor) recordRecovery(
	ctx context.Context,
	record RecoveryRecord,
	cause error,
) error {
	update := a.recoveryTransition(record, cause)
	var following []TurnUpdate
	switch {
	case record.View.Attempt == execution.Queued:
		following = append(following, update.queuedFailure(errors.Join(errors.New(pendingCause), cause)))
	case record.View.Attempt == execution.Dispatching && a.view.Status != execution.Starting:
		failure := record.View.Attempt.SubmissionFailure(
			execution.CodeLaunch,
			errors.Join(errors.New(pendingCause), cause),
		)
		candidate := update.followedBy(execution.SubmissionFailed).rejected(failure)
		following = append(following, candidate)
	}
	if len(following) == 0 && update.Event == execution.SessionSuspended && update.View.Status == a.view.Status {
		return nil
	}
	return a.commit(ctx, update, following...)
}

// recoveryTransition records the unfinished turn or just the reason a settled session lost its handle.
func (a *actor) recoveryTransition(record RecoveryRecord, cause error) TurnUpdate {
	status := a.recoveryStatus(record)
	if a.view.Outcome.IsNone() {
		return a.failedTurn(status, a.recoveryFailure(record, cause))
	}
	update := a.update(execution.SessionSuspended)
	update.View.Status = status
	update.Detail = errors.New(recoveryCause)
	if cause != nil && !record.View.Attempt.Pending() {
		update.Event, update.Detail = execution.ObservationLost, cause
	}
	return update
}

// recoveryStatus permits explicit continuation only if the conversation and resource state allow it.
func (a *actor) recoveryStatus(record RecoveryRecord) execution.Status {
	if a.view.Status == execution.Error || a.view.Status == execution.Starting ||
		a.saved.Request.BackendID == "" || record.LaunchError != nil ||
		a.view.HasRuntime {
		return execution.Error
	}
	return execution.Suspended
}

// recoveryFailure classifies a known accepted turn separately from a never-acknowledged start.
func (a *actor) recoveryFailure(record RecoveryRecord, cause error) execution.FailureError {
	attempt := execution.Acknowledged
	code, detail := execution.CodeTurn, recoveryCause
	switch {
	case a.view.Status == execution.Starting && record.View.Attempt == execution.Dispatching:
		attempt, code, detail = execution.Dispatching, execution.CodeSubmission, pendingCause
	case a.view.Status == execution.Starting:
		attempt, code = execution.Preparing, execution.CodeLaunch
	}
	return attempt.Failure(code, errors.Join(errors.New(detail), cause))
}
