//go:build integration

package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/controller/client"
)

// TestSetupAndHookCLICommands verifies CLI dispatching for setup and fail-open hook commands.
func TestSetupAndHookCLICommands(t *testing.T) {
	t.Parallel()

	// Arrange temporary directories for Antigravity config and hook state.
	cfgDir := filepath.Join(t.TempDir(), "gemini")
	stateDir := filepath.Join(t.TempDir(), "state")

	// Act & Assert subfleet setup accepts flags both before and after positional client name, including short aliases.
	var stdout, stderr bytes.Buffer
	require.NoError(t, run(t.Context(), []string{"setup", "-n", "-c", cfgDir, "antigravity"}, &stdout, &stderr))
	require.Contains(t, stdout.String(), "create:")

	stdout.Reset()
	require.NoError(t, run(t.Context(), []string{"setup", "antigravity", "--config-dir", cfgDir}, &stdout, &stderr))
	require.Contains(t, stdout.String(), "create:")

	stdout.Reset()
	require.NoError(
		t,
		run(t.Context(), []string{"setup", "antigravity", "--uninstall", "--config-dir", cfgDir}, &stdout, &stderr),
	)
	require.Contains(t, stdout.String(), "remove:")

	// Act & Assert subfleet hook fails open with "{}\n" and nil error when the daemon is unavailable,
	// including with flags interleaved between positional arguments and --managed-by-hooks.
	stdout.Reset()
	require.NoError(t, runWithStdin(
		t.Context(),
		[]string{
			"hook", "antigravity", "-u", "http://127.0.0.1:1",
			"session-start", "--state-dir", stateDir, "--managed-by-hooks",
		},
		strings.NewReader(`{"conversationId":"cli-test"}`),
		&stdout,
		&stderr,
	))
	require.Equal(t, client.EmptyHookReply, stdout.String())

	// Act & Assert subfleet mcp --help advertises --managed-by-hooks.
	stdout.Reset()
	stderr.Reset()
	require.NoError(t, run(t.Context(), []string{"mcp", "--help"}, &stdout, &stderr))
	require.Contains(t, stderr.String(), "--managed-by-hooks")

	// Act & Assert subfleet hook fails open with "{}\n" on an unknown flag after <client> <event>.
	stdout.Reset()
	stderr.Reset()
	require.NoError(t, runWithStdin(
		t.Context(),
		[]string{"hook", "antigravity", "session-start", "--unknown-hook-flag"},
		strings.NewReader(`{}`),
		&stdout,
		&stderr,
	))
	require.Equal(t, client.EmptyHookReply, stdout.String())
	require.Empty(t, stderr.String())

	// Act & Assert subfleet hook still prints help on stderr without writing "{}\n" to stdout.
	stdout.Reset()
	stderr.Reset()
	require.NoError(t, runWithStdin(
		t.Context(),
		[]string{"hook", "antigravity", "session-start", "--help"},
		strings.NewReader(`{}`),
		&stdout,
		&stderr,
	))
	require.Empty(t, stdout.String())
	require.Contains(t, stderr.String(), "Usage: "+appName+" "+hookCommand)
}
