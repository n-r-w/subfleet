package session

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/samber/mo"

	state "github.com/n-r-w/subfleet/internal/domain/session"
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
	var cleanupErr error
	if recovered.Handle != nil {
		cleanupErr = recovered.Handle.Close()
	} else if recovered.Gone {
		cleanupErr = releaseSavedResource(ctx, a.adapter, a.saved.Prepared, a.runtime)
	}
	if cleanupErr != nil || a.runtime != "" && (recovered.Handle != nil || recovered.Gone) {
		if commitErr := a.commit(ctx, a.retainedReleaseUpdate(a.view.Status, cleanupErr)); commitErr != nil {
			return nil, commitErr
		}
	}
	a.logRecovered(ctx, false, errors.Join(cause, cleanupErr))
	return nil, ctx.Err()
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
			s.setAttachHint(a.view.ID, attachable.AttachHint())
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
		if record.View.Outcome.IsNone() && record.View.Status == state.Running {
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
	case r.LaunchError != nil || r.inputPending():
		return InspectRetained
	case r.View.Status == state.Idle:
		return ReattachSettled
	case r.View.Status != state.Running:
		return InspectRetained
	case r.Interrupted:
		return DrainInterrupted
	default:
		return ObserveAccepted
	}
}

// inputPending distinguishes unresolved inputs from an already recorded submission failure.
func (r RecoveryRecord) inputPending() bool {
	return r.Pending == state.InputSent || r.Pending == state.InputQueued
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
	case record.Pending == state.InputQueued:
		following = append(following, update.queuedFailure(errors.Join(errors.New(pendingCause), cause)))
	case record.Pending == state.InputSent && a.view.Status != state.Starting:
		candidate := update.followedBy(state.SubmissionFailed)
		candidate.EventPromptNumber = a.saved.PromptNumber + 1
		candidate.PaneScreen = recovered.PaneScreen
		candidate.SubmissionFailure = mo.Some(state.FailureError{
			Code:           codeSubmission,
			Message:        errors.Join(errors.New(pendingCause), cause).Error(),
			Uncertain:      true,
			MayHaveEffects: false,
		})
		following = append(following, candidate)
	}
	if a.recoveryCleanupBlocked(record, recovered) {
		last := update
		if len(following) != 0 {
			last = following[len(following)-1]
		}
		blocked := last.followedBy(state.RuntimeCleanupBlocked)
		blocked.View.Status = state.Error
		blocked.Detail = cause.Error()
		following = append(following, blocked)
	}
	if len(following) == 0 && update.Event == state.SessionSuspended && update.View.Status == a.view.Status {
		return nil
	}
	return a.commitObservation(ctx, recovered.LossProgress, update, following...)
}

// recoveryCleanupBlocked distinguishes a verified creation record with a temporary inspection failure.
func (a *actor) recoveryCleanupBlocked(record RecoveryRecord, recovered RecoveredHandle) bool {
	return recovered.InspectionFailed && record.LaunchError == nil && a.saved.Request.BackendID != "" &&
		(a.view.Status == state.Idle || a.view.Status == state.Running || a.view.Status == state.Suspended)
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
	update := a.update(state.SessionSuspended)
	update.View.Status = status
	update.Detail = recoveryCause
	if cause != nil && !record.inputPending() {
		update.Event, update.Detail = state.ObservationLost, cause.Error()
		update.PaneScreen = recovered.PaneScreen
		if recovered.Exited {
			update.Event = state.ProcessExited
		}
	}
	return update
}

// recoveryStatus permits explicit continuation only if the conversation and resource state allow it.
func (a *actor) recoveryStatus(record RecoveryRecord, recovered RecoveredHandle) state.Status {
	if a.view.Status == state.Error || a.view.Status == state.Starting ||
		a.saved.Request.BackendID == "" || record.LaunchError != nil ||
		(a.runtime != "" && recovered.Handle == nil && !recovered.Gone) {
		return state.Error
	}
	return state.Suspended
}

// recoveryFailure classifies a known accepted turn separately from a never-acknowledged start.
func (a *actor) recoveryFailure(record RecoveryRecord, recovered RecoveredHandle, cause error) state.FailureError {
	code, detail := codeTurn, recoveryCause
	pendingStart := a.view.Status == state.Starting && record.Pending == state.InputSent
	switch {
	case pendingStart:
		code, detail = codeSubmission, pendingCause
	case a.view.Status == state.Starting:
		code = codeLaunch
	case recovered.Exited:
		code = codeExit
	}
	return state.FailureError{
		Code:           code,
		Message:        errors.Join(errors.New(detail), cause).Error(),
		Uncertain:      pendingStart,
		MayHaveEffects: false,
	}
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
