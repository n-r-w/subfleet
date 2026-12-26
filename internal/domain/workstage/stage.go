// Package workstage owns the work-stage catalog and its invariants.
package workstage

import (
	"slices"
	"strings"
	"unicode/utf8"
)

// Category identifies a fixed board column.
type Category string

// Categories in canonical board order.
const (
	CategoryResearch Category = "research"
	CategoryActive   Category = "active"
	CategoryWaiting  Category = "waiting"
	CategoryOnHold   Category = "on_hold"
)

// AllCategories returns the fixed categories in column order.
func AllCategories() []Category {
	return []Category{CategoryResearch, CategoryActive, CategoryWaiting, CategoryOnHold}
}

// ColumnOrder returns the index of the category, or -1 for an invalid value.
func (c Category) ColumnOrder() int { return slices.Index(AllCategories(), c) }

// Valid reports whether the category is in the catalog.
func (c Category) Valid() bool { return c.ColumnOrder() >= 0 }

// IsParked reports whether the category represents parked work.
func (c Category) IsParked() bool { return c == CategoryWaiting || c == CategoryOnHold }

// ValidateCategory rejects categories outside the catalog.
func ValidateCategory(c Category) error {
	if !c.Valid() {
		return ErrInvalidCategory
	}
	return nil
}

// maxNameRunes limits normalized display names in Unicode code points.
const maxNameRunes = 64

// Stage is a named entry in the global work-stage catalog.
type Stage struct {
	// ID is the stable assignment identifier.
	ID string
	// Name is the normalized display name.
	Name string
	// Category determines the stage's board column.
	Category Category
	// SortOrder is the zero-based catalog position within Category.
	SortOrder int
}

// NormalizeName trims and validates the stage's display name.
func NormalizeName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || utf8.RuneCountInString(name) > maxNameRunes {
		return "", ErrInvalidName
	}
	return name, nil
}

// HasDuplicateName checks Unicode case-folded names, excluding the entry being edited.
func HasDuplicateName(existing []Stage, candidate, excludeID string) bool {
	name := strings.TrimSpace(candidate)
	for _, stage := range existing {
		if stage.ID != excludeID && strings.EqualFold(name, strings.TrimSpace(stage.Name)) {
			return true
		}
	}
	return false
}

// ValidateReorder requires an exact permutation of the current stage IDs.
func ValidateReorder(currentIDs, requestedIDs []string) error {
	if len(currentIDs) != len(requestedIDs) {
		return ErrOrderMismatch
	}
	remaining := make(map[string]bool, len(currentIDs))
	for _, id := range currentIDs {
		remaining[id] = true
	}
	for _, id := range requestedIDs {
		if !remaining[id] {
			return ErrOrderMismatch
		}
		delete(remaining, id)
	}
	return nil
}

// DenseOrder returns the stages in input order with consecutive positions.
func DenseOrder(stages []Stage) []Stage {
	ordered := slices.Clone(stages)
	for i := range ordered {
		ordered[i].SortOrder = i
	}
	return ordered
}

// NextSortOrder returns the append position in the specified category.
func NextSortOrder(stages []Stage, category Category) int {
	var next int
	for _, stage := range stages {
		if stage.Category == category {
			next = max(next, stage.SortOrder+1)
		}
	}
	return next
}
