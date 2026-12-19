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
	if err := m.handles[i.Target].beforeCommand(ctx); err != nil {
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
		var r branch.Result
		var err error
		switch {
		case n.Owner == "":
			err = s.stopManaged(ctx, n, &r)
		case n.Preparing:
			s.cancelPreparation(n.ID)
			r.Disposition = branch.Stopped
			r.StoppedBy = mo.Some(branch.User)
		default:
			err = s.stopDelegated(ctx, n, &r)
		}
		if err != nil {
			r.Disposition = branch.Failed
			r.Diagnostic = mo.Some(err.Error())
		}
		if e := s.managed.services.Stops.FinishMember(ctx, n, r); e != nil {
			slog.ErrorContext(ctx, "persist stop disposition", "target", n.ID, "error", e)
			return
		}
		s.managedNotify(n.ID)
	}()
}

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

func (s *Service) stopDelegated(ctx context.Context, n branch.Node, r *branch.Result) error {
	cmd := newCommand(stopCommand, "")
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

func (s *Service) stopManaged(ctx context.Context, n branch.Node, r *branch.Result) error {
	m := &s.managed
	m.mu.Lock()
	a := m.handles[n.ID]
	m.mu.Unlock()
	var cause error
	if a != nil && a.epoch == n.Epoch {
		select {
		case a.stop <- struct{}{}:
		case <-a.done:
		}
		<-a.done
		cause = errors.Join(a.stopErr, a.fault)
	}
	_, _, err := m.services.Store.ChangeChat(
		ctx,
		n.ID,
		mo.None[chat.Intent](),
		func(record ManagedRecord) (ManagedChange, error) {
			state := record.State
			if state.Epoch != n.Epoch || state.Version.AttemptID != n.Attempt {
				return ManagedChange{}, ErrStaleHandle
			}
			// A failed actor may have retired before the operator requested Stop.
			// Settle its durable admission too; otherwise restart could replay unsent work.
			if state.HasWork() {
				if cause != nil {
					r.Retained = true
					return ManagedChange{}, cause
				}
				r.Disposition = branch.Stopped
				r.StoppedBy = mo.Some(branch.User)
				return stopChat(record, nil), nil
			}
			// A content-free open preserves the previous instruction's outcome.
			r.Disposition = branch.Stopped
			if !n.Preparing {
				r.Disposition = string(state.Outcome.OrElse(execution.Stopped))
			}
			if r.Disposition == branch.Stopped {
				r.StoppedBy = mo.Some(branch.User)
			}
			return ManagedChange{}, nil
		},
	)
	if err != nil {
		r.Retained = true
	}
	return joinDistinct(err, cause)
}

// interrupt keeps the event pump available while native cancellation drains.
func (a *chatActor) interrupt(ctx context.Context) {
	if a.cancelWork != nil {
		a.cancelWork()
	}
	if err := a.apply(ctx, observeChat); err != nil {
		return
	}
	if a.handle != nil && a.record.State.InFlight() && a.record.State.Delivery != execution.Preparing {
		a.stopErr = a.drain(ctx)
	}
	_ = a.apply(ctx, func(r ManagedRecord) (ManagedChange, error) { return stopChat(r, a.stopErr), nil })
}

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
func stopChat(r ManagedRecord, cause error) ManagedChange {
	if !r.State.HasWork() {
		return releaseChat(r)
	}
	if cause != nil {
		return failChat(r, cause, false)
	}
	c := releaseChat(r)
	v := &c.Record.State
	if r.State.Status == chat.Starting {
		c.FinishOpen = branch.Stopped
	}
	if r.State.InFlight() || r.State.Delivery == execution.Preparing {
		if r.Queued && r.State.Delivery == execution.Preparing {
			c.Pending = mo.Some(r.Message)
		}
		c.Pending = v.Hold(c.Pending)
		if r.Evidence || r.State.Delivery == execution.Acknowledged {
			c.Record.acknowledge()
		} else {
			v.Delivery = execution.Canceled
		}
		v.Outcome = mo.Some(execution.Stopped)
		c.Event = execution.TurnFinished
		c.Item.AttemptID = v.Version.AttemptID
		c.FinishInput = branch.Stopped
	}
	return c
}
