package session

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/samber/mo"

	state "github.com/n-r-w/subfleet/internal/domain/session"
)

const (
	sessionReserved   = "session reserved"                       // sessionReserved logs launch reservation.
	sessionAccepted   = "turn accepted"                          // sessionAccepted identifies a durable acknowledgment.
	sessionSettled    = "turn settled"                           // sessionSettled identifies committed terminal state.
	sessionWriteFault = "session write failed; backend detached" // sessionWriteFault identifies a live storage fault.
	codeStorage       = "storage_write_failed"                   // codeStorage classifies a failed commit.
	codeLaunch        = "launch_failed"                          // codeLaunch classifies failure before prompt write.
	codeSubmission    = "submission_uncertain"                   // codeSubmission classifies unconfirmed input.
	codeQueued        = "prompt_queued"                          // codeQueued classifies input queued on an existing run.
	codeRefused       = "prompt_refused"                         // codeRefused classifies a known backend refusal.
	codeExit          = "backend_exited"                         // codeExit classifies exit without a settlement.
	codeTurn          = "turn_failed"                            // codeTurn classifies a backend-reported failed turn.
	codeCorrupted     = "session_corrupted"                      // codeCorrupted marks a non-resumable failure.
	sessionFailed     = "turn failed"                            // sessionFailed logs a failed turn safely.
	codeShutdown      = "daemon_shutdown"                        // codeShutdown classifies a turn interrupted by shutdown.
)

// RefusalError marks an explicit backend rejection as distinct from ambiguous delivery.
type RefusalError struct{ Cause error }

// Error returns the preserved backend refusal text.
func (r RefusalError) Error() string { return r.Cause.Error() }

// Unwrap exposes the original refusal cause.
func (r RefusalError) Unwrap() error { return r.Cause }

// HandledInputError reports input that ran outside a managed turn and may have had effects.
type HandledInputError struct{ Cause error }

// Error returns the preserved handled-input diagnostic.
func (r HandledInputError) Error() string { return r.Cause.Error() }

// Unwrap exposes the original handled-input cause.
func (r HandledInputError) Unwrap() error { return r.Cause }

// QueuedInputError reports input placed on an existing run rather than accepted as a managed turn.
type QueuedInputError struct{ Cause error }

// Error returns the preserved queue diagnostic.
func (r QueuedInputError) Error() string { return r.Cause.Error() }

// Unwrap exposes the original queue diagnostic.
func (r QueuedInputError) Unwrap() error { return r.Cause }

// InputNotSentError proves no prompt reached the backend without retaining the affected handle.
type InputNotSentError struct{ Cause error }

// Error returns the original pre-input failure text.
func (e InputNotSentError) Error() string { return e.Cause.Error() }

// Unwrap preserves the cause of the pre-input failure.
func (e InputNotSentError) Unwrap() error { return e.Cause }

// SubmissionExitError carries a confirmed submission-time exit and operator-only pane evidence.
type SubmissionExitError struct {
	Cause      error
	PaneScreen string
}

// Error returns the original diagnostic without the pane snapshot.
func (e SubmissionExitError) Error() string { return e.Cause.Error() }

// Unwrap preserves the original exit diagnostic.
func (e SubmissionExitError) Unwrap() error { return e.Cause }

// failJob distinguishes a refusal from ambiguous prompt delivery and pre-input launch failure.
func (a *actor) failJob(ctx context.Context, err error) {
	// A submission deadline can race with the driver's receipt of our committed acknowledgment.
	if a.accepted {
		return
	}
	failure := a.submissionFailure(err)
	exit, _ := errors.AsType[SubmissionExitError](err)
	if a.view.Status != state.Starting {
		if a.recordSubmissionFailure(ctx, failure, exit.PaneScreen) != nil {
			return
		}
		if failure.Code == codeRefused && a.view.Status != state.Suspended {
			return
		}
		failure = a.turnFailure(codeTurn, err)
		exit.PaneScreen = ""
	}
	if a.view.Outcome.IsNone() {
		update := a.failedTurn(state.Error, failure)
		update.PaneScreen = exit.PaneScreen
		_ = a.commitFailure(ctx, update, failure)
	}
	a.detach()
}

// submissionFailure distinguishes an explicit refusal from ambiguous or non-turn input.
func (a *actor) submissionFailure(err error) state.FailureError {
	var refusal RefusalError
	var handled HandledInputError
	var queued QueuedInputError
	var notSent InputNotSentError
	code := codeLaunch
	switch {
	case errors.As(err, &handled):
		code = state.CodePromptHandled
	case errors.As(err, &queued):
		code = codeQueued
	case errors.As(err, &refusal):
		code = codeRefused
	case a.attempted && !errors.As(err, &notSent):
		code = codeSubmission
	}
	return state.FailureError{
		Code:           code,
		Message:        err.Error(),
		Uncertain:      code == codeSubmission,
		MayHaveEffects: code == state.CodePromptHandled || code == codeQueued,
	}
}

// turnFailure describes delivery of the turn in the committed view, not a later attempt.
func (a *actor) turnFailure(code string, cause error) state.FailureError {
	return state.FailureError{
		Code:           code,
		Message:        cause.Error(),
		MayHaveEffects: false,
		Uncertain:      a.view.Status == state.Starting && a.attempted && !a.accepted,
	}
}

// candidateFailure describes delivery of the separate follow-up still awaiting a reply.
func (a *actor) candidateFailure(code string, cause error) state.FailureError {
	return state.FailureError{
		Code:           code,
		Message:        cause.Error(),
		MayHaveEffects: false,
		Uncertain:      a.startReply != nil && a.attempted && !a.accepted,
	}
}

// recordSubmissionFailure journals a rejected candidate without replacing the committed turn.
func (a *actor) recordSubmissionFailure(ctx context.Context, failure state.FailureError, paneScreen string) error {
	update := a.update(state.SubmissionFailed)
	update.EventPromptNumber = update.nextPromptNumber()
	update.SubmissionFailure = mo.Some(failure)
	update.PaneScreen = paneScreen
	if err := a.commit(ctx, update); err != nil {
		return err
	}
	a.replyStart(failure)
	return nil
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
func (a *actor) finishFailure(ctx context.Context, status state.Status, failure state.FailureError) error {
	if a.view.Outcome.IsSome() {
		return nil
	}
	return a.commitFailure(ctx, a.failedTurn(status, failure), failure)
}

// commitFailure journals the already constructed failure and preserves its operator evidence.
func (a *actor) commitFailure(ctx context.Context, update TurnUpdate, failure state.FailureError) error {
	if a.queued {
		return a.finishQueued(ctx, update, failure)
	}
	if err := a.commit(ctx, update); err != nil {
		return err
	}
	a.reportFailure(ctx, failure)
	return nil
}

// reportFailure delivers and logs a committed turn failure.
func (a *actor) reportFailure(ctx context.Context, failure state.FailureError) {
	a.replyStart(failure)
	slog.WarnContext(ctx, sessionFailed, "session_id", a.view.ID, "code", failure.Code, "uncertain", failure.Uncertain)
}

// failedTurn creates a terminal transition without changing the last committed view.
func (a *actor) failedTurn(status state.Status, failure state.FailureError) TurnUpdate {
	return a.update(state.TurnFinished).failed(status, failure)
}

// update starts a transition from the actor's last committed view.
func (a *actor) update(kind state.EventKind) TurnUpdate {
	return newTurnUpdate(a.view, a.saved.PromptNumber, a.startedAt, kind)
}

// followedBy builds a later transition from the result of an earlier one in the same decision.
func (u TurnUpdate) followedBy(kind state.EventKind) TurnUpdate {
	return newTurnUpdate(u.View, u.PromptNumber, u.StartedAt, kind)
}

// failed gives a terminal update its failure and lifecycle state.
func (u TurnUpdate) failed(status state.Status, failure state.FailureError) TurnUpdate {
	u.View.Status = status
	u.View.Outcome = mo.Some(state.Failed)
	u.View.Failure = mo.Some(failure)
	return u
}

// newTurnUpdate appends the next ordered event to its predecessor without publishing it.
func newTurnUpdate(view state.View, number int64, startedAt time.Time, kind state.EventKind) TurnUpdate {
	view.LastSeq++
	return TurnUpdate{
		View:              view,
		Event:             kind,
		BackendID:         "",
		Prompt:            "",
		Progress:          state.Progress{},
		Detail:            "",
		SubmissionFailure: mo.None[state.FailureError](),
		Binding:           PreparedLaunch{},
		DriverState:       DriverState{},
		PaneScreen:        "",
		PromptNumber:      number,
		EventPromptNumber: number,
		At:                time.Now(),
		StartedAt:         startedAt,
	}
}

// writeFaults preserves the write and protocol causes without sharing delivery facts across prompts.
func (a *actor) writeFaults(update TurnUpdate, cause error) (current, reply state.FailureError, combined error) {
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
	if update.Detail != "" {
		cause = errors.Join(cause, errors.New(update.Detail))
	}
	current.Message, reply.Message = cause.Error(), cause.Error()
	if a.view.Status == state.Starting {
		return current, current, cause
	}
	return current, reply, cause
}

// commit publishes a transition only after SQLite succeeds, or installs a live failure overlay.
func (a *actor) commit(ctx context.Context, update TurnUpdate, following ...TurnUpdate) error {
	if err := a.manager.repo.CommitTurn(ctx, update, following...); err != nil {
		diagnostic := update
		if update.Event == state.Output && len(following) != 0 {
			// A native batch can carry its failure or terminal details after its progress.
			diagnostic = following[len(following)-1]
		}
		failure, reply, cause := a.writeFaults(diagnostic, err)
		if a.release != nil && a.release.reason == releaseStop {
			a.release.writeFault = cause
		}
		a.detach()
		a.view.Status = state.Error
		if a.view.Outcome.IsNone() {
			a.view.Outcome = mo.Some(state.Failed)
		}
		a.view.Failure = mo.Some(failure)
		a.manager.publishFault(a.view)
		a.replyStart(reply)
		slog.ErrorContext(ctx, sessionWriteFault,
			"session_id", a.view.ID, "event", update.Event, "code", codeStorage, "error", cause,
		)
		return err
	}
	a.rememberDriverState(update)
	for i := range following {
		a.rememberDriverState(following[i])
	}
	if len(following) != 0 {
		update = following[len(following)-1]
	}
	a.view = update.View
	a.saved.PromptNumber = update.PromptNumber
	a.startedAt = update.StartedAt
	a.manager.notify(a.view.ID)
	return nil
}

// rememberDriverState tracks persisted resource and observation state for explicit continuation.
func (a *actor) rememberDriverState(update TurnUpdate) {
	if update.Event == state.RuntimeCleanupBlocked {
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
