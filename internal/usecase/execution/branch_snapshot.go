package execution

import (
	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
)

// BranchSnapshot pins all facts used to review a managed subtree.
type BranchSnapshot struct {
	// State is the current managed conversation.
	State chat.State
	// Generation identifies the root attempt and action.
	Generation branch.Generation
	// Name labels the managed root.
	Name string
	// Lineage contains descendants in parent-first order.
	Lineage []branch.LineageFact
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
		n.Active = fact.HasActiveWork() || fact.HasRetainedWork()
		nodes = append(nodes, n)
	}
	scope, err := branch.Review(target, nodes)
	if err != nil {
		return branch.Scope{}, err
	}
	scope.ApplyOperations(s.Operations)
	return scope, nil
}
