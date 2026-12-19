//go:build !integration

package projectdir

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestMentionRanking prioritizes exact directory/file basename matches ahead of descendants and fuzzy matches.
func TestMentionRanking(t *testing.T) {
	t.Parallel()

	// Arrange a representative mix matching the operator's @issues report.
	candidates := []string{
		"docs/specs/issues/acp-antigravity-resume-empty-model-catalog/problem.md",
		"docs/specs/issues/codex-app-server-orchestrator-instructions/problem.md",
		"docs/specs/issues/issues.md",
		"docs/specs/issues/",
		"web/src/components/Disclosure.tsx",
		"README.md",
	}

	// Act: score and sort for single-token query "issues".
	var ranked []mentionScore
	for _, path := range candidates {
		if sc, ok := scoreMention(path, "issues"); ok {
			ranked = append(ranked, sc)
		}
	}
	slices.SortFunc(ranked, compareMention)
	got := make([]string, len(ranked))
	for i, item := range ranked {
		got[i] = item.path
	}

	// Assert exact directory and stem match precede descendants and fuzzy hits, while README is excluded.
	require.Equal(t, []string{
		"docs/specs/issues/",
		"docs/specs/issues/issues.md",
		"docs/specs/issues/acp-antigravity-resume-empty-model-catalog/problem.md",
		"docs/specs/issues/codex-app-server-orchestrator-instructions/problem.md",
		"web/src/components/Disclosure.tsx",
	}, got)
}

// TestMentionPathAndEmptyQueries verifies path-segment queries, shorthand fuzzy paths, and shallow empty ordering.
func TestMentionPathAndEmptyQueries(t *testing.T) {
	t.Parallel()

	// Act & Assert: exact path suffix beats longer substring match.
	a, ok := scoreMention("docs/specs/issues/", "specs/issues")
	require.True(t, ok)
	b, ok := scoreMention("docs/specs/issues/issues.md", "specs/issues")
	require.True(t, ok)
	require.Negative(t, compareMention(a, b))

	// Act & Assert: fuzzy path query matches docs/specs/issues/issues.md.
	_, ok = scoreMention("docs/specs/issues/issues.md", "d/s/i")
	require.True(t, ok)

	// Act & Assert: empty query orders shallower paths before nested ones.
	rootFile, ok := scoreMention("README.md", "")
	require.True(t, ok)
	nestedFile, ok := scoreMention("docs/specs/issues/issues.md", "")
	require.True(t, ok)
	require.Negative(t, compareMention(rootFile, nestedFile))
}
