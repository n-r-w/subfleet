//go:build !integration

package control

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestClassifyPrompt separates pane control from ordinary path-first input.
func TestClassifyPrompt(t *testing.T) {
	t.Parallel()
	// Arrange built-in commands, an alias, a forbidden command and task paths.
	for _, tc := range []struct {
		text             string
		command, refused bool
	}{
		{"/model next", true, false},
		{"/branch fork", true, false},
		{"/CONTEXT", true, false},
		{" /switch  abc ", true, false},
		{" /exit ", false, true},
		{"/help/file read", false, false},
		{"/tmp check", false, false},
	} {
		// Act on the unmodified input.
		command, err := ClassifyPrompt(tc.text)
		// Assert the two independent decisions.
		require.Equal(t, tc.refused, err != nil, tc.text)
		require.Equal(t, tc.command, command, tc.text)
	}
}
