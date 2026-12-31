//go:build !integration

package projectgroup

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestNormalizeName validates trimming and Unicode rune bounds on group names.
func TestNormalizeName(t *testing.T) {
	t.Parallel()
	// Arrange valid, boundary-length Unicode, and invalid names.
	maxUnicode := strings.Repeat("ё", maxNameRunes)
	overUnicode := strings.Repeat("ё", maxNameRunes+1)

	// Act and assert valid names are trimmed cleanly.
	got, err := NormalizeName("  Work Core  ")
	require.NoError(t, err)
	require.Equal(t, "Work Core", got)

	got, err = NormalizeName(" " + maxUnicode + " ")
	require.NoError(t, err)
	require.Equal(t, maxUnicode, got)

	// Act and assert blank and overly long names fail with ErrInvalidName.
	for _, raw := range []string{"", "   \t\n ", overUnicode} {
		_, err = NormalizeName(raw)
		require.ErrorIs(t, err, ErrInvalidName)
	}
}

// TestHasDuplicateName detects Unicode case-folded collisions while excluding the edited group.
func TestHasDuplicateName(t *testing.T) {
	t.Parallel()
	// Arrange an existing catalog containing Latin and Cyrillic names.
	existing := []Group{
		{ID: "grp_1", Name: "Work", CreatedAtMs: 1, UpdatedAtMs: 1},
		{ID: "grp_2", Name: "Работа", CreatedAtMs: 2, UpdatedAtMs: 2},
	}

	// Act and assert case-folded duplicates are detected unless excluded by ID.
	require.True(t, HasDuplicateName(existing, "  work ", ""))
	require.True(t, HasDuplicateName(existing, "РАБОТА", ""))
	require.False(t, HasDuplicateName(existing, "work", "grp_1"))
	require.False(t, HasDuplicateName(existing, "Infra", ""))
}

// TestNormalizeIDs trims, deduplicates, sorts, and rejects blank group IDs.
func TestNormalizeIDs(t *testing.T) {
	t.Parallel()
	// Arrange unsorted duplicate IDs and empty/invalid slices.
	// Act and assert empty inputs return an empty non-nil slice.
	empty, err := NormalizeIDs(nil)
	require.NoError(t, err)
	require.NotNil(t, empty)
	require.Empty(t, empty)

	// Act and assert duplicates are removed and sorted ascending after trimming.
	got, err := NormalizeIDs([]string{" grp_b ", "grp_a", "grp_b", "grp_c"})
	require.NoError(t, err)
	require.Equal(t, []string{"grp_a", "grp_b", "grp_c"}, got)

	// Act and assert blank IDs fail with ErrInvalidGroupID.
	_, err = NormalizeIDs([]string{"grp_a", "   "})
	require.ErrorIs(t, err, ErrInvalidGroupID)
}

// TestFilterActiveAndMatches verifies OR union matching and virtual ungrouped behavior.
func TestFilterActiveAndMatches(t *testing.T) {
	t.Parallel()
	// Arrange inactive, group-only, ungrouped-only, and combined filters.
	inactive := Filter{
		GroupIDs:         nil,
		IncludeUngrouped: false,
	}
	groupsOnly := Filter{
		GroupIDs:         []string{"grp_a", "grp_b"},
		IncludeUngrouped: false,
	}
	ungroupedOnly := Filter{
		GroupIDs:         nil,
		IncludeUngrouped: true,
	}
	combined := Filter{
		GroupIDs:         []string{"grp_a"},
		IncludeUngrouped: true,
	}

	// Act and assert Active reflects whether any constraint is present.
	require.False(t, inactive.Active())
	require.True(t, groupsOnly.Active())
	require.True(t, ungroupedOnly.Active())
	require.True(t, combined.Active())

	// Act and assert Matches handles inactive, assigned OR union, and unassigned projects.
	require.True(t, inactive.Matches(nil))
	require.True(t, inactive.Matches([]string{"grp_x"}))
	require.False(t, groupsOnly.Matches(nil))
	require.False(t, groupsOnly.Matches([]string{"grp_c"}))
	require.True(t, groupsOnly.Matches([]string{"grp_c", "grp_b"}))
	require.True(t, ungroupedOnly.Matches(nil))
	require.False(t, ungroupedOnly.Matches([]string{"grp_a"}))
	require.True(t, combined.Matches(nil))
	require.True(t, combined.Matches([]string{"grp_a"}))
	require.False(t, combined.Matches([]string{"grp_b"}))
}

// TestArchiveScopeFingerprint produces deterministic order-independent SHA-256 digests.
func TestArchiveScopeFingerprint(t *testing.T) {
	t.Parallel()
	// Arrange identical root sets in different orders and a distinct set.
	a := []string{"root_2", "root_1", "root_3"}
	b := []string{"root_3", "root_1", "root_2"}
	other := []string{"root_1", "root_2"}

	// Act by computing digests without mutating caller slices.
	fpA := ArchiveScopeFingerprint(a)
	fpB := ArchiveScopeFingerprint(b)
	fpOther := ArchiveScopeFingerprint(other)
	fpEmpty := ArchiveScopeFingerprint(nil)

	// Assert digests are 64-char hex, order-independent, distinct across sets, and non-mutating.
	require.Len(t, fpA, 64)
	require.Equal(t, fpA, fpB)
	require.NotEqual(t, fpA, fpOther)
	require.NotEqual(t, fpA, fpEmpty)
	require.Len(t, fpEmpty, 64)
	require.Equal(t, []string{"root_2", "root_1", "root_3"}, a)
}
