package execution

import (
	"context"
	"errors"
	"log/slog"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// InspectBranch reads current authoritative membership for Fleet.
func (s *Service) InspectBranch(ctx context.Context, target branch.Target) (branch.Scope, error) {
	return s.managed.services.Stops.InspectBranch(ctx, target)
}

// Fence commits confirmed exclusions before starting cancellation.
func (s *Service) Fence(ctx context.Context, i chat.Intent, reviewed branch.Scope) (chat.Receipt, branch.Scope, error) {
	if err := s.enterChat(); err != nil {
		return chat.Receipt{}, branch.Scope{}, err
	}
	defer s.actors.Done()
	m := &s.managed
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.beforeCommand(ctx, i.Target); err != nil {
		return chat.Receipt{}, branch.Scope{}, err
	}
	receipt, current, err := m.services.Stops.Fence(ctx, i, reviewed)
	if err == nil {
		s.managedNotify(i.Target)
	}
	return receipt, current, err
}

// Outstanding identifies unfinished cancellations on daemon startup.
func (s *Service) Outstanding(ctx context.Context) ([]branch.Node, error) {
	return s.managed.services.Stops.Outstanding(ctx)
}

// InterruptMember joins daemon shutdown independently of the caller or any sibling.
func (s *Service) InterruptMember(ctx context.Context, n branch.Node) {
	if s.enterChat() != nil {
		return
	}
	go func() {
		defer s.actors.Done()
		r, _ := s.dispatchStopMember(ctx, n, stopCommand)
		if e := s.managed.services.Stops.FinishMember(ctx, n, r); e != nil {
			slog.ErrorContext(ctx, "persist stop disposition", "target", n.ID, "error", e)
			return
		}
		s.managedNotify(n.ID)
	}()
}

// dispatchStopMember synchronously interrupts one member and records its disposition.
func (s *Service) dispatchStopMember(ctx context.Context, n branch.Node, kind commandKind) (branch.Result, error) {
	var result branch.Result
	var err error
	forceClose := kind == lifecycleStopCommand
	switch {
	case n.Owner == "":
		err = s.stopManaged(ctx, n, &result, forceClose)
	case n.Preparing:
		s.cancelPreparation(n.ID)
		result.Disposition = branch.Stopped
		result.StoppedBy = mo.Some(branch.User)
	default:
		err = s.stopDelegated(ctx, n, &result, kind)
		if forceClose && err == nil && result.Retained {
			err = errors.New("delegated session retained its runtime")
		}
	}
	if err != nil {
		result.Disposition = branch.Failed
		result.Diagnostic = mo.Some(err.Error())
	}
	return result, err
}

// cancelPreparation aborts an in-flight pre-launch reservation and waits for cleanup.
func (s *Service) cancelPreparation(id string) {
	s.mu.Lock()
	var done <-chan struct{}
	for p := range s.inFlight {
		if p.id == id {
			p.cancel()
			done = p.done
			break
		}
	}
	s.mu.Unlock()
	if done != nil {
		<-done
	}
}

// stopDelegated routes a user-attributed stop to a delegated session and reads its final state.
func (s *Service) stopDelegated(ctx context.Context, n branch.Node, r *branch.Result, kind commandKind) error {
	cmd := newCommand(kind, "")
	cmd.stoppedBy = branch.User
	_, err := s.control(ctx, n.Owner, n.Local, cmd)
	views, readErr := s.views.ReadSessions(ctx, n.Owner, n.Local)
	if readErr != nil || len(views) == 0 {
		// A missing disposition is not evidence that the resource was released.
		r.Retained = true
		return errors.Join(err, readErr, errors.New("cannot verify stopped session"))
	}
	view := views[0].Current()
	r.Retained = view.HasRuntime
	r.StoppedBy = view.StoppedBy
	r.Disposition = string(view.Outcome.OrEmpty())
	return err
}

// stopManaged signals a live managed chat actor to stop and settles any unfinished durable work.
func (s *Service) stopManaged(ctx context.Context, n branch.Node, r *branch.Result, forceClose bool) error {
	m := &s.managed
	m.mu.Lock()
	a, failedClose := m.handles[n.ID], m.closeFailure[n.ID]
	m.mu.Unlock()
	if failedClose != nil {
		r.Retained = true
		return failedClose
	}
	var cause, unsettled error
	if a != nil && a.epoch == n.Epoch {
		cause = signalStop(a, forceClose)
		unsettled = cause
		if forceClose {
			// A reported interrupt error does not imply the closed handle was retained.
			m.mu.Lock()
			unsettled = joinDistinct(m.closeFailure[n.ID], a.fault)
			m.mu.Unlock()
		}
	}
	r.Disposition = branch.Stopped
	_, _, err := m.services.Store.ChangeChat(
		ctx,
		n.ID,
		mo.None[chat.Intent](),
		func(record ManagedRecord) (ManagedChange, error) {
			return settleManagedStop(record, n, r, forceClose, unsettled)
		},
	)
	if err != nil {
		r.Retained = true
	}
	if stopErr := joinDistinct(err, cause); stopErr != nil {
		return stopErr
	}
	if n.Action != "" {
		if readErr := s.actionDisposition(ctx, n.Action, r); readErr != nil {
			return readErr
		}
	}
	if r.Disposition == branch.Stopped {
		r.StoppedBy = mo.Some(branch.User)
	}
	return nil
}

// settleManagedStop closes durable state only for the admitted generation, including actorless stops.
func settleManagedStop(
	record ManagedRecord,
	n branch.Node,
	r *branch.Result,
	forceClose bool,
	cause error,
) (ManagedChange, error) {
	state := record.State
	if state.Epoch != n.Epoch || state.Version.AttemptID != n.Attempt {
		return ManagedChange{}, ErrStaleHandle
	}
	if forceClose && cause != nil {
		r.Retained = true
		return ManagedChange{}, cause
	}
	// A failed actor may have retired before the operator requested Stop.
	// Settle its durable admission too; otherwise restart could replay unsent work.
	if state.HasWork() {
		if cause != nil {
			r.Retained = true
			return ManagedChange{}, cause
		}
		return stopChat(record, nil, mo.None[string]()), nil
	}
	if forceClose && state.Status == chat.Ready {
		return releaseChat(record), nil
	}
	// A content-free open preserves the previous instruction's outcome.
	if !n.Preparing {
		r.Disposition = string(state.Outcome.OrElse(execution.Stopped))
	}
	return ManagedChange{}, nil
}

// A steer belongs to its turn. A standalone command has its own receipt;
// stopping its handle leaves unconfirmed delivery uncertain on that receipt.
func (s *Service) actionDisposition(ctx context.Context, id string, r *branch.Result) error {
	_, action, err := s.views.ReadReceipt(ctx, id)
	if err != nil || action.Kind != chat.Native {
		return err
	}
	r.Disposition = branch.Stopped
	if action.Disposition == chat.Done || action.Disposition == chat.Failed {
		r.Disposition = action.Disposition
		r.Diagnostic = mo.EmptyableToOption(action.Diagnostic)
	}
	return nil
}

// signalStop sends a stop request to a chat actor and waits for its reply or exit.
func signalStop(a *chatActor, forceClose bool) error {
	reply := make(chan error, 1)
	select {
	case a.stop <- (stopRequest{
		reply:      reply,
		forceClose: forceClose,
	}):
		if forceClose {
			<-a.done
			return errors.Join(a.stopErr, a.fault)
		}
		select {
		case err := <-reply:
			return err
		case <-a.done:
			return errors.Join(a.stopErr, a.fault)
		}
	case <-a.done:
		return errors.Join(a.stopErr, a.fault)
	}
}

// interrupt keeps the event pump available while native cancellation drains.
// It returns true when a healthy retainable handle stays alive for follow-up turns.
func (a *chatActor) interrupt(ctx context.Context, request stopRequest) bool {
	// Stop may win the pump select even though the command already replied.
	// Settle that reply normally, but never wait for an outstanding command.
	if a.record.State.Active.OrEmpty().Kind == chat.Native {
		select {
		case job := <-a.jobs:
			a.finishJob(ctx, job)
			if a.fault != nil {
				return false
			}
		default:
		}
	}
	canRetain := !request.forceClose && a.canRetainAfterStop()
	if a.cancelWork != nil {
		a.cancelWork()
		a.cancelWork = nil
	}
	if err := a.apply(ctx, observeChat); err != nil {
		return false
	}
	if a.handle != nil && a.record.State.InFlight() && a.record.State.Delivery != execution.Preparing {
		a.stopErr = a.drain(ctx)
	}
	if canRetain && a.retainAfterStop(ctx, request.reply) {
		return true
	}
	if request.forceClose {
		return false
	}
	if a.fault == nil {
		_ = a.apply(
			ctx,
			func(r ManagedRecord) (ManagedChange, error) { return stopChat(r, a.stopErr, mo.None[string]()), nil },
		)
	}
	return false
}

// release retires the bridge and driver. Lifecycle release distinguishes a failed close from a failed drain.
func (a *chatActor) release(ctx context.Context) {
	a.proof.Retire()
	if a.cancelWork != nil {
		a.cancelWork()
	}
	if a.busy {
		if last := <-a.jobs; last.handle != nil {
			a.handle = last.handle
		}
	}
	var closeErr error
	if a.handle != nil {
		closeErr = a.handle.Close()
	}
	if closeErr != nil {
		a.stopErr = errors.Join(a.stopErr, closeErr)
		slog.ErrorContext(ctx, "close managed handle", "task", a.id, "error", closeErr)
		if a.forceClosing {
			// Keep the failed generation fenced after retirement; Close may not be retryable.
			m := &a.manager.managed
			m.mu.Lock()
			m.closeFailure[a.id] = closeErr
			m.mu.Unlock()
		}
		if a.fault == nil {
			if err := a.apply(ctx, func(r ManagedRecord) (ManagedChange, error) {
				return failChat(r, closeErr), nil
			}); err == nil && a.forceClosing {
				// Project the close fence on the settled revision, without blocking ordinary launch failures.
				v := a.record.State
				v.Blocked = true
				a.manager.managed.services.Signals.PublishChatFault(v)
			}
		}
		return
	}
	if a.forceClosing && a.fault == nil {
		err := a.apply(ctx, func(r ManagedRecord) (ManagedChange, error) {
			return stopChat(r, a.stopErr, mo.None[string]()), nil
		})
		a.stopErr = joinDistinct(a.stopErr, err)
	}
}

// canRetainAfterStop reports whether the active handle may stay open after interrupting a live turn.
func (a *chatActor) canRetainAfterStop() bool {
	retainer, ok := a.handle.(ManagedRetainable)
	return ok && retainer.RetainAfterStop() &&
		a.record.State.InFlight() &&
		a.record.State.Delivery != execution.Preparing &&
		a.record.NativeID != ""
}

// retainAfterStop settles the interrupted turn without closing the healthy handle.
func (a *chatActor) retainAfterStop(ctx context.Context, reply chan error) bool {
	if a.stopErr != nil || a.fault != nil || a.record.State.Status == chat.Failed {
		return false
	}
	if a.busy {
		if last := <-a.jobs; last.handle != nil {
			a.handle = last.handle
		}
		a.busy = false
	}
	err := a.apply(ctx, stopChatRetained)
	if err == nil && a.fault == nil {
		reply <- nil
		return true
	}
	a.stopErr = errors.Join(a.stopErr, err)
	return false
}

// stopChatRetained settles an interrupted turn as stopped while keeping the live handle ready.
func stopChatRetained(r ManagedRecord) (ManagedChange, error) {
	if !r.State.HasWork() {
		return ManagedChange{}, nil
	}
	input := r.resolveTerminalInput()
	c := change(r)
	v := &c.Record.State
	v.Status = chat.Ready
	v.Blocked = false
	abandonAction(&c)
	c.Revoke = false
	if input {
		c.holdQueue()
		if v.Delivery != execution.Acknowledged {
			v.Delivery = execution.Canceled
		}
		v.Outcome = mo.Some(execution.Stopped)
		c.Event = execution.TurnFinished
		c.Item.AttemptID = v.Version.AttemptID
		c.FinishInput = branch.Stopped
	}
	return c, nil
}

// drain runs native interruption while keeping the event stream serviced until completion.
func (a *chatActor) drain(ctx context.Context) error {
	limit, cancel := context.WithTimeout(ctx, releaseTimeout)
	defer cancel()
	result := make(chan workerResult, 1)
	go func() {
		var job workerResult
		job.drained, job.err = a.handle.Interrupt(limit)
		result <- job
	}()
	for {
		select {
		case <-a.deltas.deadline:
			_ = a.flush(ctx)
		case event := <-a.events:
			a.respond(ctx, event)
		case job := <-result:
			for i := range job.drained {
				if err := a.observe(ctx, job.drained[i]); err != nil && !errors.Is(err, ErrStaleHandle) {
					return errors.Join(job.err, err)
				}
			}
			return errors.Join(job.err, a.flush(ctx))
		}
	}
}

// stopChat applies only to unfinished work. A terminal observation in the drain
// keeps its original outcome, and an unsubmitted queue claim goes back first.
func stopChat(r ManagedRecord, cause error, interruptedAnswerID mo.Option[string]) ManagedChange {
	if !r.State.HasWork() {
		return releaseChat(r)
	}
	if cause != nil {
		return failChat(r, cause)
	}
	input := r.resolveTerminalInput()
	c := releaseChat(r)
	v := &c.Record.State
	if r.State.Status == chat.Starting {
		c.FinishOpen = branch.Stopped
	}
	if input {
		c.holdQueue()
		if v.Delivery != execution.Acknowledged {
			v.Delivery = execution.Canceled
		}
		v.Outcome = mo.Some(execution.Stopped)
		c.Event = execution.TurnFinished
		c.Item.AttemptID = v.Version.AttemptID
		c.Item.InterruptedAnswerID = interruptedAnswerID
		c.FinishInput = branch.Stopped
	}
	return c
}
