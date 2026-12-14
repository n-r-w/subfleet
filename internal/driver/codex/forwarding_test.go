//go:build !integration

package codex

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestInvalidForwardingSettings separates invalid Codex settings from a missing allowlist entry.
func TestInvalidForwardingSettings(t *testing.T) {
	t.Parallel()

	// Arrange syntactically valid TOML that Codex cannot interpret as a local registration.
	const registration = "[mcp_servers.subfleet]\ncommand = 'subfleet'\n"
	for _, setting := range []string{
		"enabled = 'false'",
		"env_vars = 'SUBFLEET_SESSION_ID'",
		"env_vars = [{source = 'local'}]",
		"env_vars = [{name = 'SUBFLEET_SESSION_ID', source = 'unknown'}]",
		"env_vars = ['SUBFLEET_SESSION_ID', false]",
	} {
		// Act on the selected file contents.
		warning := checkForwarding([]byte(registration + setting))

		// Assert an inspection diagnostic rather than a claim about a missing variable.
		require.Contains(t, warning, "config.toml", setting)
		require.NotContains(t, warning, "SUBFLEET_SESSION_ID", setting)
	}
}
