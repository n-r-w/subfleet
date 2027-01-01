//go:build !integration

package gitworktree

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestRefRecords verifies fetch ownership independent of namespace and incomplete tracking data.
func TestRefRecords(t *testing.T) {
	t.Parallel()
	// Arrange one remote ref with two configured remotes with matching name prefixes.
	line := strings.Join([]string{
		"refs/remotes/team/upstream/feature", "oid", "", "", "1689999999", "", "", "", "",
	}, "\x00")
	specs := map[string][]string{
		"team":          {"+refs/heads/*:refs/remotes/team/unused/*"},
		"team/upstream": {"+refs/heads/*:refs/remotes/team/upstream/*"},
	}
	// Act on the Git output.
	var refs RefObservation
	_, err := readDetails(&refs, line, specs)
	require.NoError(t, err)
	require.Len(t, refs.Remote, 1)
	ref := refs.Remote[0]
	// Assert the remote owner is not confused with the shorter prefix.
	require.Equal(t, "refs/remotes/team/upstream/feature", ref.Ref)
	require.Equal(t, "team/upstream", ref.Remote.OrEmpty())
	require.Equal(t, "feature", ref.LocalBranch)

	// Arrange a known destination that has competing mappings or is explicitly excluded.
	const destination = "refs/remotes/shared/feature"
	const mapping = "+refs/heads/*:refs/remotes/shared/*"
	// Act and assert neither ambiguity nor a negative mapping invents remote ownership.
	owner, branch := matchFetchSource(destination, map[string][]string{"origin": {mapping}, "upstream": {mapping}})
	require.Empty(t, owner)
	require.Empty(t, branch)
	owner, branch = matchFetchSource(destination, map[string][]string{"origin": {mapping, "^refs/heads/feature"}})
	require.Empty(t, owner)
	require.Empty(t, branch)
	require.True(t, ref.Ahead.IsNone())
	require.True(t, ref.Behind.IsNone())

	// Act on divergent and missing upstream reports.
	ahead, behind, err := parseTracking("ahead 2, behind 3", true)
	require.NoError(t, err)
	missingAhead, missingBehind, err := parseTracking("gone", true)
	// Assert unknown counts are not reported as zero.
	require.NoError(t, err)
	require.Equal(t, 2, ahead.MustGet())
	require.Equal(t, 3, behind.MustGet())
	require.True(t, missingAhead.IsNone())
	require.True(t, missingBehind.IsNone())
}

// TestInvalidRefRecords rejects malformed Git data instead of returning invented counts or times.
func TestInvalidRefRecords(t *testing.T) {
	t.Parallel()
	// Arrange incomplete Git records, invalid time and invalid tracking counts.
	badTime := strings.Join([]string{"refs/heads/topic", "oid", "", "", "n/a", ""}, "\x00")
	badTracking := []string{"ahead x", "behind x", "unknown"}
	for _, line := range []string{"truncated", badTime} {
		// Act and assert that invalid records cannot become ref choices.
		_, _, err := parseRef(line)
		require.Error(t, err)
	}
	for _, value := range badTracking {
		// Act and assert that invalid counts cannot become tracking data.
		_, _, err := parseTracking(value, true)
		require.Error(t, err)
	}
}

// TestMatchingLocalDefault matches the entire branch after a slash-containing remote.
func TestMatchingLocalDefault(t *testing.T) {
	t.Parallel()
	// Arrange both a conventional branch and the remote's actual default.
	names := map[string]struct{}{"refs/heads/main": {}, "refs/heads/release/stable": {}}
	// Act on a nested tracking name.
	local := matchingLocalDefault("refs/remotes/team/upstream/release/stable", "team/upstream", names)
	// Assert the full branch path survives.
	require.Equal(t, "refs/heads/release/stable", local.OrEmpty())
}
