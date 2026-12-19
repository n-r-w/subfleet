package execution

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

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
		if r.State.Stopping && !e.drainable() {
			return ManagedChange{}, ErrStaleHandle
		}
		if e.Kind == CapabilitiesChanged {
			return a.replaceCapabilities(r, e.Capabilities)
		}
		if e.handleEvent() {
			return handleEvent(r, e)
		}
		if !r.State.InFlight() || e.AttemptID != r.State.Version.AttemptID {
			return ManagedChange{}, ErrStaleHandle
		}
		return inputEvent(r, e)
	})
	if err != nil {
		return err
	}
	if e.Kind == TurnSettled && a.record.State.Delivery == execution.Preparing {
		a.wake()
	}
	if e.Kind == RetryInput {
		return errRetryDenied
	}
	return nil
}

func (e DriverEvent) handleEvent() bool {
	return e.Kind == ProcessExit || e.Kind == ObservationLost || e.Kind == BackendSessionBound ||
		e.Kind == PrepareEffect || e.Kind == LaunchBound
}

// drainable permits observations but not a fresh effect after Stop.
func (e DriverEvent) drainable() bool {
	return e.Kind == TurnSettled || e.Kind == Output || e.Kind == TurnAccepted || e.Kind == SteeringDelivered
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
	if e.Kind == InputSent || e.Kind == GuidedInputSent {
		return inputBarrier(r, e.BackendID)
	}
	if r.State.Delivery != execution.Dispatching && r.State.Delivery != execution.Acknowledged {
		return ManagedChange{}, ErrStaleHandle
	}
	switch e.Kind {
	case CapabilitiesChanged,
		PrepareEffect,
		LaunchBound,
		BackendSessionBound,
		ProcessExit,
		ObservationLost,
		InputSent,
		GuidedInputSent,
		RuntimeBound,
		CheckpointSaved,
		StopInterruptIntent,
		InterruptIntent,
		SteeringQueued,
		TurnConflict,
		OverlappingStart:
		return ManagedChange{}, ErrStaleHandle
	case SteeringDelivered:
		return delivered(r, e.ItemID)
	case RetryInput:
		return evidenceChat(r)
	case DispatchEffect, TurnEffect:
		return checkEffect(r, e)
	case SubmissionRejected:
		cause := e.Cause
		if cause == nil {
			cause = errors.New("submission refused")
		}
		failure := RefusalError{Cause: cause}
		return failChat(r, failure, false).retainHandle(failure), nil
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
	c.Item.ToolID, c.Item.ToolSubject = p.ToolID, p.Subject
	c.Item.ToolArgs, c.Item.ToolFailed = p.Args, p.Failed
	c.Item.Delta = e.Delta
	return c, nil
}

func settlementChange(r ManagedRecord, e DriverEvent) (ManagedChange, error) {
	id := r.State.Version.AttemptID
	result, ok := e.Result.Get()
	if !ok {
		return ManagedChange{}, ErrStaleHandle
	}
	if result.Stopped && r.State.Stopping {
		return stopChat(r, nil), nil
	}
	if result.Failure != nil || result.Stopped {
		cause := errors.Join(result.Failure, e.Cause)
		if cause == nil {
			cause = errors.New("assistant stopped unexpectedly")
		}
		c := failChat(r, cause, result.NonResumable)
		if !result.NonResumable && c.Record.State.Delivery == execution.Acknowledged {
			c = c.retainHandle(cause)
		}
		return c, nil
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
	if r.State.Active.IsSome() {
		c.Record.State.Active = mo.None[chat.Action]()
		c.ActionResult = chat.Failed
		c.ActionError = "turn ended before delivery"
	}
	next := c.Record
	if msg, claimed := next.State.Claim(false); claimed && !r.State.Stopping {
		c.Following = mo.Some(begin(next, msg, true))
	}
	return c, nil
}

// acknowledge promotes the input target in the same commit as delivery,
// including when the only evidence at recovery is a committed tool effect.
func (r *ManagedRecord) acknowledge() {
	r.State.Delivery = execution.Acknowledged
	r.State.Controls.UsedRevision = r.Selection.Revision
	r.NativeID = r.ProvisionalID.OrElse(r.NativeID)
	r.ProvisionalID = mo.None[string]()
}

func acceptedChat(r ManagedRecord) ManagedChange {
	c := change(r)
	c.Record.acknowledge()
	return c
}

// Instruction identifies the same reserved item at dispatch and on the first promotion.
func (r ManagedRecord) Instruction() chat.Item {
	return chat.Item{
		AttemptID:   r.State.Version.AttemptID,
		ID:          instructionItem,
		ToolID:      "",
		ToolSubject: "",
		ToolArgs:    nil,
		ToolFailed:  false,
		Images:      nil,
		MessageID:   0,
		Text:        "",
		CallID:      "",
		Tool:        "",
		TargetID:    "",
		Diagnostic:  "",
		Delivery:    "",
		Delta:       false,
	}
}

func evidenceChat(r ManagedRecord) (ManagedChange, error) {
	if r.State.Delivery == execution.Dispatching && r.Evidence {
		return acceptedChat(r), nil
	}
	return ManagedChange{}, nil
}

var errSelectionChanged = errors.New("requested settings do not match the confirmed session settings")

// retainHandle keeps a healthy handle available after resolving a failed turn or a rejected preflight.
func (c ManagedChange) retainHandle(cause error) ManagedChange {
	c.Revoke = false
	c.Record.State.Blocked = false
	c.Record.State.Status = chat.Ready
	c.Record.State.Diagnostic = cause.Error()
	c.Item.Diagnostic = cause.Error()
	return c
}

// resolveTerminalInput applies proof before either Stop or failure decides
// whether the conversation can be reopened. A launch alone is not an input.
func (r *ManagedRecord) resolveTerminalInput() bool {
	if !r.State.InFlight() && r.State.Delivery != execution.Preparing {
		return false
	}
	if r.State.Delivery == execution.Acknowledged || r.Evidence {
		r.acknowledge()
	}
	return true
}

func (c *ManagedChange) holdQueue() {
	r := &c.Record
	if r.Queued && r.State.Delivery == execution.Preparing {
		c.Pending = mo.Some(r.Message)
	}
	c.Pending = r.State.Hold(c.Pending)
}

func failChat(r ManagedRecord, cause error, blocked bool) ManagedChange {
	input := r.resolveTerminalInput()
	c := change(r)
	v := &c.Record.State
	c.Revoke = true
	abandonAction(&c)
	c.holdQueue()
	v.Blocked = blocked || r.missingContinuation()
	v.Diagnostic = cause.Error()
	v.Status = chat.Failed
	if r.State.Status == chat.Starting {
		c.FinishOpen = chat.Failed
	}
	c.Event = execution.ObservationLost
	if input {
		if v.Delivery != execution.Acknowledged {
			_, refused := errors.AsType[RefusalError](cause)
			_, unsent := errors.AsType[InputNotSentError](cause)
			if v.Delivery == execution.Preparing || refused || unsent {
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
	if v.Blocked {
		v.Diagnostic = fmt.Sprintf("%s: %s", cause, noContinuation)
	}
	c.Item.Diagnostic = v.Diagnostic
	return c
}

func (a *chatActor) available(caps chat.Capabilities) chat.Capabilities {
	if _, ok := a.handle.(ManagedSteerer); !ok {
		caps.Steer = false
	}
	if _, ok := a.handle.(ManagedCommander); !ok {
		caps.Commands = nil
	}
	if _, ok := a.handle.(ManagedSelector); !ok {
		caps.Models = nil
	}
	return caps
}

func (a *chatActor) replaceCapabilities(r ManagedRecord, caps chat.Capabilities) (ManagedChange, error) {
	if caps.Revision <= 0 || a.discovered && caps.Revision <= r.State.Controls.Capabilities.Revision {
		return ManagedChange{}, nil
	}
	a.discovered = true
	caps.Commands = slices.DeleteFunc(
		slices.Clone(caps.Commands),
		func(cmd chat.Command) bool { return chat.Reserved(cmd.Name) },
	)
	c := change(r)
	if r.State.Status != chat.Starting {
		caps = a.available(caps)
	}
	c.Record.State.Controls.Capabilities = caps
	return c, nil
}

func inputBarrier(r ManagedRecord, target mo.Option[string]) (ManagedChange, error) {
	c := change(r)
	if r.State.Delivery != execution.Preparing {
		return ManagedChange{}, ErrStaleHandle
	}
	caps := r.State.Controls.Capabilities
	if choice, ok := r.Selection.Choice.Get(); ok &&
		(!caps.Supports(choice) || !caps.Confirms(choice)) {
		return ManagedChange{}, errSelectionChanged
	}
	if err := caps.ImageBudget(caps.Effective.OrEmpty(), false).Check(r.Message.Images); err != nil {
		return ManagedChange{}, errors.Join(errSelectionChanged, err)
	}
	if r.NativeID == "" {
		c.Record.ProvisionalID = target
	} else if target.OrElse(r.NativeID) != r.NativeID {
		return ManagedChange{}, ErrStaleHandle
	}
	c.Event = execution.InputSent
	c.Item = r.Instruction()
	c.Record.State.Delivery = execution.Dispatching
	return c, nil
}

func delivered(r ManagedRecord, item string) (ManagedChange, error) {
	action, ok := r.State.Active.Get()
	if !ok || action.ID != item || action.Kind != chat.Steer {
		return ManagedChange{}, ErrStaleHandle
	}
	return finishAction(r, chat.Done, ""), nil
}

func checkEffect(r ManagedRecord, e DriverEvent) (ManagedChange, error) {
	if e.Kind == TurnEffect && e.ItemID != "" {
		a, ok := r.State.Active.Get()
		if !ok || a.ID != e.ItemID || a.CapabilityRevision != r.State.Controls.Capabilities.Revision {
			return ManagedChange{}, ErrStaleHandle
		}
	}
	return ManagedChange{}, nil
}
