//go:build !integration

package gitworktree

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestRefRecords verifies handling of ambiguous remote prefixes and incomplete tracking data.
func TestRefRecords(t *testing.T) {
	t.Parallel()
	// Arrange one remote ref nested under the longer of two remote names.
	line := strings.Join([]string{"refs/remotes/team/upstream/feature", "oid", "", "", "1689999999", ""}, "\x00")
	// Act on the Git output.
	full, ref, _, err := parseRef(line, []string{"team", "team/upstream"})
	// Assert the remote owner is not confused with the shorter prefix.
	require.NoError(t, err)
	require.Equal(t, "refs/remotes/team/upstream/feature", full)
	require.Equal(t, "team/upstream", ref.Remote.OrEmpty())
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
		_, _, _, err := parseRef(line, nil)
		require.Error(t, err)
	}
	for _, value := range badTracking {
		// Act and assert that invalid counts cannot become tracking data.
		_, _, err := parseTracking(value, true)
		require.Error(t, err)
	}
}
