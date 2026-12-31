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
	if ev.Ack != nil {
		ev.Ack <- err
	}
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
		a.saved.Request.Epoch == ev.HandleEpoch && (a.isStopObservation(ev) || ev.Kind == StopInterruptIntent)
}

// isStopObservation accepts final observations, including delivery of an acknowledged queue entry.
func (a *actor) isStopObservation(ev DriverEvent) bool {
	return ev.Kind == Output || ev.Kind == CheckpointSaved || ev.Kind == ContextUsageUpdated ||
		ev.Kind == SessionUsageUpdated || ev.Kind == TurnSettled || ev.Kind == ProcessExit ||
		ev.Kind == ObservationLost || a.queuedDisposition(ev)
}

// applyCurrent maps protocol events to domain transitions in stream order.
func (a *actor) applyCurrent(ctx context.Context, ev DriverEvent) error {
	switch ev.Kind {
	case BackgroundProgressChanged, StartupStatusChanged:
		return nil
	case ContextUsageUpdated, SessionUsageUpdated:
		return a.recordUsage(ctx, ev)
	case CapabilitiesChanged, SteeringUncertain, SteeringRefused, TargetClosed, BlockClosed:
		return ErrStaleHandle
	case CheckpointSaved:
		return a.recordCheckpoint(ctx, ev)
	case Output:
		return a.recordOutput(ctx, ev)
	case TurnSettled:
		return a.settle(ctx, ev)
	case ProcessExit, ObservationLost:
		return a.recordLoss(ctx, ev)
	case StopInterruptIntent:
		return a.recordStopInterruptIntent(ctx, ev)
	case DispatchEffect:
		if !a.submitting(ev) || a.view.Attempt != execution.Dispatching {
			return ErrStaleHandle
		}
		return a.checkCancellation(ctx)
	case RetryInput, TurnEffect:
		return a.authorizeActive(ctx, ev)
	case PrepareEffect, BackendSessionBound, LaunchBound, RuntimeBound, InputSent, GuidedInputSent, InterruptIntent:
		return a.authorizeCandidate(ctx, ev)
	case TurnAccepted, SteeringQueued, SteeringDelivered, TurnConflict, OverlappingStart, SubmissionRejected:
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

// recordStopInterruptIntent records an interrupt intent only for an accepted retiring stop observation.
func (a *actor) recordStopInterruptIntent(ctx context.Context, ev DriverEvent) error {
	if !a.acceptStopObservation(ev) {
		return ErrStaleHandle
	}
	return a.recordInterruptIntent(ctx)
}

// recordInterruptIntent authorizes interruption only while the current accepted turn is unfinished.
func (a *actor) recordInterruptIntent(ctx context.Context) error {
	if a.view.Status != execution.Running {
		return ErrStaleHandle
	}
	return a.commit(ctx, a.update(execution.InterruptIntent))
}

// recordLoss preserves whether a failed observation established process exit.
func (a *actor) recordLoss(ctx context.Context, ev DriverEvent) error {
	if ev.Kind == ProcessExit {
		return a.backendLoss(ctx, codeExit, execution.ProcessExited, ev)
	}
	return a.backendLoss(ctx, execution.CodeTurn, execution.ObservationLost, ev)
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

// recordCheckpoint advances the observation of a still-active turn.
func (a *actor) recordCheckpoint(ctx context.Context, ev DriverEvent) error {
	if a.view.Status != execution.Running {
		return nil
	}
	update := a.update(execution.CheckpointSaved)
	update.DriverState = ev.DriverState
	return a.commitObservation(ctx, ev.ProgressBatch, update)
}

// commitObservation keeps attributable output and its cursor or terminal disposition in one transaction.
func (a *actor) commitObservation(
	ctx context.Context, progress []execution.Progress, final TurnUpdate, following ...TurnUpdate,
) error {
	updates := make([]TurnUpdate, 0, len(progress)+1+len(following))
	output := a.update(execution.Output)
	output.At = final.At
	for i := range progress {
		normalized, keep := normalizeProgress(progress[i])
		if !keep {
			continue
		}
		output.Progress = normalized
		updates = append(updates, output)
	}
	if len(updates) == 0 {
		return a.commit(ctx, final, following...)
	}
	if final.Event == execution.CheckpointSaved {
		updates[len(updates)-1].DriverState = final.DriverState
	} else {
		updates = append(updates, final)
	}
	updates = append(updates, following...)
	for i := range updates {
		updates[i].View.Version.Revision = a.view.Version.Revision + int64(i) + 1
	}
	return a.commit(ctx, updates[0], updates[1:]...)
}

// recordInputAttempt writes the durability barrier before the worker can write a prompt.
func (a *actor) recordInputAttempt(ctx context.Context, ev DriverEvent) error {
	update := a.update(execution.InputSent)
	update.View.Attempt = execution.Dispatching
	update.DriverState = ev.DriverState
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
	progress, keep := normalizeProgress(ev.Progress.OrEmpty())
	if !keep {
		if ev.DriverState == (DriverState{}) {
			return nil
		}
		// Preserve the observation cursor even when whitespace-only thinking is dropped.
		update := a.update(execution.CheckpointSaved)
		update.DriverState = ev.DriverState
		return a.commit(ctx, update)
	}
	update := a.update(execution.Output)
	update.Progress = progress
	update.DriverState = ev.DriverState
	update.EventPromptNumber -= ev.PriorTurns
	return a.commit(ctx, update)
}

// normalizeProgress normalizes thinking progress text and reports whether the record should be persisted.
func normalizeProgress(p execution.Progress) (execution.Progress, bool) {
	if p.Kind != execution.Thinking {
		return p, true
	}
	p.Text = normalizeThinking(p.Text)
	return p, p.Text != ""
}

// acceptTurn replaces the current view only after the backend acknowledgment commits.
func (a *actor) acceptTurn(ctx context.Context, ev DriverEvent) error {
	update := a.update(execution.TurnAccepted).accepted(a.prompt, a.withContext)
	steered := update.Event == execution.TurnSteered
	update.DriverState = ev.DriverState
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
	update.DriverState = ev.DriverState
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
	if err := a.commitObservation(ctx, ev.ProgressBatch, update); err != nil {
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
func (a *actor) backendLoss(ctx context.Context, code string, kind execution.EventKind, ev DriverEvent) error {
	cause := ev.Cause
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
		if err := a.recordSubmissionFailure(ctx, a.candidateFailure(code, cause), ""); err != nil {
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
		update.PaneScreen = ev.PaneScreen
		if len(ev.ProgressBatch) == 0 {
			return a.commitFailure(ctx, update, failure)
		}
		if err := a.commitObservation(ctx, ev.ProgressBatch, update); err != nil {
			return err
		}
		a.reportFailure(ctx, failure)
		return nil
	}
	update := a.update(kind)
	update.Detail = cause
	update.PaneScreen = ev.PaneScreen
	if err := a.commit(ctx, update); err != nil {
		return err
	}
	a.logBackendLoss(ctx, kind, cause)
	return nil
}
