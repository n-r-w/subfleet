package lifecycle

import (
	"context"
	"fmt"
	"slices"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/pkg/archivescope"
)

// classifiedWork separates confirmation, teardown and fencing membership.
type classifiedWork struct {
	// counts excludes resources retained solely for cleanup.
	counts WorkCounts
	// members includes idle residents.
	members []branch.Node
	// needsRelease blocks commit while resources remain.
	needsRelease bool
	// scope pins active generations and their exclusions.
	scope branch.Scope
}

// classifyRootWork projects execution evidence consistently across lifecycle operations.
func classifyRootWork(r *RootSnapshot) (classifiedWork, error) {
	var w classifiedWork
	if r.Standalone {
		return w, nil
	}
	state := r.Work.ChatState
	var root branch.Node
	root.Generation, root.Name = r.Work.Generation, r.ID
	if r.Managed {
		root.Active, root.Preparing = state.HasWork(), state.StopPreparing()
		w.needsRelease = state.NeedsRelease()
		if root.Active {
			w.counts.RunningChats++
		}
		// Unlike interactive Stop, lifecycle teardown must also release idle
		// residents and saved runtimes before their history becomes unavailable.
		if !r.Archived || w.needsRelease {
			w.members = append(w.members, root)
		}
	}
	nodes := []branch.Node{root}
	for i := range r.Work.Lineage {
		fact := &r.Work.Lineage[i]
		n := fact.Node
		active := fact.HasActiveWork()
		if active {
			w.counts.ActiveSubagents++
		}
		n.Active = active || fact.HasRetainedWork() || fact.HasRuntime
		w.needsRelease = w.needsRelease || n.Active
		w.members = append(w.members, n)
		nodes = append(nodes, n)
	}
	if !r.Managed && w.counts.ActiveSubagents != 0 {
		w.counts.ExternalActiveSessions = 1
	}
	scope, err := branch.Review(branch.Target{
		Task:    r.ID,
		Session: "",
	}, nodes)
	w.scope = scope
	return w, err
}

// AdmitArchive guards active roots before teardown.
func AdmitArchive(ctx context.Context, store Store, selection Selection, stop bool) (Admission, error) {
	return admit(ctx, store, AdmissionQuery{
		Selection:    selection,
		Filter:       FilterActive,
		Stop:         stop,
		RequireEmpty: false,
	})
}

// AdmitDelete fixes the maximum deletion scope before teardown.
func AdmitDelete(
	ctx context.Context,
	store Store,
	selection Selection,
	archivedOnly, stop, requireEmpty bool,
) (Admission, error) {
	filter := FilterAll
	if archivedOnly {
		filter = FilterArchived
	}
	return admit(ctx, store, AdmissionQuery{
		Selection:    selection,
		Filter:       filter,
		Stop:         stop,
		RequireEmpty: requireEmpty,
	})
}

// admit binds the caller's consent to the writer snapshot.
func admit(ctx context.Context, store Store, q AdmissionQuery) (Admission, error) {
	return store.Admit(ctx, q, func(s AdmissionSnapshot) (AdmissionPlan, error) { return decideAdmission(q, s) })
}

// decideAdmission validates consent and guards before considering owner-wide conflicts.
func decideAdmission(q AdmissionQuery, s AdmissionSnapshot) (AdmissionPlan, error) {
	sel := q.Selection
	roots := s.Roots
	if q.Filter == FilterArchived && (sel.Groups.Active() || sel.ScopeFingerprint.IsSome()) {
		var ids []string
		for i := range roots {
			r := &roots[i]
			if q.IncludesCandidate(r.Archived, r.Groups.OrEmpty()) {
				ids = append(ids, r.ID)
			}
		}
		if expected, ok := sel.ScopeFingerprint.Get(); !ok || archivescope.Fingerprint(ids) != expected {
			return AdmissionPlan{}, ErrArchiveScopeChanged
		}
	}
	if q.DeletesProject() {
		if q.RequireEmpty && len(roots) > 0 {
			return AdmissionPlan{}, workspace.ErrProjectMembershipChanged
		}
		if s.ProjectGuardErr != nil {
			return AdmissionPlan{}, s.ProjectGuardErr
		}
	}
	return planRoots(q, roots)
}

// planRoots defers owner checks until every selected guard and confirmation has passed.
func planRoots(q AdmissionQuery, roots []RootSnapshot) (AdmissionPlan, error) {
	var plan AdmissionPlan
	a := &plan.Admission
	a.Groups = q.Selection.Groups
	if q.Selection.Project != "" && q.Filter != FilterActive {
		a.ProjectKey = mo.Some(q.Selection.Project)
	}
	a.DeleteProjectRecord = q.DeletesProject()
	var counts WorkCounts
	var managed []stopCandidate
	for i := range roots {
		r := &roots[i]
		// Archive-only deletion ignores guards outside its scope. Active archive
		// must detect competing operations even on already archived roots.
		candidate := q.IncludesCandidate(r.Archived, r.Groups.OrEmpty())
		if q.Filter == FilterArchived && !candidate {
			continue
		}
		if r.GuardErr != nil {
			return AdmissionPlan{}, r.GuardErr
		}
		if !candidate {
			continue
		}
		w, err := classifyRootWork(r)
		if err != nil {
			return AdmissionPlan{}, err
		}
		a.IDs = append(a.IDs, r.ID)
		a.Members = append(a.Members, w.members...)
		counts.add(w.counts)
		if r.Managed && !r.Archived && !r.Standalone {
			managed = append(managed, stopCandidate{
				root:  r,
				scope: w.scope,
			})
		}
	}
	if !q.Stop && (counts.RunningChats != 0 || counts.ActiveSubagents != 0) {
		return AdmissionPlan{}, ActiveWorkError(counts)
	}
	return fenceOwners(plan, managed)
}

// stopCandidate pairs an eligible managed owner with its reviewed scope.
type stopCandidate struct {
	// root supplies owner-wide conflicts and queue controls.
	root *RootSnapshot
	// scope pins the active generations, if any.
	scope branch.Scope
}

// fenceOwners rejects outstanding owner stops even when no active member remains.
func fenceOwners(plan AdmissionPlan, managed []stopCandidate) (AdmissionPlan, error) {
	for i := range managed {
		r := managed[i].root
		if r.Work.OwnerStopping {
			return AdmissionPlan{}, branch.ErrFenced
		}
		scope := managed[i].scope
		if len(scope.Members) == 0 {
			continue
		}
		next := r.Work.ChatState
		next.HoldForStop()
		plan.Fences = append(plan.Fences, LifecycleFence{
			ID:        r.ID,
			Plan:      branch.PlanFence(scope, nil, true),
			PrevState: r.Work.ChatState,
			NextState: next,
		})
	}
	return plan, nil
}

// ensureDrained rejects surviving runtime or active work at commit.
func ensureDrained(r *RootSnapshot) error {
	w, err := classifyRootWork(r)
	if err != nil {
		return err
	}
	if w.needsRelease {
		return fmt.Errorf("task %s still owns active or retained work: %w", r.ID, branch.ErrFenced)
	}
	return nil
}

// decideFinalizeArchive requires every still-active owner to have drained.
func decideFinalizeArchive(s FinalizeArchiveSnapshot) error {
	for i := range s.Roots {
		r := &s.Roots[i]
		if !r.Archived && !r.Standalone {
			if err := ensureDrained(r); err != nil {
				return err
			}
		}
	}
	return nil
}

// FinalizeArchive commits the batch after writer-side drain validation.
func FinalizeArchive(ctx context.Context, store Store, a Admission) ([]string, error) {
	return store.FinalizeArchive(ctx, a, decideFinalizeArchive)
}

// FinalizeDelete intersects consent with current writer facts.
func FinalizeDelete(ctx context.Context, store Store, a Admission, archivedOnly bool) (Deleted, error) {
	return store.FinalizeDelete(
		ctx,
		a,
		func(s FinalizeDeleteSnapshot) ([]string, error) { return decideFinalizeDelete(a, archivedOnly, s) },
	)
}

// decideFinalizeDelete rejects project expansion before checking the surviving subset.
func decideFinalizeDelete(a Admission, archivedOnly bool, s FinalizeDeleteSnapshot) ([]string, error) {
	if a.DeleteProjectRecord {
		for _, id := range s.ProjectIDs {
			if !slices.Contains(a.IDs, id) {
				return nil, workspace.ErrProjectMembershipChanged
			}
		}
	}
	ids := make([]string, 0, len(s.Roots))
	for i := range s.Roots {
		r := &s.Roots[i]
		if archivedOnly && !r.Archived {
			continue
		}
		if a.Groups.Active() && (r.Groups.IsNone() || !a.Groups.Matches(r.Groups.OrEmpty())) {
			continue
		}
		if err := ensureDrained(r); err != nil {
			return nil, err
		}
		ids = append(ids, r.ID)
	}
	return ids, nil
}
