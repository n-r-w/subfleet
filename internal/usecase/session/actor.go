package session

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/samber/mo"

	state "github.com/n-r-w/subfleet-go/internal/domain/session"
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

// actor is the sole writer of the session state after reservation.
type actor struct {
	manager      *Service
	view         state.View
	epoch        uint64
	prompt       string
	attempted    bool
	accepted     bool
	startedAt    time.Time
	startReply   chan<- error
	cancelHandle context.CancelFunc
	cancelSubmit context.CancelFunc
}

// workerResult reports the serialized launch and submission job even after detach.
type workerResult struct {
	epoch uint64
	err   error
}

// runActor processes driver events while the separate worker performs backend I/O.
func (s *Service) runActor(
	ctx context.Context,
	view state.View,
	adapter Driver,
	prepared PreparedLaunch,
	launch LaunchRequest,
	prompt string,
	started chan<- error,
) {
	handleCtx, cancelHandle := context.WithCancel(ctx)
	defer cancelHandle()
	submitCtx, cancelSubmit := context.WithCancel(handleCtx)
	defer cancelSubmit()
	a := actor{
		manager:      s,
		view:         view,
		epoch:        launch.Epoch,
		prompt:       prompt,
		attempted:    false,
		accepted:     false,
		startedAt:    time.Time{},
		startReply:   started,
		cancelHandle: cancelHandle,
		cancelSubmit: cancelSubmit,
	}
	events := make(chan DriverEvent)
	results := make(chan workerResult, 1)
	release := make(chan struct{})
	cleanup := make(chan error, 1)
	go runWorker(handleCtx, submitCtx, adapter, prepared, launch, prompt, events, results, release, cleanup)
	slog.InfoContext(
		ctx,
		sessionReserved,
		"session_id",
		view.ID,
		"handler",
		prepared.HandlerID,
		"version",
		prepared.InstalledVersion,
	)
	s.notify()
	for a.epoch == launch.Epoch {
		select {
		case ev := <-events:
			a.applyEvent(ctx, ev)
		case result := <-results:
			if result.epoch == a.epoch && result.err != nil {
				a.failJob(ctx, result.err)
			}
		case <-s.shutdown:
			if a.view.Outcome.IsNone() {
				a.fail(ctx, codeShutdown, errClosing, a.attempted && !a.accepted)
			}
			a.detach()
		}
	}
	close(release)
	if err := <-cleanup; err != nil {
		s.mu.Lock()
		s.cleanupErr = errors.Join(s.cleanupErr, err)
		s.mu.Unlock()
	}
	if failure, ok := a.view.Failure.Get(); ok && failure.Code == codeStorage {
		// Keep the detached actor and its live failure until shutdown.
		<-s.shutdown
	}
}

// runWorker executes backend operations serially and closes even a handle returned after detach.
func runWorker(
	handleCtx, submitCtx context.Context,
	adapter Driver,
	prepared PreparedLaunch,
	launch LaunchRequest,
	prompt string,
	events chan<- DriverEvent,
	result chan<- workerResult,
	release <-chan struct{},
	cleanup chan<- error,
) {
	handle, err := adapter.Launch(handleCtx, prepared, launch, events)
	if err == nil {
		err = handle.Submit(submitCtx, prompt)
	}
	result <- workerResult{epoch: launch.Epoch, err: err}
	<-release
	if handle != nil {
		cleanup <- handle.Close()
		return
	}
	cleanup <- nil
}

// detach invalidates the epoch and cancels outstanding protocol work.
func (a *actor) detach() {
	a.epoch++
	a.cancelSubmit()
	a.cancelHandle()
}

// failJob distinguishes a refusal from ambiguous prompt delivery and pre-input launch failure.
func (a *actor) failJob(ctx context.Context, err error) {
	// A submission deadline can race with the driver's receipt of our committed acknowledgment.
	if a.accepted {
		return
	}
	var refusal RefusalError
	var handled HandledInputError
	var queued QueuedInputError
	switch {
	case errors.As(err, &handled):
		a.fail(ctx, state.CodePromptHandled, err, false)
	case errors.As(err, &queued):
		a.fail(ctx, codeQueued, err, false)
	case errors.As(err, &refusal):
		a.fail(ctx, codeRefused, err, false)
	case a.attempted:
		a.fail(ctx, codeSubmission, err, true)
	default:
		a.fail(ctx, codeLaunch, err, false)
	}
	a.detach()
}

// replyStart delivers exactly one acceptance or failure to the original tool call.
func (a *actor) replyStart(err error) {
	if a.startReply != nil {
		a.startReply <- err
		a.startReply = nil
	}
}

// fail settles an unfinished turn with its actual cause and delivery uncertainty.
func (a *actor) fail(ctx context.Context, code string, err error, uncertain bool) {
	if a.view.Outcome.IsSome() {
		return
	}
	failure := state.FailureError{
		Code:           code,
		Message:        err.Error(),
		Uncertain:      uncertain,
		MayHaveEffects: code == state.CodePromptHandled || code == codeQueued,
	}
	update := a.update(state.TurnFinished)
	update.View.Status = state.Error
	update.View.Outcome = mo.Some(state.Failed)
	update.View.Failure = mo.Some(failure)
	if a.commit(ctx, update) == nil {
		a.replyStart(failure)
		slog.WarnContext(
			ctx,
			sessionFailed,
			"session_id",
			a.view.ID,
			"code",
			failure.Code,
			"uncertain",
			failure.Uncertain,
		)
	}
}

// update starts a transition from the actor's last committed view.
func (a *actor) update(kind state.EventKind) TurnUpdate {
	view := a.view
	view.LastSeq++
	return TurnUpdate{
		View:       view,
		Event:      kind,
		BackendID:  "",
		Prompt:     "",
		Progress:   state.Progress{},
		ExitDetail: "",
		At:         time.Now(),
		StartedAt:  a.startedAt,
	}
}

// commit publishes a transition only after SQLite succeeds, or installs a live failure overlay.
func (a *actor) commit(ctx context.Context, update TurnUpdate) error {
	if err := a.manager.repo.CommitTurn(ctx, update); err != nil {
		cause := err
		uncertain := a.attempted && !a.accepted
		mayHaveEffects := false
		if failure, ok := update.View.Failure.Get(); ok {
			cause = errors.Join(cause, failure)
			uncertain = failure.Uncertain
			mayHaveEffects = failure.MayHaveEffects
		}
		if update.ExitDetail != "" {
			cause = errors.Join(cause, errors.New(update.ExitDetail))
		}
		failure := state.FailureError{
			Code:           codeStorage,
			Message:        cause.Error(),
			Uncertain:      uncertain,
			MayHaveEffects: mayHaveEffects,
		}
		a.detach()
		a.view.Status = state.Error
		if a.view.Outcome.IsNone() {
			a.view.Outcome = mo.Some(state.Failed)
		}
		a.view.Failure = mo.Some(failure)
		a.manager.publishFault(a.view)
		a.replyStart(failure)
		slog.ErrorContext(ctx, sessionWriteFault, "session_id", a.view.ID, "event", update.Event, "code", codeStorage)
		return err
	}
	a.view = update.View
	a.manager.notify()
	return nil
}
