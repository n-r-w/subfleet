//go:build !integration

package branch

import (
	"testing"

	"github.com/stretchr/testify/require"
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
