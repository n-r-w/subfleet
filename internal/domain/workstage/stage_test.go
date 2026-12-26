//go:build !integration

package workstage

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestCategoryRules verifies canonical columns and the parked classification.
func TestCategoryRules(t *testing.T) {
	t.Parallel()
	// Act and assert the canonical order, index and validation for each known category.
	require.Equal(t, []Category{CategoryResearch, CategoryActive, CategoryWaiting, CategoryOnHold}, AllCategories())
	for i, category := range AllCategories() {
		require.Equal(t, i, category.ColumnOrder())
		require.True(t, category.Valid())
		require.NoError(t, ValidateCategory(category))
	}
	require.False(t, CategoryResearch.IsParked())
	require.False(t, CategoryActive.IsParked())
	require.True(t, CategoryWaiting.IsParked())
	require.True(t, CategoryOnHold.IsParked())
	require.False(t, Category("unknown").Valid())
	require.ErrorIs(t, ValidateCategory("unknown"), ErrInvalidCategory)
}

// TestStageNames verifies Unicode whitespace, rune limits and case folding.
func TestStageNames(t *testing.T) {
	t.Parallel()
	// Arrange names at and above the specified rune limit and a case-folding fixture.
	atLimit := strings.Repeat("界", 64)
	aboveLimit := strings.Repeat("界", 65)
	catalog := []Stage{{ID: "one", Name: "Keep", Category: CategoryActive, SortOrder: 0}}

	// Act by normalizing the name at the limit with surrounding whitespace.
	normalized, err := NormalizeName("\u2003" + atLimit + "\t")
	// Assert trimming happens before the length check.
	require.NoError(t, err)
	require.Equal(t, atLimit, normalized)

	// Act and assert that empty and over-limit names are rejected.
	_, err = NormalizeName("\u2003\t")
	require.ErrorIs(t, err, ErrInvalidName)
	_, err = NormalizeName(aboveLimit)
	require.ErrorIs(t, err, ErrInvalidName)

	// Act and assert that duplicate detection uses Unicode case folding and excludes the edited entry.
	require.True(t, HasDuplicateName(catalog, " keep ", ""))
	require.False(t, HasDuplicateName(catalog, " keep ", "one"))
	require.False(t, HasDuplicateName(catalog, "other", ""))
}

// TestCatalogOrder verifies permutations, append position and dense renumbering.
func TestCatalogOrder(t *testing.T) {
	t.Parallel()
	// Arrange a pair of existing IDs and surviving stages from different categories.
	current := []string{"one", "two"}
	catalog := []Stage{
		{ID: "two", Name: "Two", Category: CategoryResearch, SortOrder: 1},
		{ID: "one", Name: "One", Category: CategoryOnHold, SortOrder: 0},
	}
	// Act and assert accepted and rejected reorderings.
	require.NoError(t, ValidateReorder(current, []string{"two", "one"}))
	require.NoError(t, ValidateReorder(nil, nil))
	for _, invalid := range [][]string{{"one"}, {"two", "two"}, {"one", "foreign"}} {
		require.ErrorIs(t, ValidateReorder(current, invalid), ErrOrderMismatch)
	}
	// Act and assert ordering helpers on a category whose earlier entry was removed.
	require.Equal(t, 2, NextSortOrder(catalog, CategoryResearch))
	require.Zero(t, NextSortOrder(catalog, CategoryActive))
	dense := DenseOrder(catalog[:1])
	require.Equal(t, "two", dense[0].ID)
	require.Zero(t, dense[0].SortOrder)
	require.Equal(t, 1, catalog[0].SortOrder)
}
