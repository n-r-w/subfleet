//go:build !integration

package mcp

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestParseRegistration checks exact selector decoding at the MCP boundary.
func TestParseRegistration(t *testing.T) {
	t.Parallel()
	// Arrange encoded names, duplicate selectors and obsolete overrides.
	for _, tc := range []struct {
		query, name string
		delegated   bool
	}{
		{"agent=A%2BB", "A+B", false},
		{"delegated=review+team", "review team", true},
		{"delegated=%2A", "*", true},
		{"agent=A&%61gent=A", "", false},
		{"agent=+A", "", false},
		{"agent=%00", "", false},
		{"agent=%FF", "", false},
		{"agent=%zz", "", false},
		{"agent=A&depth=1", "", false},
	} {
		// Act on the raw request query.
		reg, ok := parseRegistration(tc.query)
		// Assert only individual unambiguous selectors bind.
		require.Equal(t, tc.name != "", ok, tc.query)
		if ok {
			require.Equal(t, tc.name, reg.Name)
			require.Equal(t, tc.delegated, reg.Delegated)
		}
	}
}
