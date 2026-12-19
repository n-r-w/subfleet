package execution

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

const (
	// recoveryTimeout bounds observation of one surviving handle before admission.
	recoveryTimeout = 3 * time.Second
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
	var activate []func()
	for i := range records {
		if contextErr := ctx.Err(); contextErr != nil {
			return contextErr
		}
		attach, restoreErr := s.restoreSession(ctx, records[i])
		if restoreErr != nil {
			return fmt.Errorf("restore session %s: %w", records[i].View.ID, restoreErr)
		}
		if attach != nil {
			activate = append(activate, attach)
		}
	}
	if contextErr := ctx.Err(); contextErr != nil {
		return contextErr
	}
	// No actor, timer or observer can release a prepared pane before all records reconcile.
	for _, attach := range activate {
		attach()
	}
	if len(records) > 0 {
		slog.LogAttrs(ctx, slog.LevelInfo, sessionRestoredAll,
			slog.Int("total", len(records)),
			slog.Int(logKeyReattached, len(activate)),
			slog.Int("closed", len(records)-len(activate)),
		)
	}
	return nil
}

// restoreSession either registers an observed handle or commits the reason it cannot be attached.
func (s *Service) restoreSession(ctx context.Context, record RecoveryRecord) (func(), error) {
	a := newActor(s, record.View)
	a.pendingRunID = record.PendingRunID
	a.adapter = s.drivers[record.Saved.Prepared.Driver]
	a.startedAt, a.idleSince = record.StartedAt, record.IdleSince
	a.runtime = record.Runtime
	record.LaunchError = errors.Join(record.LaunchError, a.validateSaved(record.Saved.Prepared))
	a.fenceHandle()
	record.Saved.Request.Epoch = a.epoch
	a.saved = record.Saved

	if handled, err := a.restoreInterruption(ctx); handled || err != nil {
		return nil, err
	}
	// Preparation has not crossed the input barrier. Retire only that candidate so
	// the retained turn can still be observed or drained after an interrupt.
	if a.view.Attempt == execution.Preparing && a.view.Status != execution.Starting {
		failure := execution.Preparing.Failure(
			execution.CodeLaunch, errors.Join(errors.New(recoveryCause), record.LaunchError),
		)
		candidate := a.update(execution.SubmissionFailed).rejected(failure)
		candidate.cancelCandidate("", false)
		if err := a.commit(ctx, candidate); err != nil {
			return nil, err
		}
	}
	record.View = a.view
	recovered, observedErr := a.recoverHandle(ctx, record)
	cause := errors.Join(record.LaunchError, observedErr)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if cause == nil && recovered.Activate != nil {
		a.logRecovered(ctx, true, nil)
		return func() { a.activateRecovered(context.WithoutCancel(ctx), recovered) }, nil
	}
	for i := range recovered.Observations {
		if err := a.applyCurrent(ctx, recovered.Observations[i]); err != nil {
			return nil, err
		}
	}
	if err := a.recordRecovery(ctx, record, recovered, cause); err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return nil, a.releaseRecovered(ctx, recovered, cause)
}

// restoreInterruption retires a fenced candidate before settling its turn.
// Retained resources still need inspection or a drain.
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
	steering := a.runtime == "" && a.view.Status == execution.Running && a.view.Attempt != execution.Queued
	if a.view.Attempt.Pending() && (a.view.Outcome.IsSome() || steering) {
		candidate := a.update(execution.SubmissionFailed).rejected(a.submissionFailure(context.Canceled))
		candidate.cancelCandidate(a.stoppedBy, steering)
		if writeErr := a.commit(ctx, candidate); writeErr != nil {
			return false, writeErr
		}
	}
	if a.runtime != "" {
		return false, nil
	}
	return true, a.commitRelease(ctx, releaseStop, nil, workerResult{})
}

// releaseRecovered cleans up only after committing the observed disposition.
func (a *actor) releaseRecovered(ctx context.Context, recovered RecoveredHandle, cause error) error {
	var cleanupErr error
	if recovered.Handle != nil {
		cleanupErr = recovered.Handle.Close()
	} else if recovered.Gone {
		cleanupErr = releaseSavedResource(ctx, a.adapter, a.saved.Prepared, a.runtime)
	}
	if cleanupErr != nil || a.runtime != "" && (recovered.Handle != nil || recovered.Gone) {
		if commitErr := a.commit(ctx, a.retainedReleaseUpdate(a.view.Status, cleanupErr)); commitErr != nil {
			return commitErr
		}
	}
	a.logRecovered(ctx, false, errors.Join(cause, cleanupErr))
	return ctx.Err()
}

// activateRecovered gives the prepared handle its local lifetime after recovery commits.
func (a *actor) activateRecovered(ctx context.Context, recovered RecoveredHandle) {
	lifetime, cancel := context.WithCancel(ctx)
	a.handle, a.cancelHandle = recovered.Handle, cancel
	s := a.manager
	s.mu.Lock()
	s.resident[a.view.ID] = a
	s.actors.Add(1)
	s.mu.Unlock()
	if a.handle != nil {
		if attachable, ok := a.handle.(AttachableHandle); ok {
			s.live.SetAttachHint(a.view.ID, attachable.AttachHint())
		}
	}
	recovered.Activate(lifetime)
	go a.run(ctx)
}

// validateSaved checks the binding without resolving it against the current catalog or starting a CLI.
func (a *actor) validateSaved(saved PreparedLaunch) error {
	if a.adapter == nil {
		return fmt.Errorf("no driver for saved launch %q", saved.Driver)
	}
	return a.adapter.ValidateSaved(saved)
}

// recoverHandle bounds verification and skips all process I/O for cold sessions.
func (a *actor) recoverHandle(ctx context.Context, record RecoveryRecord) (RecoveredHandle, error) {
	if a.runtime == "" {
		if record.View.Outcome.IsNone() && record.View.Status == execution.Running {
			return RecoveredHandle{}, errors.New(stdioLost)
		}
		return RecoveredHandle{}, nil
	}
	driver, ok := a.adapter.(RetainedDriver)
	if !ok {
		return RecoveredHandle{}, errors.New(stdioLost)
	}
	limit, cancel := context.WithTimeout(ctx, recoveryTimeout)
	defer cancel()
	return driver.Recover(limit, RecoveryRequest{
		Resource: RetainedResource{
			Launch:  record.Saved.Prepared,
			Runtime: record.Runtime,
		},
		Operation:  record.recoveryOperation(),
		Epoch:      record.Saved.Request.Epoch,
		BackendID:  record.Saved.Request.BackendID,
		Checkpoint: record.Saved.Request.Observation,
	}, a.events)
}

// recoveryOperation selects what the driver may observe after durable session policy is applied.
func (r RecoveryRecord) recoveryOperation() RecoveryOperation {
	switch {
	case r.LaunchError != nil || r.View.Attempt.Pending() || r.View.CandidateStop.IsSome():
		return InspectRetained
	case r.View.Status == execution.Idle:
		return ReattachSettled
	case r.View.Status != execution.Running:
		return InspectRetained
	case r.Interrupted:
		return DrainInterrupted
	default:
		return ObserveAccepted
	}
}

// recordRecovery commits the failure before releasing the resource and preserves prior outcomes.
func (a *actor) recordRecovery(
	ctx context.Context,
	record RecoveryRecord,
	recovered RecoveredHandle,
	cause error,
) error {
	update := a.recoveryTransition(record, recovered, cause)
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
		candidate.PaneScreen = recovered.PaneScreen
		following = append(following, candidate)
	}
	if a.recoveryCleanupBlocked(record, recovered) {
		last := update
		if len(following) != 0 {
			last = following[len(following)-1]
		}
		blocked := last.followedBy(execution.RuntimeCleanupBlocked)
		blocked.View.Status = execution.Error
		blocked.Detail = cause
		following = append(following, blocked)
	}
	if len(following) == 0 && update.Event == execution.SessionSuspended && update.View.Status == a.view.Status {
		return nil
	}
	return a.commitObservation(ctx, recovered.LossProgress, update, following...)
}

// recoveryCleanupBlocked distinguishes a verified creation record with a temporary inspection failure.
func (a *actor) recoveryCleanupBlocked(record RecoveryRecord, recovered RecoveredHandle) bool {
	return recovered.InspectionFailed && record.LaunchError == nil && a.saved.Request.BackendID != "" &&
		(a.view.Status == execution.Idle || a.view.Status == execution.Running || a.view.Status == execution.Suspended)
}

// recoveryTransition records the unfinished turn or just the reason a settled session lost its handle.
func (a *actor) recoveryTransition(record RecoveryRecord, recovered RecoveredHandle, cause error) TurnUpdate {
	status := a.recoveryStatus(record, recovered)
	if a.view.Outcome.IsNone() {
		failure := a.recoveryFailure(record, recovered, cause)
		update := a.failedTurn(status, failure)
		update.PaneScreen = recovered.PaneScreen
		return update
	}
	update := a.update(execution.SessionSuspended)
	update.View.Status = status
	update.Detail = errors.New(recoveryCause)
	if cause != nil && !record.View.Attempt.Pending() {
		update.Event, update.Detail = execution.ObservationLost, cause
		update.PaneScreen = recovered.PaneScreen
		if recovered.Exited {
			update.Event = execution.ProcessExited
		}
	}
	return update
}

// recoveryStatus permits explicit continuation only if the conversation and resource state allow it.
func (a *actor) recoveryStatus(record RecoveryRecord, recovered RecoveredHandle) execution.Status {
	if a.view.Status == execution.Error || a.view.Status == execution.Starting ||
		a.saved.Request.BackendID == "" || record.LaunchError != nil ||
		(a.runtime != "" && recovered.Handle == nil && !recovered.Gone) {
		return execution.Error
	}
	return execution.Suspended
}

// recoveryFailure classifies a known accepted turn separately from a never-acknowledged start.
func (a *actor) recoveryFailure(record RecoveryRecord, recovered RecoveredHandle, cause error) execution.FailureError {
	attempt := execution.Acknowledged
	code, detail := execution.CodeTurn, recoveryCause
	switch {
	case a.view.Status == execution.Starting && record.View.Attempt == execution.Dispatching:
		attempt, code, detail = execution.Dispatching, execution.CodeSubmission, pendingCause
	case a.view.Status == execution.Starting:
		attempt, code = execution.Preparing, execution.CodeLaunch
	case recovered.Exited:
		code = codeExit
	}
	return attempt.Failure(code, errors.Join(errors.New(detail), cause))
}

// releaseColdResources retries a retained resource after resident actors have drained.
func (s *Service) releaseColdResources(ctx context.Context) error {
	records, err := s.repo.ReadRecovery(ctx)
	if err != nil {
		return err
	}
	var result error
	for i := range records {
		record := &records[i]
		if record.Runtime == "" {
			continue
		}
		a := newActor(s, record.View)
		a.pendingRunID = record.PendingRunID
		a.saved, a.runtime, a.startedAt = record.Saved, record.Runtime, record.StartedAt
		a.adapter = s.drivers[record.Saved.Prepared.Driver]
		cause := releaseSavedResource(ctx, a.adapter, a.saved.Prepared, a.runtime)
		result = errors.Join(result, cause, a.commit(ctx, a.retainedReleaseUpdate(a.view.Status, cause)))
	}
	return result
}
