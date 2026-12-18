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
type Target struct{ Task, Session string }

// ID identifies the selected node.
func (t Target) ID() string {
	if t.Session != "" {
		return t.Session
	}
	return t.Task
}

// Generation identifies the actual work, independently of output revisions.
type Generation struct {
	ID             string
	Epoch, Attempt int64
	Action         string
}

// Node is a lineage fact in a single consistent snapshot.
type Node struct {
	Generation
	Name, Parent, Owner, Local string
	Active, Preparing          bool
}

// Scope separates the interruption set from all identities excluded from admission.
type Scope struct {
	Target               Target
	Name                 string
	Members              []Node
	Excluded, Operations []string
	Stopping             bool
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
	ID, Name, Disposition string
	Attempt               int64
	StoppedBy, Diagnostic mo.Option[string]
	Retained              bool
}
