// Package session projects committed session views for monitoring.
package session

import (
	"github.com/samber/mo"

	state "github.com/n-r-w/subfleet/internal/domain/session"
)

// OverlayWriteFault preserves committed results and reports a match even without diagnostics.
func OverlayWriteFault(
	view state.View, faults map[string]state.View,
) (state.View, mo.Option[state.FailureError], bool) {
	fault, found := faults[view.ID]
	if !found || fault.Revision != view.Revision {
		return view, mo.None[state.FailureError](), false
	}

	view.Status = fault.Status
	if view.Outcome.IsNone() {
		view.Outcome = fault.Outcome
	}
	return view, fault.Failure, true
}
