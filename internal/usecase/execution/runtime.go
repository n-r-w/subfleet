package execution

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/n-r-w/subfleet/internal/domain/branch"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/usecase/mcp"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
)

// actor owns transitions and the handle; pending and cancelLoad use the manager lock.
type actor struct {
	stoppedBy    string            // Attribution recorded when stopCommand terminates a turn.
	pendingRunID mo.Option[string] // Workflow run ID tied to the active start attempt.
	manager      *Service
	view         delegation.View // Last committed session view.
	saved        SavedLaunch     // Immutable launch record and latest prompt number.
	adapter      Driver
	pending      []command          // Queued owner commands guarded by manager.mu.
	cancelLoad   context.CancelFunc // Cancels an in-flight cold launch read under manager.mu.
	wake         chan struct{}      // Signals the actor loop when new commands arrive.
	deleted      bool               // Requests retirement after storage deletion; guarded by manager.mu.
	done         chan struct{}      // Closed after the actor and its worker have stopped.
	events       chan DriverEvent   // Ordered stream of events and barriers from the driver.
	epoch        uint64             // Current handle fence epoch.
	turnAttempt  int64              // Last accepted instruction on this handle; admission alone does not replace it.
	handle       AgentHandle        // Live backend handle owned exclusively by this actor.
	cancelHandle context.CancelFunc // Cancels the lifetime context of the active handle.
	cancelSubmit context.CancelFunc // Cancels the current submission I/O without killing the handle.
	busy         bool               // True while the worker goroutine is running a job.
	release      *releaseRequest    // Active teardown request awaiting worker completion.
	idleSince    time.Time          // Timestamp when the current handle last became idle.
	prompt       string             // Prompt text of the candidate awaiting acceptance.
	withContext  bool               // True when the candidate input included workflow guidance.
	turnKind     string             // Lifecycle log label for the candidate attempt.
	startedAt    time.Time          // Start timestamp of the active turn.
	runtime      string             // Persisted retained runtime identifier, if any.
	startReply   chan commandResult // Pending reply channel for the active start or send caller.
}

// newActor allocates the actor mailbox and its lifetime event stream.
func newActor(manager *Service, view delegation.View) *actor {
	return &actor{
		pendingRunID: mo.None[string](),
		stoppedBy:    "",
		manager:      manager,
		view:         view,
		saved:        SavedLaunch{},
		adapter:      nil,
		pending:      nil,
		cancelLoad:   nil,
		wake:         make(chan struct{}, 1),
		deleted:      false,
		done:         make(chan struct{}),
		events:       make(chan DriverEvent),
		epoch:        0,
		turnAttempt:  0,
		handle:       nil,
		cancelHandle: nil,
		cancelSubmit: nil,
		busy:         false,
		release:      nil,
		idleSince:    time.Time{},
		prompt:       "",
		withContext:  false,
		turnKind:     "",
		startedAt:    time.Time{},
		runtime:      "",
		startReply:   nil,
	}
}

// run keeps durability barriers responsive while one worker executes serialized I/O.
func (a *actor) run(ctx context.Context) {
	defer a.manager.actors.Done()
	defer close(a.done)
	jobs := make(chan func() workerResult, 1)
	results := make(chan workerResult)
	workerDone := make(chan struct{})
	go runWorker(jobs, results, workerDone)
	defer func() {
		close(jobs)
		<-workerDone
	}()

	shutdown := a.manager.shutdown
	for {
		if shutdown != nil {
			select {
			case <-shutdown:
				shutdown = nil
				a.beginShutdown()
			default:
			}
		}
		if !a.busy && a.release == nil && a.handle == nil && a.evict(shutdown == nil) {
			return
		}
		if a.release != nil && !a.busy {
			a.releaseHandle(ctx, jobs)
		} else if shutdown != nil && a.release == nil {
			if cmd, ok := a.nextCommand(); ok {
				a.dispatch(ctx, jobs, cmd)
				continue
			}
		}
		shutdown = a.waitForActivity(ctx, results, shutdown)
	}
}

// waitForActivity processes one event and arms a deadline only for an idle handle.
func (a *actor) waitForActivity(
	ctx context.Context,
	results <-chan workerResult,
	shutdown chan struct{},
) chan struct{} {
	var deadline <-chan time.Time
	if a.handle != nil && !a.busy && a.view.Status == execution.Idle && a.saved.IdleTTLSeconds > 0 {
		timer := time.NewTimer(time.Until(a.idleSince.Add(time.Duration(a.saved.IdleTTLSeconds) * time.Second)))
		defer timer.Stop()
		deadline = timer.C
	}
	select {
	case ev := <-a.events:
		a.applyEvent(ctx, ev)
	case result := <-results:
		if result.released {
			a.finishRelease(ctx, result)
		} else {
			a.finishSubmit(ctx, result)
		}
	case <-deadline:
		a.release = &releaseRequest{
			consumeOnCommit: false,
			consumed:        false,
			reason:          releaseIdle,
			lateHandle:      nil,
			reply:           nil,
			loss:            nil,
			writeFault:      nil,
			handoff:         nil,
		}
	case <-shutdown:
		shutdown = nil
		a.beginShutdown()
	case <-a.wake:
	}
	return shutdown
}

// dispatch starts an owned command or reports why no backend can service it.
func (a *actor) dispatch(ctx context.Context, jobs chan<- func() workerResult, cmd command) {
	switch cmd.kind {
	case checkoutReleaseCommand:
		a.dispatchCheckoutRelease(ctx, cmd)
	case stopCommand, lifecycleStopCommand:
		a.dispatchStop(ctx, cmd)
	case startCommand, sendCommand:
		if err := a.canSubmit(cmd.kind); err != nil {
			cmd.reply <- commandResult{
				outcome: "",
				err:     err,
			}
			return
		}
		a.submit(ctx, jobs, cmd)
	}
}

// dispatchStop returns a settled outcome or starts teardown of the owned runtime.
func (a *actor) dispatchStop(ctx context.Context, cmd command) {
	a.stoppedBy = cmd.stoppedBy
	if a.handle == nil && a.runtime == "" && !a.busy &&
		(a.view.Status == execution.Suspended || a.view.Status == execution.Error) {
		fault := a.storageFault()
		if cmd.kind == lifecycleStopCommand || cmd.kind == checkoutReleaseCommand {
			// With no handle left, an old storage fault is not a release failure.
			fault = nil
		}
		current := a.view.Current()
		outcome := current.Outcome.OrEmpty()
		if fault == nil && cmd.kind == stopCommand && shouldConsumeStopOutcome(cmd.stoppedBy, outcome) {
			fault = a.manager.consumeStopOutcome(ctx, current)
		}
		cmd.reply <- commandResult{
			outcome: outcome,
			err:     fault,
		}
		return
	}
	a.release = &releaseRequest{
		consumeOnCommit: false,
		consumed:        false,
		reason:          releaseStop,
		reply:           cmd.reply,
		loss:            nil,
		writeFault:      nil,
		lateHandle:      nil,
		handoff:         nil,
	}
	a.fenceHandle()
	if a.cancelSubmit != nil {
		a.cancelSubmit()
	}
	// Launch runs on the handle lifetime. Cancel a blocked acquisition, not
	// the observation stream of an accepted turn that still needs a drain.
	if a.handle == nil && a.view.Attempt == execution.Preparing && a.cancelHandle != nil {
		a.cancelHandle()
	}
}

// canSubmit rejects unsafe continuation before any external input.
func (a *actor) canSubmit(kind commandKind) error {
	if kind == sendCommand && a.view.Status != execution.Error && a.view.Attempt.Pending() {
		return delegation.PreviousMessagePending.WithCause(
			errors.New("the backend has not delivered the preceding steering input"),
		)
	}
	if a.runtime != "" && a.handle == nil {
		return delegation.SessionNotResumable.WithCause(
			fmt.Errorf("session %q retains an unreleased resource", a.view.LocalID),
		)
	}
	if a.adapter == nil {
		return fmt.Errorf("no driver for saved launch %q", a.saved.Prepared.Driver)
	}
	if kind != startCommand && a.view.Status == execution.Error {
		if cause, ok := a.view.Failure.Get(); ok {
			return delegation.SessionNotResumable.WithCause(
				fmt.Errorf("session %q cannot be resumed: %w", a.view.LocalID, cause),
			)
		}
		return delegation.SessionNotResumable.WithCause(fmt.Errorf("session %q is in error state", a.view.LocalID))
	}
	if kind == startCommand || a.handle != nil {
		return nil
	}
	if a.view.CanResume(a.saved.Accepted, a.saved.Request.BackendID) {
		return nil
	}
	if cause, ok := a.view.Failure.Get(); ok {
		return delegation.SessionNotResumable.WithCause(
			fmt.Errorf("session %q cannot be resumed: %w", a.view.LocalID, cause),
		)
	}
	return delegation.SessionNotResumable.WithCause(fmt.Errorf("session %q has no resumable handle", a.view.LocalID))
}

// submit snapshots the next worker operation without giving it ownership of actor state.
func (a *actor) submit(ctx context.Context, jobs chan<- func() workerResult, cmd command) {
	a.startReply = cmd.reply
	if cmd.kind == sendCommand && !a.admitFollowUp(ctx, cmd) {
		return
	}
	var handleCtx context.Context
	resuming := a.handle == nil && cmd.kind != startCommand
	if a.handle == nil {
		a.epoch = a.manager.epochs.Add(1)
		handleCtx, a.cancelHandle = context.WithCancel(ctx)
		a.saved.Request.Epoch = a.epoch
		a.saved.Request.SessionUsage = a.view.SessionUsage
	}
	submitCtx, cancel := context.WithCancel(ctx)
	a.cancelSubmit = cancel
	a.prompt = cmd.prompt
	a.withContext = false
	a.busy = true
	handle, adapter, saved, events := a.handle, a.adapter, a.saved, a.events
	switch {
	case cmd.kind == startCommand:
		a.turnKind = turnKindStart
		a.logReserved(ctx)
	case resuming:
		a.turnKind = turnKindResume
		a.logResuming(ctx, a.view.NextPrompt(a.saved.PromptNumber))
	case a.view.Status == execution.Running:
		a.turnKind = turnKindSteer
	default:
		a.turnKind = turnKindSend
	}
	workflows, attemptID := a.manager.workflows, a.view.Version.AttemptID
	delegatedMemory := a.manager.delegatedMemoryGuidance
	jobs <- func() workerResult {
		return submitWork(
			handleCtx,
			submitCtx,
			handle,
			adapter,
			saved,
			cmd,
			attemptID,
			workflows,
			delegatedMemory,
			events,
		)
	}
}

// admitFollowUp rejects unavailable checkouts before admitting a delegated send, without faulting on reversible guards.
func (a *actor) admitFollowUp(ctx context.Context, cmd command) bool {
	if err := a.manager.checkDelegatedCheckout(ctx, a.saved); err != nil {
		a.replyStart(err)
		// Refusing a steer must not fence observations from the acknowledged turn.
		if a.view.Status != execution.Running && errors.Is(err, workspace.ErrWorktreeRemoved) {
			a.detach()
		}
		return false
	}
	next := a.view.Admit()
	if err := a.manager.repo.AdmitAttempt(ctx, next, a.view.NextPrompt(a.saved.PromptNumber), cmd.call.ID); err != nil {
		if _, rejected := errors.AsType[delegation.RejectionError](err); rejected ||
			errors.Is(err, mcp.ErrStaleCall) || errors.Is(err, branch.ErrFenced) ||
			errors.Is(err, workspace.ErrWorktreeBusy) || errors.Is(err, workspace.ErrWorktreeRemoved) {
			a.replyStart(err)
			return false
		}
		const admission execution.EventKind = "admission"
		a.writeFailed(ctx, a.update(admission), err)
		return false
	}
	a.view.State = next
	a.view.CandidateDelivered = false
	a.manager.live.ExecutionCommitted(a.view.ID)
	if cmd.call.ID.IsSome() {
		a.manager.managedNotify(cmd.call.Owner)
	}
	return true
}

// finishSubmit attaches only a current worker handle and disposes of a detached one before reuse.
func (a *actor) finishSubmit(ctx context.Context, result workerResult) {
	if !a.completeWork(result) {
		return
	}
	if a.cancelSubmit != nil {
		a.cancelSubmit()
		a.cancelSubmit = nil
	}
	if a.release != nil {
		a.retireSubmission(ctx, result)
		return
	}
	if result.handle != nil {
		a.handle = result.handle
	}
	if result.err == nil && a.handle != nil {
		if attachable, ok := a.handle.(AttachableHandle); ok {
			a.manager.live.SetAttachHint(a.view.ID, attachable.AttachHint())
		}
	}
	if a.startReply != nil && result.err != nil {
		if errors.Is(result.err, branch.ErrFenced) {
			// The durable fence can beat Fleet's mailbox command. Retire the
			// candidate now, before a cold actor can be evicted without replying.
			if a.view.Status != execution.Starting && a.view.Attempt.Pending() {
				_ = a.recordSubmissionFailure(ctx, a.submissionFailure(result.err), "")
			}
			return
		}
		a.failJob(ctx, result.err)
	}
}

// completeWork checks the job identity, not the revision advanced by intervening observations.
// A retiring generation remains eligible only for disposition and cleanup.
func (a *actor) completeWork(result workerResult) bool {
	epoch := a.epoch
	if a.release != nil {
		epoch = a.saved.Request.Epoch
	}
	if result.epoch != epoch || result.attemptID != a.view.Version.AttemptID {
		return false
	}
	a.busy = false
	return true
}

// retireSubmission keeps a late acquisition out of the live handle slot. An
// unfinished follow-up needs a separate disposition even if its predecessor settled.
func (a *actor) retireSubmission(ctx context.Context, result workerResult) {
	a.release.lateHandle = result.handle
	if a.startReply == nil || !a.view.Attempt.Pending() || a.release.reason == releaseShutdown {
		return
	}
	if _, exited := errors.AsType[SubmissionExitError](result.err); exited {
		a.failJob(ctx, result.err)
		return
	}
	if a.view.Status == execution.Starting {
		return
	}
	cause := result.err
	if cause == nil {
		cause = context.Canceled
	}
	_ = a.recordSubmissionFailure(ctx, a.submissionFailure(cause), "")
}

// fenceHandle rejects further events from this handle without closing its pipes.
func (a *actor) fenceHandle() { a.epoch = a.manager.epochs.Add(1) }

// detach invalidates the epoch and cancels outstanding protocol work.
func (a *actor) detach() {
	a.fenceHandle()
	a.manager.live.SetAttachHint(a.view.ID, execution.AttachHint{})
	if a.cancelSubmit != nil {
		a.cancelSubmit()
	}
	if a.cancelHandle != nil {
		a.cancelHandle()
		a.cancelHandle = nil
	}
	if a.release == nil {
		a.release = &releaseRequest{
			consumeOnCommit: false,
			consumed:        false,
			reason:          releaseFailure,
			lateHandle:      nil,
			reply:           nil,
			loss:            nil,
			writeFault:      nil,
			handoff:         nil,
		}
	}
}

// beginShutdown cancels unacknowledged I/O and closes rather than submitting new prompts.
func (a *actor) beginShutdown() {
	if a.release != nil {
		return
	}
	a.release = &releaseRequest{
		consumeOnCommit: false,
		consumed:        false,
		reason:          releaseShutdown,
		lateHandle:      nil,
		reply:           nil,
		loss:            nil,
		writeFault:      nil,
		handoff:         nil,
	}
	a.detach()
}

// storageFault reports a pinned failure without discarding the last durably observed result.
func (a *actor) storageFault() error {
	if failure, ok := a.view.Failure.Get(); ok && failure.Code == codeStorage {
		return failure
	}
	return nil
}
