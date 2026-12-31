// Package projectgroup owns the project-group catalog entities, filters, and invariants.
package projectgroup

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// maxNameRunes limits normalized project group display names in Unicode code points.
const maxNameRunes = 64

// Group is a named entry in the durable project-group catalog.
type Group struct {
	// ID is the immutable opaque group identifier.
	ID string
	// Name is the normalized display name.
	Name string
	// CreatedAtMs records creation time in Unix milliseconds.
	CreatedAtMs int64
	// UpdatedAtMs records the last update time in Unix milliseconds.
	UpdatedAtMs int64
}

// NormalizeName trims and validates a project group's display name.
func NormalizeName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || utf8.RuneCountInString(name) > maxNameRunes {
		return "", ErrInvalidName
	}
	return name, nil
}

// HasDuplicateName checks Unicode case-folded names, excluding the entry being edited.
func HasDuplicateName(existing []Group, candidate, excludeID string) bool {
	name := strings.TrimSpace(candidate)
	for _, group := range existing {
		if group.ID != excludeID && strings.EqualFold(name, strings.TrimSpace(group.Name)) {
			return true
		}
	}
	return false
}

// NormalizeIDs trims, validates, deduplicates, and sorts a list of project group IDs.
func NormalizeIDs(ids []string) ([]string, error) {
	if len(ids) == 0 {
		return []string{}, nil
	}
	normalized := make([]string, 0, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" {
			return nil, ErrInvalidGroupID
		}
		normalized = append(normalized, id)
	}
	slices.Sort(normalized)
	return slices.Compact(normalized), nil
}

// Filter scopes projects and tasks by assigned project groups and optional ungrouped inclusion.
type Filter struct {
	// GroupIDs holds selected durable group identifiers matched via OR union.
	GroupIDs []string
	// IncludeUngrouped includes projects with zero assigned groups.
	IncludeUngrouped bool
}

// Active reports whether any group or ungrouped constraint is active.
func (f Filter) Active() bool {
	return len(f.GroupIDs) > 0 || f.IncludeUngrouped
}

// Matches reports whether a project's assigned group IDs satisfy the filter.
func (f Filter) Matches(assignedGroupIDs []string) bool {
	if !f.Active() {
		return true
	}
	if len(assignedGroupIDs) == 0 {
		return f.IncludeUngrouped
	}
	for _, id := range assignedGroupIDs {
		if slices.Contains(f.GroupIDs, id) {
			return true
		}
	}
	return false
}

// ArchiveScopeFingerprint computes a deterministic SHA-256 hex digest over sorted root IDs.
func ArchiveScopeFingerprint(ids []string) string {
	sorted := slices.Clone(ids)
	slices.Sort(sorted)
	hasher := sha256.New()
	for _, id := range sorted {
		_, _ = hasher.Write([]byte(strconv.Itoa(len(id))))
		_, _ = hasher.Write([]byte{':'})
		_, _ = hasher.Write([]byte(id))
		_, _ = hasher.Write([]byte{'\n'})
	}
	return hex.EncodeToString(hasher.Sum(nil))
}
