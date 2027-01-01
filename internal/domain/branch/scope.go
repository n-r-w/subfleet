// Package branch determines reviewed, active work and its admission boundary.
package branch

import (
	"errors"
	"slices"

	"github.com/samber/mo"
)

// Stop operation, member dispositions and known requesters.
const (
	Stop      = "stop"
	Stopping  = "stopping"
	Stopped   = "stopped"
	Failed    = "failed"
	Completed = "completed"
	User      = "user"
	Parent    = "parent"
)

// Admission errors distinguish a changed review from an excluded branch.
var (
	ErrUnknown = errors.New("target does not belong to this managed task")
	ErrChanged = errors.New("stop scope changed; review the active work")
	ErrFenced  = errors.New("branch is stopping")
)

// Target uses global identities, never a caller-local session number.
type Target struct {
	// Task is the global ID of the managed root task.
	Task string
	// Session is the global ID of a child session, or empty when targeting the root task.
	Session string
}

// ID identifies the selected node.
func (t Target) ID() string {
	if t.Session != "" {
		return t.Session
	}
	return t.Task
}

// Generation identifies the actual work, independently of output revisions.
type Generation struct {
	// ID is the global session or task ID executing the work.
	ID string
	// Epoch is the handle generation number for the session.
	Epoch int64
	// Attempt is the conversation-local attempt number.
	Attempt int64
	// Action identifies the in-flight native action when applicable.
	Action string
}

// Node is a lineage fact in a single consistent snapshot.
type Node struct {
	// Generation identifies this node's active or last-known work generation.
	Generation
	// Name, Parent, Owner, and Local record the node's role, parent ID, owning task ID, and local session ID.
	Name, Parent, Owner, Local string
	// Active reports running work; Preparing reports a reserved session not yet ready to target.
	Active, Preparing bool
}

// OperationStatus describes an operation excluding the selected target.
type OperationStatus struct {
	// ID and Disposition identify the operation and its current progress.
	ID, Disposition string
}

// Scope separates the interruption set from all identities excluded from admission.
type Scope struct {
	// Target is the root or child node whose subtree is being stopped.
	Target Target
	// Name is the display or role name of Target.
	Name string
	// Members lists active nodes that must be interrupted.
	Members []Node
	// Excluded lists all node IDs in the subtree fenced from new admissions; Operations lists their active op IDs.
	Excluded, Operations []string
	// Stopping reports whether a stop fence is already active on this scope.
	Stopping bool
}

// ApplyOperations attaches exclusions, including those retained after failure.
func (s *Scope) ApplyOperations(ops []OperationStatus) {
	s.Operations = nil
	s.Stopping = false
	for _, op := range ops {
		s.Operations = append(s.Operations, op.ID)
		s.Stopping = s.Stopping || op.Disposition == Stopping
	}
}

// Review follows the actual parent chain even across idle sessions.
func Review(target Target, nodes []Node) (Scope, error) {
	scope := Scope{}
	scope.Target = target
	included := map[string]bool{}
	found := false
	// Nodes arrive in parent-first order from the managed root.
	for _, n := range nodes {
		if n.ID == target.ID() {
			if target.Session != "" && (n.ID == target.Task || n.Preparing) {
				return Scope{}, ErrUnknown
			}
			scope.Name = n.Name
			found = true
		} else if !included[n.Parent] {
			continue
		}
		included[n.ID] = true
		scope.Excluded = append(scope.Excluded, n.ID)
		if n.Active {
			scope.Members = append(scope.Members, n)
		}
	}
	if !found {
		return Scope{}, ErrUnknown
	}
	return scope, nil
}

// Descendants counts active work below the selected node.
func (s Scope) Descendants() int32 {
	var count int32
	for _, n := range s.Members {
		if n.ID != s.Target.ID() {
			count++
		}
	}
	return count
}

// Covers permits shrinkage only, not a replacement instruction on the same handle.
func (s Scope) Covers(current Scope) bool {
	if s.Target != current.Target {
		return false
	}
	for _, n := range current.Members {
		if !slices.ContainsFunc(s.Members, func(old Node) bool { return old.Generation == n.Generation }) {
			return false
		}
	}
	return true
}

// Result retains per-member progress independently of subsequent instructions.
type Result struct {
	// ID, Name, and Disposition record the member's global ID, name, and stop outcome.
	ID, Name, Disposition string
	// Attempt is the attempt number covered by this stop result.
	Attempt int64
	// StoppedBy identifies the requester; Diagnostic preserves any failure or stop detail.
	StoppedBy, Diagnostic mo.Option[string]
	// Retained reports whether the member handle remained reusable after stopping.
	Retained bool
}
