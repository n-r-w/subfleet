// Package memory defines the shared vocabulary for session history retrieval.
package memory

import "fmt"

// Scope limits retrieval to a portion of managed history.
type Scope uint8

// Scopes are ordered from no access to the broadest access.
const (
	ScopeNone Scope = iota
	ScopeCurrent
	ScopeWorkspace
	ScopeAll
)

// Allows reports whether requested fits within the granted scope.
func (s Scope) Allows(requested Scope) bool {
	return s <= ScopeAll && requested <= s
}

// Clamp limits requested to the granted scope.
func (s Scope) Clamp(requested Scope) Scope {
	if s > ScopeAll || requested > ScopeAll {
		return ScopeNone
	}
	return min(s, requested)
}

// ParseScope parses the configured spelling of a scope.
func ParseScope(value string) (Scope, error) {
	for s := ScopeNone; s <= ScopeAll; s++ {
		if s.String() == value {
			return s, nil
		}
	}
	return ScopeNone, fmt.Errorf("%w: invalid memory scope %q", ErrInvalidQuery, value)
}

// String returns the configured spelling of a scope.
func (s Scope) String() string {
	if s > ScopeAll {
		return ""
	}
	return [...]string{"none", "current", "workspace", "all"}[s]
}
