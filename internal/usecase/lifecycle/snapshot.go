package lifecycle

import (
	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/chat"
)

// RootWork captures execution facts before any lifecycle decision.
type RootWork struct {
	// ChatState holds managed queue and runtime state.
	ChatState chat.State
	// Generation identifies the root attempt.
	Generation branch.Generation
	// Lineage lists descendants in parent-first order.
	Lineage []branch.LineageFact
	// OwnerStopping includes stops targeting only descendants.
	OwnerStopping bool
}

// RootSnapshot describes a visible task on one transaction.
type RootSnapshot struct {
	// ID identifies the task guard.
	ID string
	// Managed distinguishes managed chats from external owners.
	Managed bool
	// Archived records current archive membership.
	Archived bool
	// Standalone identifies workflows without an execution owner.
	Standalone bool
	// Groups distinguishes missing navigation from an ungrouped project.
	Groups mo.Option[[]string]
	// GuardErr records any conflicting lifecycle guard.
	GuardErr error
	// Work describes non-standalone execution.
	Work RootWork
}

// Filter selects the archive states targeted by a mutation.
type Filter uint8

// Admission filters distinguish archive, empty archive and unrestricted deletion.
const (
	FilterActive Filter = iota
	FilterArchived
	FilterAll
)

// AdmissionQuery identifies the writer facts required by the request.
type AdmissionQuery struct {
	// Selection identifies the requested roots and consent scope.
	Selection Selection
	// Filter identifies the requested archive states.
	Filter Filter
	// Stop confirms interruption of active work.
	Stop bool
	// RequireEmpty restricts registry removal to empty history.
	RequireEmpty bool
}

// DeletesProject distinguishes registry removal from history-only mutations.
func (q AdmissionQuery) DeletesProject() bool {
	return q.Filter == FilterAll && q.Selection.Project != "" && q.Selection.Task == ""
}

// IncludesArchiveState identifies roots whose execution evidence is needed.
func (q AdmissionQuery) IncludesArchiveState(archived bool) bool {
	if archived {
		return q.Filter != FilterActive
	}
	return q.Filter != FilterArchived
}

// AdmissionSnapshot holds facts before guard installation.
type AdmissionSnapshot struct {
	// Roots follow stable selection order.
	Roots []RootSnapshot
	// ProjectGuardErr reports concurrent deletion or managed worktrees.
	ProjectGuardErr error
}

// AdmissionPlan couples teardown scope to the stops required before release.
type AdmissionPlan struct {
	// Admission identifies the guards and teardown members.
	Admission Admission
	// Fences contains one stop per affected managed owner.
	Fences []LifecycleFence
}

// LifecycleFence is an approved owner stop and queue transition.
type LifecycleFence struct { //nolint:revive // StopStore distinguishes LifecycleFence from branch.FencePlan.
	// ID identifies the managed owner even for child-only stops.
	ID string
	// Plan pins generations and exclusions.
	Plan branch.FencePlan
	// PrevState and NextState describe the queue hold.
	PrevState, NextState chat.State
}

// FinalizeArchiveSnapshot captures the admitted roots after teardown.
type FinalizeArchiveSnapshot struct {
	// Roots follow admission order.
	Roots []RootSnapshot
}

// FinalizeDeleteSnapshot captures current membership after teardown.
type FinalizeDeleteSnapshot struct {
	// Roots contains only originally admitted IDs in admission order.
	Roots []RootSnapshot
	// ProjectIDs includes newly visible history for registry deletion.
	ProjectIDs []string
	// ArchivedOnly restricts deletion to roots still archived.
	ArchivedOnly bool
}

// ProjectSummarySnapshot captures registration and history on one reader.
type ProjectSummarySnapshot struct {
	// Project holds registry metadata or the navigation fallback.
	Project Project
	// Registered reports registry presence.
	Registered bool
	// ManagedWorktreesCount counts retained managed worktrees.
	ManagedWorktreesCount int
	// ExternalWorktreesCount counts external worktrees.
	ExternalWorktreesCount int
	// Roots describes current history with work for active roots.
	Roots []RootSnapshot
}
