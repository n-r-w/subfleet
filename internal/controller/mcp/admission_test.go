//go:build !integration

package mcp

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestParseDepth checks which authored depths can bind to a new connection.
func TestParseDepth(t *testing.T) {
	t.Parallel()

	// Arrange omitted, valid and invalid depth header values.
	cases := []struct {
		name   string
		values []string
		depth  int
		valid  bool
	}{
		{"omitted", nil, 0, true},
		{"blank", []string{""}, 0, true},
		{"decimal", []string{"02"}, 2, true},
		{"negative", []string{"-1"}, 0, false},
		{"with sign", []string{"+1"}, 0, false},
		{"fraction", []string{"1.5"}, 0, false},
		{"repeated", []string{"1", "2"}, 0, false},
		{"overflow", []string{"999999999999999999999999999999"}, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Act on the values carried by the connection request.
			depth, err := parseDepth(tc.values)

			// Assert the selected depth or rejection.
			if tc.valid {
				require.NoError(t, err)
				require.Equal(t, tc.depth, depth)
			} else {
				require.Error(t, err)
			}
		})
	}
}
