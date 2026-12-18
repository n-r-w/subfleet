package execution

import (
	"cmp"
	"context"
	"errors"
	"fmt"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

var errRetryDenied = errors.New("managed input replay requires proof of non-execution")

const (
	instructionItem = "instruction"
	responseItem    = "response"
)

// event fences every write and observation by durable handle and attempt.
// A replay is never authorized on silence or an empty progress buffer.
func (a *chatActor) event(ctx context.Context, e DriverEvent) error {
	if a.epoch <= 0 || e.HandleEpoch != uint64(a.epoch) {
		return ErrStaleHandle
	}
	err := a.apply(ctx, func(r ManagedRecord) (ManagedChange, error) {
		if e.Kind == ProcessExit || e.Kind == ObservationLost || e.Kind == BackendSessionBound ||
			e.Kind == PrepareEffect || e.Kind == LaunchBound {
			return handleEvent(r, e)
		}
		if !r.State.InFlight() || e.AttemptID != r.State.Version.AttemptID {
			return ManagedChange{}, ErrStaleHandle
		}
		return inputEvent(r, e)
	})
	if err == nil && e.Kind == RetryInput {
		return errRetryDenied
	}
	return err
}

func handleEvent(r ManagedRecord, e DriverEvent) (ManagedChange, error) {
	c := change(r)
	switch {
	case e.Kind == ProcessExit || e.Kind == ObservationLost:
		cause := e.Cause
		if cause == nil {
			cause = errors.New(stdioLost)
		}
		return failChat(r, cause, false), nil
	case e.Kind == BackendSessionBound:
		id := e.BackendID.OrEmpty()
		if id == "" || r.NativeID != "" && id != r.NativeID {
			return ManagedChange{}, ErrStaleHandle
		}
		c.Event = execution.BackendBound
		c.Record.NativeID = id
	case r.State.Status != chat.Starting:
		return ManagedChange{}, ErrStaleHandle
	case e.Kind == PrepareEffect:
		return ManagedChange{}, nil
	default:
		c.Event = execution.LaunchBound
		c.Record.Prepared = e.Binding
	}
	return c, nil
}

func inputEvent(r ManagedRecord, e DriverEvent) (ManagedChange, error) {
	c := change(r)
	id := r.State.Version.AttemptID
	if e.Kind == InputSent || e.Kind == GuidedInputSent {
		if r.State.Delivery != execution.Preparing {
			return ManagedChange{}, ErrStaleHandle
		}
		c.Event = execution.InputSent
		c.Item.ID = instructionItem
		c.Item.AttemptID = id
		c.Record.State.Delivery = execution.Dispatching
		return c, nil
	}
	if r.State.Delivery != execution.Dispatching && r.State.Delivery != execution.Acknowledged {
		return ManagedChange{}, ErrStaleHandle
	}
	switch e.Kind {
	case PrepareEffect, LaunchBound, BackendSessionBound, ProcessExit, ObservationLost, InputSent, GuidedInputSent,
		RuntimeBound, CheckpointSaved, StopInterruptIntent, InterruptIntent, SteeringQueued, SteeringDelivered,
		TurnConflict, OverlappingStart:
		return ManagedChange{}, ErrStaleHandle
	case RetryInput:
		return evidenceChat(r)
	case DispatchEffect, TurnEffect:
		return ManagedChange{}, nil
	case SubmissionRejected:
		cause := e.Cause
		if cause == nil {
			cause = errors.New("submission refused")
		}
		return failChat(r, RefusalError{Cause: cause}, false), nil
	case TurnAccepted:
		if r.State.Delivery == execution.Acknowledged {
			return ManagedChange{}, nil
		}
		return acceptedChat(r), nil
	case Output:
		return outputChange(r, e)
	case TurnSettled:
		return settlementChange(r, e)
	}
	return ManagedChange{}, ErrStaleHandle
}

func outputChange(r ManagedRecord, e DriverEvent) (ManagedChange, error) {
	c := change(r)
	id := r.State.Version.AttemptID
	p, ok := e.Progress.Get()
	if !ok {
		return ManagedChange{}, ErrStaleHandle
	}
	if p.Kind != execution.Diagnostic {
		c = acceptedChat(r)
	}
	c.Event = execution.EventKind(p.Kind)
	c.Item.ID = e.ItemID
	if c.Item.ID == "" {
		c.Item.ID = string(p.Kind)
		if p.Kind == execution.Text {
			c.Item.ID = responseItem
		}
	}
	c.Item.AttemptID = id
	c.Item.Text = p.Text
	c.Item.Tool = p.Tool
	c.Item.Delta = e.Delta
	return c, nil
}

func settlementChange(r ManagedRecord, e DriverEvent) (ManagedChange, error) {
	id := r.State.Version.AttemptID
	result, ok := e.Result.Get()
	if !ok {
		return ManagedChange{}, ErrStaleHandle
	}
	if result.Failure != nil || result.Stopped {
		cause := errors.Join(result.Failure, e.Cause)
		if cause == nil {
			cause = errors.New("assistant stopped unexpectedly")
		}
		return failChat(r, cause, result.NonResumable), nil
	}
	c := acceptedChat(r)
	turn := execution.Reserve(r.State.ID).BeginTurn().Settle(result)
	c.Record.State.Status = chat.Ready
	c.Record.State.Outcome = turn.Outcome
	c.Event = execution.TurnFinished
	c.FinishInput = chat.Done
	c.Item.AttemptID = id
	c.Item.ID = cmp.Or(e.ItemID, responseItem)
	c.Item.Text = result.Response
	return c, nil
}

func acceptedChat(r ManagedRecord) ManagedChange {
	c := change(r)
	c.Record.State.Delivery = execution.Acknowledged
	c.Event = execution.TurnAccepted
	c.Item.AttemptID = r.State.Version.AttemptID
	c.Item.ID = instructionItem
	return c
}

func evidenceChat(r ManagedRecord) (ManagedChange, error) {
	if r.State.Delivery == execution.Dispatching && r.Evidence {
		return acceptedChat(r), nil
	}
	return ManagedChange{}, nil
}

func failChat(r ManagedRecord, cause error, blocked bool) ManagedChange {
	c := change(r)
	v := &c.Record.State
	c.Revoke = true
	v.Blocked = blocked
	v.Diagnostic = cause.Error()
	v.Status = chat.Failed
	if r.State.Status == chat.Starting {
		c.FinishOpen = chat.Failed
	}
	c.Event = execution.ObservationLost
	if r.State.InFlight() || r.State.Delivery == execution.Preparing {
		switch {
		case r.State.Delivery == execution.Acknowledged || r.Evidence:
			v.Delivery = execution.Acknowledged
		case r.State.Delivery == execution.Preparing:
			v.Delivery = execution.Refused
		default:
			_, refused := errors.AsType[RefusalError](cause)
			_, unsent := errors.AsType[InputNotSentError](cause)
			if refused || unsent {
				v.Delivery = execution.Refused
			} else {
				v.Delivery = execution.Uncertain
			}
		}
		v.Outcome = mo.Some(execution.Failed)
		c.FinishInput = chat.Failed
		c.Event = execution.TurnFinished
		c.Item.AttemptID = v.Version.AttemptID
	}
	if v.Blocked || r.NativeID == "" && r.State.Delivery != "" {
		v.Blocked = true
		v.Diagnostic = fmt.Sprintf("%s: %s", cause, noContinuation)
	}
	c.Item.Diagnostic = v.Diagnostic
	return c
}
