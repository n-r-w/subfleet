package delegation

import (
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// WithFault lets status show a matching write fault while wait preserves an already settled result.
func (v View) WithFault(fault View, includeSettled bool) View {
	if v.Revision == fault.Revision && (includeSettled || v.Outcome.IsNone()) {
		v.Status, v.Outcome, v.Failure = fault.Status, fault.Outcome, fault.Failure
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
