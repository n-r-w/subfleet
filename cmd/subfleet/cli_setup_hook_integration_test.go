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

	// Act & Assert subfleet setup antigravity --config-dir creates files and --uninstall removes them.
	var stdout, stderr bytes.Buffer
	require.NoError(t, run(t.Context(), []string{"setup", "antigravity", "--config-dir", cfgDir}, &stdout, &stderr))
	require.Contains(t, stdout.String(), "create:")

	stdout.Reset()
	require.NoError(
		t,
		run(t.Context(), []string{"setup", "antigravity", "--uninstall", "--config-dir", cfgDir}, &stdout, &stderr),
	)
	require.Contains(t, stdout.String(), "remove:")

	// Act & Assert subfleet hook fails open with "{}\n" and nil error when the daemon is unavailable.
	stdout.Reset()
	require.NoError(t, runHook(
		t.Context(),
		[]string{"antigravity", "session-start", "--url", "http://127.0.0.1:1", "--state-dir", stateDir},
		strings.NewReader(`{"conversationId":"cli-test"}`),
		&stdout,
		&stderr,
	))
	require.Equal(t, client.EmptyHookReply, stdout.String())
}
