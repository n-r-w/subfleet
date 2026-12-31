package execution

import (
	"context"
	"errors"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/branch"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

const (
	codeStorage = "storage_write_failed" // codeStorage classifies a failed commit.
	codeExit    = "backend_exited"       // codeExit classifies exit without a settlement.
)

// failJob distinguishes a refusal from ambiguous prompt delivery and pre-input launch failure.
func (a *actor) failJob(ctx context.Context, err error) {
	// A submission deadline can race with the driver's receipt of our committed acknowledgment.
	if !a.view.Attempt.Pending() {
		return
	}
	failure := a.submissionFailure(err)
	exit, _ := errors.AsType[SubmissionExitError](err)
	if a.view.Status != execution.Starting {
		if a.recordSubmissionFailure(ctx, failure, exit.PaneScreen) != nil {
			return
		}
		if a.view.RetainsHandle(failure) {
			return
		}
		failure = a.turnFailure(execution.CodeTurn, err)
		exit.PaneScreen = ""
	}
	if a.view.Outcome.IsNone() {
		update := a.failedTurn(execution.Error, failure)
		update.PaneScreen = exit.PaneScreen
		_ = a.commitFailure(ctx, update, failure)
	}
	a.detach()
}

// submissionFailure distinguishes an explicit refusal from ambiguous or non-turn input.
func (a *actor) submissionFailure(err error) execution.FailureError {
	var refusal RefusalError
	var handled HandledInputError
	var queued QueuedInputError
	var notSent InputNotSentError
	code := execution.CodeLaunch
	switch {
	case errors.As(err, &handled):
		code = execution.CodePromptHandled
	case errors.As(err, &queued):
		code = execution.CodeQueued
	case errors.As(err, &refusal):
		code = execution.CodeRefused
	case errors.As(err, &notSent):
		return execution.Preparing.Failure(execution.CodeLaunch, err)
	}
	return a.view.Attempt.SubmissionFailure(code, err)
}

// turnFailure describes delivery of the turn in the committed view, not a later attempt.
func (a *actor) turnFailure(code string, cause error) execution.FailureError {
	if a.view.Status == execution.Starting {
		return a.view.Attempt.Failure(code, cause)
	}
	return execution.Acknowledged.Failure(code, cause)
}

// candidateFailure describes delivery of the separate follow-up still awaiting a reply.
func (a *actor) candidateFailure(code string, cause error) execution.FailureError {
	if a.startReply == nil {
		return execution.Preparing.Failure(code, cause)
	}
	return a.view.Attempt.Failure(code, cause)
}

// recordSubmissionFailure journals a rejected candidate without replacing the committed turn.
func (a *actor) recordSubmissionFailure(ctx context.Context, failure execution.FailureError, paneScreen string) error {
	update := a.update(execution.SubmissionFailed).rejected(failure)
	var requester string
	if a.release != nil && a.release.reason == releaseStop {
		requester = a.stoppedBy
	} else if errors.Is(failure, branch.ErrFenced) {
		requester = branch.User
	}
	if requester != "" {
		update.cancelCandidate(requester, a.turnKind == turnKindSteer)
	}
	if update.View.CandidateStop.IsSome() && a.release.canConsumeDelivery(a.stoppedBy, a.storageFault()) {
		// The canceled candidate becomes visible before the handle is closed.
		update.ConsumeDelivery = true
		update.View.CandidateDelivered = true
	}
	update.PaneScreen = paneScreen
	if err := a.commit(ctx, update); err != nil {
		return err
	}
	a.replyStart(failure)
	return nil
}

// rejected records a candidate disposition without advancing the accepted prompt.
func (u TurnUpdate) rejected(failure execution.FailureError) TurnUpdate {
	u.EventPromptNumber = u.View.NextPrompt(u.PromptNumber)
	u.SubmissionFailure = mo.Some(failure)
	u.View.Attempt = failure.Disposition()
	return u
}

// cancelCandidate leaves steering attributed to the active turn. Only a stopped
// ordinary follow-up shadows its predecessor after the candidate retires.
func (u *TurnUpdate) cancelCandidate(requester string, steering bool) {
	u.View.Attempt = execution.Canceled
	u.View.CandidateStop = mo.TupleToOption(requester, !steering && requester != "")
}

// replyStart delivers exactly one acceptance or failure to the submitting tool call.
func (a *actor) replyStart(err error) {
	if a.startReply != nil {
		a.startReply <- commandResult{
			outcome: "",
			err:     err,
		}
		a.startReply = nil
	}
}

// finishFailure settles an unfinished turn with its actual cause and delivery uncertainty.
func (a *actor) finishFailure(ctx context.Context, status execution.Status, failure execution.FailureError) error {
	if a.view.Outcome.IsSome() {
		return nil
	}
	return a.commitFailure(ctx, a.failedTurn(status, failure), failure)
}

// commitFailure journals the already constructed failure and preserves its operator evidence.
func (a *actor) commitFailure(ctx context.Context, update TurnUpdate, failure execution.FailureError) error {
	if a.view.Attempt == execution.Queued {
		return a.finishQueued(ctx, update, failure)
	}
	if err := a.commit(ctx, update); err != nil {
		return err
	}
	a.reportFailure(ctx, failure)
	return nil
}

// reportFailure delivers and logs a committed turn failure.
func (a *actor) reportFailure(ctx context.Context, failure execution.FailureError) {
	a.replyStart(failure)
	a.logTurnFailure(ctx, failure)
}

// failedTurn creates a terminal transition without changing the last committed view.
func (a *actor) failedTurn(status execution.Status, failure execution.FailureError) TurnUpdate {
	return a.update(execution.TurnFinished).failed(status, failure)
}

// update starts a transition from the actor's last committed view.
func (a *actor) update(kind execution.EventKind) TurnUpdate {
	update := newTurnUpdate(a.view, a.saved.PromptNumber, a.startedAt, kind)
	if kind == execution.TurnFinished {
		update.FailedAssignment = a.pendingRunID
	}
	return update
}

// followedBy builds a later transition from the result of an earlier one in the same decision.
func (u TurnUpdate) followedBy(kind execution.EventKind) TurnUpdate {
	return newTurnUpdate(u.View, u.PromptNumber, u.StartedAt, kind)
}

// failed gives a terminal update its failure and lifecycle state.
func (u TurnUpdate) failed(status execution.Status, failure execution.FailureError) TurnUpdate {
	u.View = u.View.Fail(status, failure)
	return u
}

// newTurnUpdate appends the next ordered event to its predecessor without publishing it.
func newTurnUpdate(view delegation.View, number int64, startedAt time.Time, kind execution.EventKind) TurnUpdate {
	view.Version.Revision++
	update := TurnUpdate{
		ConsumeDelivery:   false,
		FailedAssignment:  mo.None[string](),
		View:              view,
		Event:             kind,
		BackendID:         "",
		Prompt:            "",
		Assignment:        AssignmentKeep,
		Progress:          execution.Progress{},
		Detail:            nil,
		SubmissionFailure: mo.None[execution.FailureError](),
		Binding:           PreparedLaunch{},
		DriverState:       DriverState{},
		PaneScreen:        "",
		PromptNumber:      number,
		EventPromptNumber: number,
		At:                time.Now(),
		StartedAt:         startedAt,
	}
	if update.RecordsResult() {
		update.Assignment = AssignmentClearPending
	}
	return update
}

// writeFaults preserves the write and protocol causes without sharing delivery facts across prompts.
func (a *actor) writeFaults(update TurnUpdate, cause error) (current, reply execution.FailureError, combined error) {
	current = a.turnFailure(codeStorage, cause)
	reply = a.candidateFailure(codeStorage, cause)
	if candidate, recorded := update.SubmissionFailure.Get(); recorded {
		cause = errors.Join(cause, candidate)
		reply.Uncertain, reply.MayHaveEffects = candidate.Uncertain, candidate.MayHaveEffects
	} else if failure, present := update.View.Failure.Get(); present {
		cause = errors.Join(cause, failure)
		if update.PromptNumber == a.saved.PromptNumber {
			current.Uncertain, current.MayHaveEffects = failure.Uncertain, failure.MayHaveEffects
		}
	}
	if update.Detail != nil {
		cause = errors.Join(cause, update.Detail)
	}
	current.Cause, reply.Cause = cause, cause
	if a.view.Status == execution.Starting {
		return current, current, cause
	}
	// A pending follow-up shadows the settled answer in monitoring, but not in wait.
	if a.view.Current().Status == execution.Starting {
		return reply, reply, cause
	}
	return current, reply, cause
}

// attribute records stop attribution and delivery on terminal updates.
func (a *actor) attribute(u *TurnUpdate) {
	if u.RecordsResult() && u.View.Outcome.OrEmpty() == execution.Stopped && a.stoppedBy != "" {
		u.View.StoppedBy = mo.Some(a.stoppedBy)
	}
	if a.release != nil && a.release.consumeOnCommit && u.RecordsResult() &&
		shouldConsumeStopOutcome(a.stoppedBy, u.View.Outcome.OrEmpty()) {
		u.ConsumeDelivery = true
		u.View.Delivered = true
	}
}

// commit publishes a transition only after SQLite succeeds, or installs a live failure overlay.
func (a *actor) commit(ctx context.Context, update TurnUpdate, following ...TurnUpdate) error {
	a.attribute(&update)
	for i := range following {
		a.attribute(&following[i])
	}
	lastSeq, err := a.manager.repo.CommitTurn(ctx, update, following...)
	if errors.Is(err, branch.ErrFenced) {
		return err
	}
	if err != nil {
		diagnostic := update
		if update.Event == execution.Output && len(following) != 0 {
			// A native batch can carry its failure or terminal details after its progress.
			diagnostic = following[len(following)-1]
		}
		a.writeFailed(ctx, diagnostic, err)
		return err
	}
	settled := update.RecordsResult()
	a.rememberDriverState(update)
	if a.release != nil && update.ConsumeDelivery {
		a.release.consumed = true
	}
	for i := range following {
		if following[i].RecordsResult() {
			settled = true
		}
		a.rememberDriverState(following[i])
		if a.release != nil && following[i].ConsumeDelivery {
			a.release.consumed = true
		}
	}
	if len(following) != 0 {
		update = following[len(following)-1]
	}
	a.view = update.View
	a.view.LastSeq = lastSeq
	if a.view.Status != execution.Starting {
		a.pendingRunID = mo.None[string]()
	}
	a.saved.PromptNumber = update.PromptNumber
	a.startedAt = update.StartedAt
	a.manager.live.ExecutionCommitted(a.view.ID)
	if settled {
		a.manager.notifyQuotaTurnSettled(a.saved.Prepared)
	}
	return nil
}

// writeFailed pins the fault to the last durable revision and attempt, not the rejected proposal.
func (a *actor) writeFailed(ctx context.Context, diagnostic TurnUpdate, err error) {
	failure, reply, cause := a.writeFaults(diagnostic, err)
	if id, assigned := a.pendingRunID.Get(); assigned {
		a.manager.workflows.ReportWorkflowFailure(
			ctx, string(diagnostic.Event), a.saved.origin(), mo.Some(a.view.ID), id, cause,
		)
	}
	if a.release != nil && a.release.reason == releaseStop {
		a.release.writeFault = cause
	}
	a.detach()
	a.view.State = a.view.WithWriteFault(failure)
	a.manager.live.PublishFault(a.view)
	a.replyStart(reply)
	a.logWriteFault(ctx, diagnostic.Event, cause)
}

// rememberDriverState tracks persisted resource and observation state for explicit continuation.
func (a *actor) rememberDriverState(update TurnUpdate) {
	if update.Event.RecordsTurnAcceptance() {
		a.saved.Accepted = true
		a.turnAttempt = update.View.Version.AttemptID
	}
	if update.Event == execution.RuntimeCleanupBlocked {
		a.saved.CleanupBlocked = true
	}
	if update.DriverState.Observation != "" {
		a.saved.Request.Observation = update.DriverState.Observation
	}
	if runtime, changed := update.DriverState.Runtime.Get(); changed {
		a.runtime = runtime
		if runtime == "" {
			a.saved.CleanupBlocked = false
		}
	}
}
