package branch

import "github.com/n-r-w/subfleet/internal/domain/execution"

// LineageFact records a delegated generation or launch reservation before policy projection.
type LineageFact struct {
	// Node supplies identity, ancestry, name and reservation state, not activity.
	Node Node
	// Status describes the current session.
	Status execution.Status
	// Phase records the candidate input disposition.
	Phase execution.Attempt
	// HasRuntime and HasRetainedStop distinguish resource and cleanup evidence.
	HasRuntime, HasRetainedStop bool
}

// HasActiveWork reports delegated work that requires stop confirmation.
func (f LineageFact) HasActiveWork() bool { return f.Phase.HasActiveWork(f.Status) }

// HasRetainedWork reports resources still held after execution.
func (f LineageFact) HasRetainedWork() bool {
	return execution.HasRetainedWork(f.Status, f.HasRuntime, f.HasRetainedStop)
}
