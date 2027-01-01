//go:build !integration

package lifecycle

import (
	"errors"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/branch"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/domain/projectgroup"
	"github.com/n-r-w/subfleet/internal/domain/workspace"
	"github.com/n-r-w/subfleet/internal/pkg/archivescope"
)

// managedRoot supplies one managed owner with an optional delegated generation.
func managedRoot(id string, active bool) RootSnapshot {
	var r RootSnapshot
	r.ID, r.Managed, r.Work.Generation.ID = id, true, id
	if active {
		var child branch.LineageFact
		child.Node.ID, child.Node.Parent, child.Status = id+"-child", id, execution.Running
		r.Work.Lineage = []branch.LineageFact{child}
	}
	return r
}

// TestOwnerStopPrecedence checks confirmation before owner conflict, even as the last child drains.
func TestOwnerStopPrecedence(t *testing.T) {
	t.Parallel()
	// Arrange a child-only stop.
	r := managedRoot("owner", true)
	r.Work.OwnerStopping = true
	snap := AdmissionSnapshot{
		Roots:           []RootSnapshot{r},
		ProjectGuardErr: nil,
	}
	var q AdmissionQuery

	// Act without stop consent.
	_, err := decideAdmission(q, snap)
	// Assert the delegated work requires confirmation first.
	var active ActiveWorkError
	require.ErrorAs(t, err, &active)
	require.Equal(t, 1, active.ActiveSubagents)

	// Act with consent.
	q.Stop = true
	_, err = decideAdmission(q, snap)
	// Assert the owner cannot take a second stop.
	require.ErrorIs(t, err, branch.ErrFenced)

	// Act after the child drains but before the owner's operation settles.
	snap.Roots[0].Work.Lineage = nil
	_, err = decideAdmission(q, snap)
	// Assert empty membership does not clear the conflict.
	require.ErrorIs(t, err, branch.ErrFenced)
}

// TestBatchGuardBeforeConfirmation checks a later archived guard outranks active work.
func TestBatchGuardBeforeConfirmation(t *testing.T) {
	t.Parallel()
	// Arrange an active owner followed by a guarded archived root.
	guarded := managedRoot("guarded", false)
	guarded.Archived, guarded.GuardErr = true, branch.ErrFenced
	snap := AdmissionSnapshot{
		Roots:           []RootSnapshot{managedRoot("active", true), guarded},
		ProjectGuardErr: nil,
	}
	// Act without confirmation.
	_, err := decideAdmission(AdmissionQuery{}, snap)
	// Assert the archived root still blocks admission.
	require.ErrorIs(t, err, branch.ErrFenced)
}

// TestGroupDeletionIntersection checks both leaving and entering projects during teardown.
func TestGroupDeletionIntersection(t *testing.T) {
	t.Parallel()
	// Arrange two matching roots and one outside the confirmed archive.
	var q AdmissionQuery
	q.Filter = FilterArchived
	q.Selection.Groups = projectgroup.Filter{
		GroupIDs:         []string{"team"},
		IncludeUngrouped: false,
	}
	q.Selection.ScopeFingerprint = mo.Some(archivescope.Fingerprint([]string{"leave", "stay"}))
	roots := []RootSnapshot{managedRoot("leave", false), managedRoot("stay", false), managedRoot("enter", false)}
	for i := range roots {
		roots[i].Archived = true
		roots[i].Groups = mo.Some([]string{"team"})
	}
	roots[2].Groups = mo.Some([]string{})
	// Act on metadata before loading execution evidence.
	included := q.IncludesCandidate(true, roots[0].Groups.OrEmpty())
	excluded := q.IncludesCandidate(true, roots[2].Groups.OrEmpty())
	// Assert only the selected group needs execution evidence.
	require.True(t, included)
	require.False(t, excluded)
	// Act on the confirmed archive scope.
	plan, err := decideAdmission(q, AdmissionSnapshot{
		Roots:           roots,
		ProjectGuardErr: nil,
	})
	require.NoError(t, err)
	require.Equal(t, []string{"leave", "stay"}, plan.Admission.IDs)

	// Act after a busy project leaves and another joins.
	roots[0].Groups, roots[2].Groups = roots[2].Groups, roots[0].Groups
	roots[0].Work.Lineage = managedRoot("leave", true).Work.Lineage
	_, err = decideAdmission(q, AdmissionSnapshot{
		Roots:           roots,
		ProjectGuardErr: nil,
	})
	require.ErrorIs(t, err, ErrArchiveScopeChanged)
	ids, err := decideFinalizeDelete(plan.Admission, true, FinalizeDeleteSnapshot{
		Roots:      roots[:2],
		ProjectIDs: nil,
	})
	// Assert only the surviving admitted root needs to drain.
	require.NoError(t, err)
	require.Equal(t, []string{"stay"}, ids)
}

// TestProjectDeletionConsent checks expansion before drain and empty registry removal.
func TestProjectDeletionConsent(t *testing.T) {
	t.Parallel()
	// Arrange a registered project with no history.
	var q AdmissionQuery
	q.Filter, q.Selection.Project, q.RequireEmpty = FilterAll, "project", true
	// Act on empty history.
	plan, err := decideAdmission(q, AdmissionSnapshot{})
	require.NoError(t, err)
	ids, err := decideFinalizeDelete(plan.Admission, false, FinalizeDeleteSnapshot{})
	// Assert removal is authorized without any task deletion.
	require.NoError(t, err)
	require.True(t, plan.Admission.DeleteProjectRecord)
	require.Equal(t, "project", plan.Admission.ProjectKey.OrEmpty())
	require.Empty(t, ids)

	// Arrange a separate admission with an undrained owner and newly visible history.
	a := plan.Admission
	a.IDs = []string{"busy"}
	snap := FinalizeDeleteSnapshot{
		Roots:      []RootSnapshot{managedRoot("busy", true)},
		ProjectIDs: []string{"busy", "new"},
	}
	// Act on expanded membership.
	_, err = decideFinalizeDelete(a, false, snap)
	// Assert expansion wins over the drain conflict.
	require.ErrorIs(t, err, workspace.ErrProjectMembershipChanged)
	// Act with the original membership.
	snap.ProjectIDs = snap.ProjectIDs[:1]
	_, err = decideFinalizeDelete(a, false, snap)
	// Assert drain is still required.
	require.ErrorIs(t, err, branch.ErrFenced)
}

// TestCleanAutoArchiveSkip distinguishes clean contention from rollback failure.
func TestCleanAutoArchiveSkip(t *testing.T) {
	t.Parallel()
	// Arrange both busy causes and a failed rollback.
	active := ActiveWorkError{
		RunningChats:           1,
		ActiveSubagents:        0,
		ExternalActiveSessions: 0,
	}
	joined := errors.Join(branch.ErrFenced, errors.New("rollback failed"))
	// Act on each transaction result.
	fencedSkip := isCleanAutoArchiveSkip(branch.ErrFenced)
	activeSkip := isCleanAutoArchiveSkip(active)
	joinedSkip := isCleanAutoArchiveSkip(joined)
	// Assert only clean rejections are skips.
	require.True(t, fencedSkip)
	require.True(t, activeSkip)
	require.False(t, joinedSkip)
}

// TestAutoArchiveRollback verifies the sweep receives both causes after failed rollback.
func TestAutoArchiveRollback(t *testing.T) {
	t.Parallel()
	// Arrange a fenced candidate whose transaction failed to roll back.
	store := NewMockStore(gomock.NewController(t))
	rollback := errors.New("rollback failed")
	store.EXPECT().AdmitAutoArchive(t.Context(), "task", int64(1), gomock.Any()).
		Return(Admission{}, errors.Join(branch.ErrFenced, rollback))
	// Act on the candidate.
	_, err := AdmitAutoArchive(t.Context(), store, "task", 1)
	// Assert neither cause is swallowed.
	require.ErrorIs(t, err, rollback)
	require.ErrorIs(t, err, branch.ErrFenced)
}
