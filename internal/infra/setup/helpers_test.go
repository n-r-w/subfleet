//go:build !integration

package setup

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestShellQuoteCommand verifies quoting only occurs when paths contain whitespace or shell metacharacters.
func TestShellQuoteCommand(t *testing.T) {
	t.Parallel()

	// Act & Assert plain paths stay unquoted while spaces and single quotes are safely escaped.
	require.Equal(t, "/usr/local/bin/subfleet", ShellQuoteCommand("/usr/local/bin/subfleet"))
	require.Equal(t, "'/opt/my tools/subfleet'", ShellQuoteCommand("/opt/my tools/subfleet"))
	require.Equal(t, `'/opt/it'\''s/subfleet'`, ShellQuoteCommand("/opt/it's/subfleet"))
}
