// Package session projects committed session views for monitoring.
package session

import (
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// OverlayWriteFault preserves committed results and reports a match even without diagnostics.
func OverlayWriteFault(
	view delegation.View, faults map[string]delegation.View,
) (delegation.View, mo.Option[execution.FailureError], bool) {
	fault, found := faults[view.ID]
	if !found || fault.Revision != view.Revision {
		return view, mo.None[execution.FailureError](), false
	}

	view.Status = fault.Status
	if view.Outcome.IsNone() {
		view.Outcome = fault.Outcome
	}
	return view, fault.Failure, true
}
