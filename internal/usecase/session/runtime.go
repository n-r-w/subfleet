package session

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/controller/mcp"
	state "github.com/n-r-w/subfleet/internal/domain/session"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// workflowEventRequest queues one committed workflow lifecycle event for the resident actor to record.
type workflowEventRequest struct {
	event workflow.Event
	done  chan struct{}
}

// actor owns transitions and the handle; only pending and workflowEvents are shared under the manager lock.
type actor struct {
	pendingRunID   mo.Option[string]
	manager        *Service
	view           state.View
	saved          SavedLaunch
	adapter        Driver
	pending        []command
	workflowEvents []workflowEventRequest
	wake           chan struct{}
	events         chan DriverEvent
	epoch          uint64
	handle         AgentHandle
	cancelHandle   context.CancelFunc
	cancelSubmit   context.CancelFunc
	busy           bool
	release        *releaseRequest
	idleSince      time.Time
	prompt         string
	withContext    bool
	turnKind       string
	attempted      bool
	accepted       bool
	stopCanceled   bool
	queued         bool
	startedAt      time.Time
	runtime        string
	startReply     chan commandResult
}

// newActor allocates the actor mailbox and its lifetime event stream.
func newActor(manager *Service, view state.View) *actor {
	return &actor{
		pendingRunID:   mo.None[string](),
		manager:        manager,
		view:           view,
		saved:          SavedLaunch{},
		adapter:        nil,
		pending:        nil,
		workflowEvents: nil,
		wake:           make(chan struct{}, 1),
		events:         make(chan DriverEvent),
		epoch:          0,
		handle:         nil,
		cancelHandle:   nil,
		cancelSubmit:   nil,
		busy:           false,
		release:        nil,
		idleSince:      time.Time{},
		prompt:         "",
		withContext:    false,
		turnKind:       "",
		attempted:      false,
		accepted:       false,
		stopCanceled:   false,
		queued:         false,
		startedAt:      time.Time{},
		runtime:        "",
		startReply:     nil,
	}
}

// run keeps durability barriers responsive while one worker executes serialized I/O.
func (a *actor) run(ctx context.Context) {
	defer a.manager.actors.Done()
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
		a.drainWorkflowEvents(ctx)
		if shutdown != nil {
			select {
			case <-shutdown:
				shutdown = nil
				a.beginShutdown()
			default:
			}
		}
		if a.release != nil && !a.busy {
			a.releaseHandle(ctx, jobs)
		} else if shutdown != nil && a.release == nil {
			if cmd, ok := a.nextCommand(); ok {
				a.dispatch(ctx, jobs, cmd)
				continue
			}
		}
		if !a.busy && a.release == nil && a.handle == nil && a.evict(shutdown == nil) {
			return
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
	if a.handle != nil && !a.busy && a.view.Status == state.Idle && a.saved.IdleTTLSeconds > 0 {
		timer := time.NewTimer(time.Until(a.idleSince.Add(time.Duration(a.saved.IdleTTLSeconds) * time.Second)))
		defer timer.Stop()
		deadline = timer.C
	}
	select {
	case ev := <-a.events:
		a.applyEvent(ctx, ev)
	case result := <-results:
		a.busy = false
		if result.released {
			a.finishRelease(ctx, result)
		} else {
			a.finishSubmit(ctx, result)
		}
	case <-deadline:
		a.release = &releaseRequest{
			reason:     releaseIdle,
			reply:      nil,
			loss:       nil,
			writeFault: nil,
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
	case stopCommand:
		if a.handle == nil && a.runtime != "" {
			a.release = &releaseRequest{
				reason:     releaseStop,
				reply:      cmd.reply,
				loss:       nil,
				writeFault: nil,
			}
			return
		}
		if a.handle == nil && !a.stopCanceled {
			if a.view.Outcome.IsNone() {
				cmd.reply <- commandResult{
					outcome: "",
					err:     fmt.Errorf("session %q has no owned handle", a.view.LocalID),
				}
				return
			}
			if a.view.Status == state.Suspended || a.view.Status == state.Error {
				cmd.reply <- commandResult{
					outcome: a.view.Outcome.OrEmpty(),
					err:     a.storageFault(),
				}
				return
			}
		}
		a.release = &releaseRequest{
			reason:     releaseStop,
			reply:      cmd.reply,
			loss:       nil,
			writeFault: nil,
		}
		a.fenceHandle()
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

// canSubmit rejects unsafe continuation before any external input.
func (a *actor) canSubmit(kind commandKind) error {
	if a.queued {
		return mcp.PreviousMessagePending.WithCause(
			errors.New("the backend has not delivered the preceding steering input"),
		)
	}
	if a.runtime != "" && a.handle == nil {
		return mcp.SessionNotResumable.WithCause(
			fmt.Errorf("session %q retains an unreleased resource", a.view.LocalID),
		)
	}
	if a.adapter == nil {
		return fmt.Errorf("no driver for saved launch %q", a.saved.Prepared.Driver)
	}
	if kind != startCommand && a.view.Status == state.Error {
		if cause, ok := a.view.Failure.Get(); ok {
			return mcp.SessionNotResumable.WithCause(
				fmt.Errorf("session %q cannot be resumed: %w", a.view.LocalID, cause),
			)
		}
		return mcp.SessionNotResumable.WithCause(fmt.Errorf("session %q is in error state", a.view.LocalID))
	}
	if kind == startCommand || a.handle != nil {
		return nil
	}
	if a.view.Status == state.Suspended && a.saved.Accepted && a.saved.Request.BackendID != "" {
		return nil
	}
	if cause, ok := a.view.Failure.Get(); ok {
		return mcp.SessionNotResumable.WithCause(
			fmt.Errorf("session %q cannot be resumed: %w", a.view.LocalID, cause),
		)
	}
	return mcp.SessionNotResumable.WithCause(fmt.Errorf("session %q has no resumable handle", a.view.LocalID))
}

// submit snapshots the next worker operation without giving it ownership of actor state.
func (a *actor) submit(ctx context.Context, jobs chan<- func() workerResult, cmd command) {
	var handleCtx context.Context
	resuming := a.handle == nil && cmd.kind != startCommand
	if a.handle == nil {
		a.epoch = a.manager.epochs.Add(1)
		handleCtx, a.cancelHandle = context.WithCancel(ctx)
		a.saved.Request.Epoch = a.epoch
	}
	submitCtx, cancel := context.WithCancel(ctx)
	a.cancelSubmit = cancel
	a.prompt, a.startReply = cmd.prompt, cmd.reply
	a.attempted, a.accepted, a.stopCanceled = false, false, false
	a.withContext = false
	a.busy = true
	handle, adapter, saved, events := a.handle, a.adapter, a.saved, a.events
	switch {
	case cmd.kind == startCommand:
		a.turnKind = turnKindStart
		a.logReserved(ctx)
	case resuming:
		a.turnKind = turnKindResume
		a.logResuming(ctx, a.saved.PromptNumber+1)
	case a.view.Status == state.Running:
		a.turnKind = turnKindSteer
	default:
		a.turnKind = turnKindSend
	}
	workflows := a.manager.workflows
	jobs <- func() workerResult {
		return submitWork(handleCtx, submitCtx, handle, adapter, saved, cmd, workflows, events)
	}
}

// finishSubmit attaches only a current worker handle and disposes of a detached one before reuse.
func (a *actor) finishSubmit(ctx context.Context, result workerResult) {
	a.handle = result.handle
	if a.cancelSubmit != nil {
		a.cancelSubmit()
		a.cancelSubmit = nil
	}
	if result.epoch != a.epoch || a.release != nil {
		return
	}
	if result.err == nil && a.handle != nil {
		if attachable, ok := a.handle.(AttachableHandle); ok {
			a.manager.setAttachHint(a.view.ID, attachable.AttachHint())
		}
	}
	if a.startReply == nil {
		return
	}
	if result.err != nil {
		_, exited := errors.AsType[SubmissionExitError](result.err)
		if !exited && a.stopCanceled &&
			(errors.Is(result.err, context.Canceled) || errors.Is(result.err, ErrStaleHandle)) {
			failure := a.submissionFailure(result.err)
			if a.view.Status == state.Starting {
				a.replyStart(failure)
			} else {
				_ = a.recordSubmissionFailure(ctx, failure, "")
			}
			return
		}
		a.failJob(ctx, result.err)
	}
}

// fenceHandle rejects further events from this handle without closing its pipes.
func (a *actor) fenceHandle() { a.epoch = a.manager.epochs.Add(1) }

// detach invalidates the epoch and cancels outstanding protocol work.
func (a *actor) detach() {
	a.fenceHandle()
	a.manager.setAttachHint(a.view.ID, state.AttachHint{})
	if a.cancelSubmit != nil {
		a.cancelSubmit()
	}
	if a.cancelHandle != nil {
		a.cancelHandle()
		a.cancelHandle = nil
	}
	if a.release == nil {
		a.release = &releaseRequest{
			reason:     releaseFailure,
			reply:      nil,
			loss:       nil,
			writeFault: nil,
		}
	}
}

// beginShutdown cancels unacknowledged I/O and closes rather than submitting new prompts.
func (a *actor) beginShutdown() {
	if a.release != nil {
		return
	}
	a.release = &releaseRequest{
		reason:     releaseShutdown,
		reply:      nil,
		loss:       nil,
		writeFault: nil,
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
