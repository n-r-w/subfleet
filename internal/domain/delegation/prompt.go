package delegation

import (
	"errors"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// View associates the conversation with its address and task in the owning registration.
type View struct {
	// State holds the conversation's execution lifecycle and latest turn outcome.
	execution.State
	// ResultAttempt owns the running prompt or visible result; Version fences the latest admission.
	ResultAttempt mo.Option[int64]

	// LocalID is the caller-local session identifier within the owning registration.
	LocalID string
	// Agent is the configured role name executed by this session.
	Agent string
	// Description is the short task label supplied when starting the session.
	Description string
}

// AcceptPrompt transfers observation to the acknowledged prompt, including delivered steering.
func (v View) AcceptPrompt(number int64) (View, int64, execution.EventKind) {
	event := execution.TurnAccepted
	if v.Status == execution.Running {
		event = execution.TurnSteered
	}
	number = v.NextPrompt(number)
	v.State = v.BeginTurn()
	return v, number, event
}

// QueueSteering reserves a candidate number without transferring the active result.
func (v View) QueueSteering(number int64) (int64, bool) {
	if v.Status != execution.Running {
		return 0, false
	}
	return v.NextPrompt(number), true
}

// CanDeliverSteering requires both a queued candidate and an active recipient.
func (v View) CanDeliverSteering() bool {
	return v.Attempt == execution.Queued && v.Status == execution.Running
}

const (
	// CodeSteeringUnconfirmed identifies a queued input with unverified delivery.
	CodeSteeringUnconfirmed = "steering_delivery_unconfirmed"
	// SteeringUnconfirmed explains why the candidate did not receive a result.
	SteeringUnconfirmed = "the backend queued the steering input but did not confirm delivery"
)

// UnconfirmedSteering settles a separate queued candidate, never attributing the prior answer to it.
func (v View) UnconfirmedSteering(cause error) (View, execution.EventKind) {
	if v.Status != execution.Error {
		v.Status = execution.Suspended
	}
	v.Response = mo.None[string]()
	if v.Outcome.OrEmpty() == execution.Stopped && cause == nil {
		v.Attempt = execution.Canceled
		v.Failure = mo.None[execution.FailureError]()
		return v, execution.TurnFinished
	}
	v.Attempt = execution.Uncertain
	v.Outcome = mo.Some(execution.Failed)
	v.Failure = mo.Some(execution.Dispatching.Failure(
		CodeSteeringUnconfirmed, errors.Join(errors.New(SteeringUnconfirmed), cause),
	))
	return v, execution.SteeringFailed
}

// RetainsHandle reports whether a failed follow-up leaves the current handle usable.
func (v View) RetainsHandle(failure execution.FailureError) bool {
	return failure.Code == execution.CodeRefused && v.Status != execution.Suspended
}
