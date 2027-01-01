package branch

import "github.com/n-r-w/subfleet/internal/domain/execution"

// OperationStatus describes an operation excluding the selected target.
type OperationStatus struct {
	// ID and Disposition identify the operation and its current progress.
	ID, Disposition string
}

// ApplyOperations attaches exclusions, including those retained after failure.
func ApplyOperations(scope *Scope, ops []OperationStatus) {
	scope.Operations = nil
	scope.Stopping = false
	for _, op := range ops {
		scope.Operations = append(scope.Operations, op.ID)
		scope.Stopping = scope.Stopping || op.Disposition == Stopping
	}
}

// FencePlan separates durable membership from newly required interrupts.
type FencePlan struct {
	// Excluded includes idle ancestors and descendants within the scope.
	Excluded []string
	// Persisted tracks every member, including shared drains.
	Persisted []Node
	// Dispatch lists only new drains.
	Dispatch []Node
	// HoldRootQueue prevents automatic follow-up on the managed root.
	HoldRootQueue bool
}

// PlanFence plans an already validated admission in lineage order.
func PlanFence(current Scope, alreadyStopping map[string]bool, holdRootQueue bool) FencePlan {
	plan := FencePlan{
		Excluded:      current.Excluded,
		Persisted:     current.Members,
		Dispatch:      nil,
		HoldRootQueue: holdRootQueue,
	}
	for _, n := range current.Members {
		if !alreadyStopping[n.ID] {
			plan.Dispatch = append(plan.Dispatch, n)
		}
	}
	return plan
}

// MemberStatus separates drain progress from resource ownership.
type MemberStatus struct {
	// Disposition records the original drain result.
	Disposition string
	// Retained remains true until verified cleanup.
	Retained bool
}

// ClassifyOperation waits for every drain before publishing a terminal result.
func ClassifyOperation(members []MemberStatus) (disposition string, settled bool) {
	disposition = Completed
	for _, m := range members {
		switch m.Disposition {
		case Stopping:
			return "", false
		case Failed:
			disposition = Failed
		}
	}
	return disposition, true
}

// CanReleaseExclusions requires both settlement and cleanup.
func CanReleaseExclusions(members []MemberStatus) bool {
	for _, m := range members {
		if m.Disposition == Stopping || m.Retained {
			return false
		}
	}
	return true
}

// CanClearStartupRetention requires evidence from a matching restored generation.
func CanClearStartupRetention(phase execution.Attempt, hasRuntime, hasOutcome, retainedCleared bool) bool {
	return retainedCleared || (!hasRuntime && hasOutcome && !phase.Pending())
}
