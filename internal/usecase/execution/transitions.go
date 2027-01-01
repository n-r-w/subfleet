package execution

import (
	"context"
	"errors"
	"log/slog"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// applyEvent processes one driver event and acknowledges its commit barrier.
func (a *actor) applyEvent(ctx context.Context, ev DriverEvent) {
	err := ErrStaleHandle
	if a.epoch == ev.HandleEpoch || a.acceptStopObservation(ev) {
		err = nil
		if !a.bufferStopHandoff(ev) {
			err = a.applyCurrent(ctx, ev)
		}
	}
	ev.acknowledge(err)
}

// bufferStopHandoff defers a parent stop's terminal and subsequent observations until cleanup is known.
func (a *actor) bufferStopHandoff(ev DriverEvent) bool {
	r := a.release
	if r == nil || r.reason != releaseStop || a.stoppedBy != branch.Parent ||
		ev.HandleEpoch != a.saved.Request.Epoch || !a.isStopObservation(ev) {
		return false
	}
	settles := ev.Kind == TurnSettled || (ev.Kind == TurnConflict && a.queuedDisposition(ev))
	if len(r.handoff) == 0 && !settles {
		return false
	}
	// Acknowledge receipt now so the driver can finish closing; replay does not acknowledge again.
	r.handoff = append(r.handoff, ev)
	return true
}

// acceptStopObservation keeps final observations from the retiring handle until its drain takes over.
func (a *actor) acceptStopObservation(ev DriverEvent) bool {
	return a.release != nil && a.release.reason == releaseStop && a.storageFault() == nil &&
		a.saved.Request.Epoch == ev.HandleEpoch && a.isStopObservation(ev)
}

// isStopObservation accepts final observations, including delivery of an acknowledged queue entry.
func (a *actor) isStopObservation(ev DriverEvent) bool {
	return ev.isCommonDrainObservation() || ev.isHandleLoss() || a.queuedDisposition(ev)
}

// applyCurrent maps protocol events to domain transitions in stream order.
func (a *actor) applyCurrent(ctx context.Context, ev DriverEvent) error {
	switch {
	case ev.isTelemetry():
		return a.recordUsage(ctx, ev)
	case ev.isSetupBarrier() || ev.isInputBarrier():
		return a.authorizeCandidate(ctx, ev)

	case ev.Kind == BackgroundProgressChanged,
		ev.Kind == StartupStatusChanged:
		return nil
	case ev.Kind == CapabilitiesChanged,
		ev.Kind == SteeringUncertain,
		ev.Kind == SteeringRefused,
		ev.Kind == TargetClosed,
		ev.Kind == BlockClosed,
		ev.Kind == RefreshEvidence:
		return ErrStaleHandle
	case ev.Kind == Output:
		return a.recordOutput(ctx, ev)
	case ev.Kind == TurnSettled:
		return a.settle(ctx, ev)
	case ev.Kind == ProcessExit:
		return a.backendLoss(ctx, codeExit, execution.ProcessExited, ev.Cause)
	case ev.Kind == ObservationLost:
		return a.backendLoss(ctx, execution.CodeTurn, execution.ObservationLost, ev.Cause)
	case ev.Kind == DispatchEffect:
		if !a.submitting(ev) || a.view.Attempt != execution.Dispatching {
			return ErrStaleHandle
		}
		return a.checkCancellation(ctx)
	case ev.Kind == RetryInput,
		ev.Kind == TurnEffect:
		return a.authorizeActive(ctx, ev)
	case ev.Kind == TurnAccepted,
		ev.Kind == SteeringQueued,
		ev.Kind == SteeringDelivered,
		ev.Kind == TurnConflict,
		ev.Kind == OverlappingStart,
		ev.Kind == SubmissionRejected:
		return a.applyDisposition(ctx, ev)
	}
	return ErrStaleHandle
}

// recordUsage dispatches delegated context or cumulative usage telemetry updates.
func (a *actor) recordUsage(ctx context.Context, ev DriverEvent) error {
	if ev.Kind == SessionUsageUpdated {
		return a.recordSessionUsage(ctx, ev)
	}
	return a.recordContextUsage(ctx, ev)
}

// recordContextUsage normalizes a delegated context window reading before persisting metrics.
func (a *actor) recordContextUsage(ctx context.Context, ev DriverEvent) error {
	next := mo.None[execution.ContextUsage]()
	if u, ok := ev.ContextUsage.Get(); ok {
		if !u.Valid() {
			return nil
		}
		// Delegated indicators omit telemetry whenever used tokens are unknown (including post-compaction clears).
		if u.UsedTokens.IsSome() {
			next = mo.Some(u)
		}
	}
	return a.commitMetrics(ctx, next, a.view.SessionUsage)
}

// recordSessionUsage validates a delegated cumulative usage snapshot before persisting metrics.
func (a *actor) recordSessionUsage(ctx context.Context, ev DriverEvent) error {
	usage, known := ev.SessionUsage.Get()
	if !known || !usage.Valid() {
		return nil
	}
	return a.commitMetrics(ctx, a.view.ContextUsage, ev.SessionUsage)
}

// commitMetrics persists changed delegated context and session metrics without failing turns on storage errors.
func (a *actor) commitMetrics(
	ctx context.Context,
	nextContext mo.Option[execution.ContextUsage],
	nextUsage mo.Option[execution.SessionUsage],
) error {
	if a.view.ContextUsage == nextContext && a.view.SessionUsage == nextUsage {
		return nil
	}
	if err := a.manager.repo.UpdateSessionMetrics(ctx, a.view.ID, nextContext, nextUsage); err != nil {
		slog.WarnContext(ctx, "failed to persist session metrics", "session_id", a.view.ID, "error", err)
		return nil
	}
	a.view.ContextUsage = nextContext
	a.view.SessionUsage = nextUsage
	a.manager.live.ExecutionCommitted(a.view.ID)
	return nil
}

// bindBackend stores the native identity before a driver can rely on it.
func (a *actor) bindBackend(ctx context.Context, id string) error {
	update := a.update(execution.BackendBound)
	update.BackendID = id
	if err := a.commit(ctx, update); err != nil {
		return err
	}
	a.saved.Request.BackendID = id
	a.logBackendBound(ctx, id)
	return nil
}

// recordInputAttempt writes the durability barrier before the worker can write a prompt.
func (a *actor) recordInputAttempt(ctx context.Context, ev DriverEvent) error {
	update := a.update(execution.InputSent)
	update.View.Attempt = execution.Dispatching
	update.EventPromptNumber = update.View.NextPrompt(update.PromptNumber)
	if err := a.commit(ctx, update); err != nil {
		return err
	}
	a.withContext = ev.Kind == GuidedInputSent
	return nil
}

// recordOutput journals progress only while the current turn owns observation.
func (a *actor) recordOutput(ctx context.Context, ev DriverEvent) error {
	if a.view.Status != execution.Running {
		return nil
	}
	progress := ev.Progress.OrEmpty()
	if progress.Kind == execution.Thinking {
		progress.Text = normalizeThinking(progress.Text)
		if progress.Text == "" {
			return nil
		}
	}
	update := a.update(execution.Output)
	update.Progress = progress
	update.EventPromptNumber -= ev.PriorTurns
	return a.commit(ctx, update)
}

// acceptTurn replaces the current view only after the backend acknowledgment commits.
func (a *actor) acceptTurn(ctx context.Context, ev DriverEvent) error {
	update := a.update(execution.TurnAccepted).accepted(a.prompt, a.withContext)
	steered := update.Event == execution.TurnSteered
	update.BackendID = ev.BackendID.OrEmpty()
	if err := a.commit(ctx, update); err != nil {
		return err
	}
	if update.BackendID != "" {
		a.saved.Request.BackendID = update.BackendID
	}
	a.replyStart(nil)
	a.logTurnAccepted(ctx, a.turnKind, steered)
	return nil
}

// accepted starts the next turn from its predecessor without publishing either one.
func (u TurnUpdate) accepted(prompt string, withContext bool) TurnUpdate {
	u.View, u.PromptNumber, u.Event = u.View.AcceptPrompt(u.PromptNumber)
	u.EventPromptNumber = u.PromptNumber
	u.Prompt = prompt
	if withContext {
		u.Assignment = AssignmentDelivered
	} else {
		u.Assignment = AssignmentDeferPending
	}
	u.StartedAt = u.At
	return u
}

// failOverlappingTurns records both acknowledged prompts without trusting their untagged output.
func (a *actor) failOverlappingTurns(ctx context.Context, ev DriverEvent) error {
	if a.view.Status != execution.Running {
		return ErrStaleHandle
	}
	prior := a.failedTurn(execution.Suspended, a.turnFailure(execution.CodeTurn, ev.Cause))
	if a.view.Attempt == execution.Queued {
		return a.finishQueued(ctx, prior, ev.Cause)
	}
	failure := a.candidateFailure(execution.CodeSubmission, ev.Cause)
	// The journal needs a turn for the failed candidate even when delivery is unconfirmed.
	deliveredContext := ev.Kind == OverlappingStart && a.withContext
	accepted := prior.followedBy(execution.TurnAccepted).accepted(a.prompt, deliveredContext)
	failed := accepted.followedBy(execution.TurnFinished).failed(execution.Suspended, failure)
	// The separate result slot does not prove delivery when attribution was lost.
	if failure.Uncertain {
		failed.View.Attempt = execution.Uncertain
	}
	if err := a.commit(ctx, prior, accepted, failed); err != nil {
		return err
	}
	a.reportFailure(ctx, failure)
	a.detach()
	return nil
}

// settle commits the response or observes the backend's terminal failure.
func (a *actor) settle(ctx context.Context, ev DriverEvent) error {
	if a.view.Status != execution.Running {
		return nil
	}
	result := ev.Result.OrEmpty()
	update := a.update(execution.TurnFinished)
	update.Detail = ev.Cause
	update.View.State = update.View.Settle(result)
	startedAt := a.startedAt
	if a.view.Attempt == execution.Queued {
		err := a.finishQueued(ctx, update, result.Failure)
		if err != nil {
			return err
		}
		a.logSettledOutcome(ctx, update.View, result.Failure != nil, startedAt, update.At)
		if queuedFailure, ok := a.view.Failure.Get(); ok {
			a.logTurnFailure(ctx, queuedFailure)
		}
		return nil
	}
	if err := a.commit(ctx, update); err != nil {
		return err
	}
	if update.View.Status == execution.Error {
		a.detach()
	} else {
		a.idleSince = update.At
	}
	a.logSettledOutcome(ctx, a.view, result.Failure != nil, startedAt, update.At)
	return nil
}

// backendLoss fails unfinished work but never overwrites a committed terminal response.
func (a *actor) backendLoss(ctx context.Context, code string, kind execution.EventKind, cause error) error {
	if cause == nil {
		cause = errors.New("backend closed without reporting a cause")
	}
	stopping := a.release != nil && a.release.reason == releaseStop
	if stopping {
		a.release.loss = joinDistinct(a.release.loss, cause)
		// A loss observed in the drain is already known when its failure is committed.
		a.release.consumeOnCommit = false
	}
	defer a.detach()
	if a.startReply != nil && a.view.Attempt.Pending() && a.view.Status != execution.Starting {
		if err := a.recordSubmissionFailure(ctx, a.candidateFailure(code, cause)); err != nil {
			return err
		}
	}
	if a.view.Outcome.IsNone() {
		afterLoss := execution.Error
		if a.view.Status == execution.Running && kind == execution.ObservationLost && stopping {
			afterLoss = execution.Suspended
		}
		failure := a.turnFailure(code, cause)
		update := a.failedTurn(afterLoss, failure)
		return a.commitFailure(ctx, update, failure)
	}
	update := a.update(kind)
	update.Detail = cause
	if err := a.commit(ctx, update); err != nil {
		return err
	}
	a.logBackendLoss(ctx, kind, cause)
	return nil
}
