//go:build !integration

package codex

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestForwardingSettings separates invalid transport and allowlist settings from missing local forwarding.
func TestForwardingSettings(t *testing.T) {
	t.Parallel()

	// Arrange selected user files with valid TOML but invalid registration settings.
	const (
		server = "[mcp_servers.subfleet]\n"
		stdio  = server + "command = 'subfleet'\n"
		http   = server + "url = 'https://example.test'\n"
		id     = "SUBFLEET_SESSION_ID"
	)
	for _, data := range []string{
		"mcp_servers = 34",
		"mcp_servers.subfleet = 'private'",
		server,
		server + "command = 34",
		server + "command = ''",
		server + "url = false",
		stdio + "url = 'https://example.test'",
		stdio + "http_headers = {}",
		http + "env_vars = []",
		stdio + "environment_id = 34",
		stdio + "enabled = 'false'",
		stdio + "env_vars = 'SUBFLEET_SESSION_ID'",
		stdio + "env_vars = [{source = 'local'}]",
		stdio + "env_vars = [{name = 'SUBFLEET_SESSION_ID', source = 'unknown'}]",
		stdio + "env_vars = [{name = 'SUBFLEET_SESSION_ID', bad = true}]",
		stdio + "env_vars = [{name = 'OTHER', source = 'remote', bad = true}]",
		stdio + "env_vars = ['SUBFLEET_SESSION_ID', false]",
		stdio + "env_vars = [{name = 'OTHER', source = 'remote'}, 'SUBFLEET_SESSION_ID']",
	} {
		// Act on the selected file contents.
		warning := checkForwarding([]byte(data))

		// Assert an inspection diagnostic rather than a claim about a missing variable.
		require.Contains(t, warning, "config.toml", data)
		require.NotContains(t, warning, id, data)
		require.NotContains(t, warning, "private", data)
	}

	// Arrange registrations where no forwarding warning applies.
	for _, data := range []string{
		"", http, stdio + "enabled = false", stdio + "environment_id = 'dev-container'",
		stdio + "env_vars = [{name = 'SUBFLEET_SESSION_ID', source = 'local'}]",
	} {
		// Act and assert that the driver stays quiet.
		require.Empty(t, checkForwarding([]byte(data)), data)
	}

	// Arrange enabled local registrations without local forwarding.
	for _, data := range []string{stdio, stdio + "environment_id = 'local'"} {
		// Act and assert that only confirmed omissions name the missing variable.
		require.Contains(t, checkForwarding([]byte(data)), id, data)
	}
}
