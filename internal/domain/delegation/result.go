package delegation

import (
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// CurrentWithFault applies a matching fault to the current projection, not
// the turn retained in the fault snapshot. Wait keeps settled results.
// Callers choose whether to expose the diagnostic separately.
func (v View) CurrentWithFault(snapshot mo.Option[View], includeSettled bool) (View, bool) {
	current := v.Current()
	fault, ok := snapshot.Get()
	if !ok || fault.Version != v.Version {
		return current, false
	}
	if !includeSettled {
		// A committed stop on the candidate wins. Otherwise a matching write
		// fault ends the send without replacing the last accepted result.
		if current.Outcome.IsSome() {
			return current, false
		}
		if v.Outcome.IsSome() {
			return v, false
		}
	}
	current.Status = fault.Status
	if current.Outcome.IsNone() {
		current.Outcome = mo.Some(execution.Failed)
		// Recovery settles queued steering on the candidate and a refused steer on the running prompt.
		if v.Attempt == execution.Queued || current.ResultAttempt.IsNone() {
			current.ResultAttempt = mo.Some(v.Version.AttemptID)
			current.Delivered = v.CandidateDelivered
		}
	}
	return current, true
}

// Current shadows an earlier answer during a follow-up, without changing its stored turn.
func (v View) Current() View {
	switch {
	case v.CandidateStop.IsSome():
		v.ResultAttempt = mo.Some(v.Version.AttemptID)
		v.Delivered = v.CandidateDelivered
		v.StoppedBy = v.CandidateStop
		v.Outcome = mo.Some(execution.Stopped)
		v.Response = mo.None[string]()
		v.Failure = mo.None[execution.FailureError]()
	case v.Version.AttemptID > 1 && v.Attempt.Pending() && v.Outcome.IsSome():
		v.ResultAttempt = mo.None[int64]()
		v.Delivered = false
		v.Status = execution.Starting
		v.Outcome = mo.None[execution.Outcome]()
		v.Response = mo.None[string]()
		v.Failure = mo.None[execution.FailureError]()
		v.StoppedBy = mo.None[string]()
	}
	return v
}

// InactiveForWait reports that the visible outcome was already delivered.
func (v View) InactiveForWait() bool { return v.Outcome.IsSome() && v.Delivered }

// DeliverableForWait reports that the visible outcome can still be delivered.
func (v View) DeliverableForWait() bool { return v.Outcome.IsSome() && !v.Delivered }

// WaitResponse returns an answer only for a completed prompt, including a recorded empty answer.
func (v View) WaitResponse() mo.Option[string] {
	if v.Outcome.OrEmpty() != execution.Completed {
		return mo.None[string]()
	}
	return v.Response
}
