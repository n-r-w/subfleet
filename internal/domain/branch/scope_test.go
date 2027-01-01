//go:build !integration

package branch

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestScope covers an idle parent, nested work, shrinking confirmation and a replacement attempt.
func TestScope(t *testing.T) {
	t.Parallel()
	// Arrange two branches with active grandchildren under an idle lead.
	nodes := []Node{{}, {}, {}, {}, {}}
	for i, id := range []string{"root", "lead", "child", "grand", "other"} {
		nodes[i].ID = id
		nodes[i].Parent = []string{"", "root", "lead", "child", "root"}[i]
		nodes[i].Active = i >= 2
	}
	// Act on just the selected branch.
	scope, err := Review(Target{
		Task:    "root",
		Session: "lead",
	}, nodes)
	// Assert no ancestor or sibling can enter the cancellation set.
	require.NoError(t, err)
	require.Len(t, scope.Members, 2)
	require.EqualValues(t, 2, scope.Descendants())
	require.ElementsMatch(t, []string{"lead", "child", "grand"}, scope.Excluded)
	// Act with overlapping drains on a child.
	ApplyOperations(
		&scope,
		[]OperationStatus{{ID: "first", Disposition: Stopping}, {ID: "second", Disposition: Failed}},
	)
	plan := PlanFence(scope, map[string]bool{"grand": true}, false)
	// Assert the full receipt tracks both drains but only the new one is dispatched.
	require.True(t, scope.Stopping)
	require.Equal(t, []string{"first", "second"}, scope.Operations)
	require.Equal(t, scope.Excluded, plan.Excluded)
	require.Equal(t, scope.Members, plan.Persisted)
	require.Equal(t, scope.Members[:1], plan.Dispatch)
	require.False(t, plan.HoldRootQueue)
	// Act after natural settlement and then a new attempt.
	nodes[3].Active = false
	sub, err := Review(scope.Target, nodes)
	require.NoError(t, err)
	require.True(t, scope.Covers(sub))
	nodes[2].Attempt++
	newer, err := Review(scope.Target, nodes)
	require.NoError(t, err)
	require.False(t, scope.Covers(newer))
}

// TestDrainProgress distinguishes pending drains from failed cleanup.
func TestDrainProgress(t *testing.T) {
	t.Parallel()
	// Arrange an unfinished sibling after failure.
	members := []MemberStatus{{Disposition: Failed, Retained: true}, {Disposition: Stopping, Retained: false}}
	// Act and assert publication waits for the sibling.
	_, settled := ClassifyOperation(members)
	require.False(t, settled)
	require.False(t, CanReleaseExclusions(members[1:]))
	// Act and assert a terminal failure remains fenced until cleanup.
	members[1].Disposition = Stopped
	disposition, settled := ClassifyOperation(members)
	require.True(t, settled)
	require.Equal(t, Failed, disposition)
	require.False(t, CanReleaseExclusions(members))
	members[0].Retained = false
	require.True(t, CanReleaseExclusions(members))
	disposition, settled = ClassifyOperation(members[1:])
	require.True(t, settled)
	require.Equal(t, Completed, disposition)
}

// TestRestoredRetention requires positive cleanup evidence for each member kind.
func TestRestoredRetention(t *testing.T) {
	t.Parallel()
	require.True(t, CanClearStartupRetention("", false, false, true))
	require.False(t, CanClearStartupRetention("", false, false, false))
	require.False(t, CanClearStartupRetention(execution.Queued, false, true, false))
	require.False(t, CanClearStartupRetention(execution.Acknowledged, true, true, false))
	require.True(t, CanClearStartupRetention(execution.Acknowledged, false, true, false))
}
