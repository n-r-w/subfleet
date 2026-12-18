package delegation

import (
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// WithFault lets status show a matching write fault while wait preserves an already settled result.
func (v View) WithFault(fault View, includeSettled bool) View {
	if v.Version == fault.Version && (includeSettled || v.Outcome.IsNone()) {
		v.Status, v.Outcome, v.Failure = fault.Status, fault.Outcome, fault.Failure
	}
	return v
}

// Current shadows an earlier answer during a follow-up, without changing its stored turn.
func (v View) Current() View {
	switch {
	case v.CandidateStop.IsSome():
		v.StoppedBy = v.CandidateStop
		v.Outcome = mo.Some(execution.Stopped)
		v.Response = mo.None[string]()
		v.Failure = mo.None[execution.FailureError]()
	case v.Version.AttemptID > 1 && v.Attempt.Pending() && v.Outcome.IsSome():
		v.Status = execution.Starting
		v.Outcome = mo.None[execution.Outcome]()
		v.Response = mo.None[string]()
		v.Failure = mo.None[execution.FailureError]()
		v.StoppedBy = mo.None[string]()
	}
	return v
}

// WaitResponse returns an answer only for a completed prompt, including a recorded empty answer.
func (v View) WaitResponse() mo.Option[string] {
	if v.Outcome.OrEmpty() != execution.Completed {
		return mo.None[string]()
	}
	return v.Response
}
