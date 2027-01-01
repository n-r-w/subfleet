package execution

import (
	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// LineageFact records a delegated generation or launch reservation before policy projection.
type LineageFact struct {
	// Node supplies identity, ancestry, name and reservation state, not activity.
	Node branch.Node
	// Status describes the current session.
	Status execution.Status
	// Phase records the candidate input disposition.
	Phase execution.Attempt
	// HasRuntime and HasRetainedStop distinguish resource and cleanup evidence.
	HasRuntime, HasRetainedStop bool
}

// BranchSnapshot pins all facts used to review a managed subtree.
type BranchSnapshot struct {
	// State is the current managed conversation.
	State chat.State
	// Generation identifies the root attempt and action.
	Generation branch.Generation
	// Name labels the managed root.
	Name string
	// Lineage contains descendants in parent-first order.
	Lineage []LineageFact
	// Operations exclude the selected target.
	Operations []branch.OperationStatus
	// GuardErr records the writer's lifecycle guard check for confirmation.
	GuardErr error
	// AlreadyStopping identifies drains in progress at admission.
	AlreadyStopping map[string]bool
}

// review projects interactive Stop membership without expanding idle resources.
func (s BranchSnapshot) review(target branch.Target) (branch.Scope, error) {
	var root branch.Node
	root.Generation, root.Name = s.Generation, s.Name
	root.Preparing, root.Active = s.State.StopPreparing(), s.State.HasStoppableWork()
	nodes := make([]branch.Node, 1, len(s.Lineage)+1)
	nodes[0] = root
	for i := range s.Lineage {
		fact := &s.Lineage[i]
		n := fact.Node
		n.Active = fact.Phase.HasActiveWork(fact.Status) ||
			execution.HasRetainedWork(fact.Status, fact.HasRuntime, fact.HasRetainedStop)
		nodes = append(nodes, n)
	}
	scope, err := branch.Review(target, nodes)
	if err != nil {
		return branch.Scope{}, err
	}
	branch.ApplyOperations(&scope, s.Operations)
	return scope, nil
}
