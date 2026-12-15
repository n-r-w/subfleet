//go:build integration

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/controller/hook"
)

// TestSetupAndHookCLICommands verifies CLI dispatching for setup and fail-open hook commands.
func TestSetupAndHookCLICommands(t *testing.T) {
	t.Parallel()

	// Arrange temporary directories for Antigravity config, empty Subfleet config, and hook state.
	cfgDir := filepath.Join(t.TempDir(), "gemini")
	stateDir := filepath.Join(t.TempDir(), "state")
	emptyCfg := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(emptyCfg, []byte(""), 0o600))

	// Act & Assert subfleet setup accepts flags both before and after positional client name, including short aliases.
	var stdout, stderr bytes.Buffer
	require.NoError(
		t,
		run(t.Context(), []string{"setup", "-n", "-c", cfgDir, "--config", emptyCfg, "antigravity"}, &stdout, &stderr),
	)
	require.Contains(t, stdout.String(), "create:")

	stdout.Reset()
	require.NoError(
		t,
		run(
			t.Context(),
			[]string{"setup", "antigravity", "--config", emptyCfg, "--config-dir", cfgDir},
			&stdout,
			&stderr,
		),
	)
	require.Contains(t, stdout.String(), "create:")

	stdout.Reset()
	require.NoError(
		t,
		run(
			t.Context(),
			[]string{"setup", "antigravity", "--uninstall", "--config", emptyCfg, "--config-dir", cfgDir},
			&stdout,
			&stderr,
		),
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
	require.Equal(t, hook.EmptyHookReply, stdout.String())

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
	require.Equal(t, hook.EmptyHookReply, stdout.String())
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

// TestSetupAntigravityOrchestratorAgentCLI verifies --config, dry-run, conflict protection, and uninstall end-to-end.
func TestSetupAntigravityOrchestratorAgentCLI(t *testing.T) {
	t.Parallel()

	// Arrange Subfleet config with orchestrator instructions_file, tools, and an isolated Antigravity config dir.
	subfleetDir := t.TempDir()
	instrDir := filepath.Join(subfleetDir, "agents")
	require.NoError(t, os.MkdirAll(instrDir, 0o750))
	instrPath := filepath.Join(instrDir, "main.md")
	require.NoError(t, os.WriteFile(instrPath, []byte("Follow orchestrator rules.\n"), 0o600))

	cfgPath := filepath.Join(subfleetDir, "config.yaml")
	cfgYAML := `
orchestrator:
  agents: '*'
  instructions_file: agents/main.md
  clients:
    antigravity:
      description: Main Antigravity orchestrator.
      tools: [read_file, edit_file]
`
	require.NoError(t, os.WriteFile(cfgPath, []byte(cfgYAML), 0o600))

	geminiDir := filepath.Join(t.TempDir(), "gemini")
	managedAgentPath := filepath.Join(geminiDir, "agents", "subfleet.md")

	// Act & Assert --dry-run reports planned agent file creation without creating it.
	var stdout, stderr bytes.Buffer
	require.NoError(t, run(
		t.Context(),
		[]string{"setup", "antigravity", "--dry-run", "--config", cfgPath, "--config-dir", geminiDir},
		&stdout,
		&stderr,
	))
	require.Contains(t, stdout.String(), "create: "+managedAgentPath+" (dry-run)")
	_, statErr := os.Stat(managedAgentPath)
	require.ErrorIs(t, statErr, os.ErrNotExist)

	// Act & Assert install creates the managed orchestrator agent definition.
	stdout.Reset()
	require.NoError(t, run(
		t.Context(),
		[]string{"setup", "antigravity", "--config", cfgPath, "--config-dir", geminiDir},
		&stdout,
		&stderr,
	))
	require.Contains(t, stdout.String(), "create: "+managedAgentPath+"\n")
	agentBytes, err := os.ReadFile(managedAgentPath)
	require.NoError(t, err)
	require.Contains(t, string(agentBytes), "Follow orchestrator rules.")
	require.Contains(t, string(agentBytes), "description: Main Antigravity orchestrator.")
	require.Contains(t, string(agentBytes), "<!-- managed by subfleet setup; do not edit manually -->")

	// Arrange a foreign main.md and a config targeting agent_name: main.
	foreignPath := filepath.Join(geminiDir, "agents", "main.md")
	foreignContent := "---\nname: main\n---\nUser owned.\n"
	require.NoError(t, os.WriteFile(foreignPath, []byte(foreignContent), 0o600))
	conflictCfgPath := filepath.Join(subfleetDir, "conflict.yaml")
	require.NoError(t, os.WriteFile(conflictCfgPath, []byte(`
orchestrator:
  agent_name: main
  instructions: Conflicting instructions
`), 0o600))

	// Act & Assert install fails on foreign agent file and leaves it untouched.
	stdout.Reset()
	err = run(
		t.Context(),
		[]string{"setup", "antigravity", "--config", conflictCfgPath, "--config-dir", geminiDir},
		&stdout,
		&stderr,
	)
	require.ErrorContains(t, err, foreignPath)
	gotForeign, readErr := os.ReadFile(foreignPath)
	require.NoError(t, readErr)
	require.Equal(t, foreignContent, string(gotForeign))

	// Act & Assert --uninstall succeeds even after instructions_file is deleted, removing managed subfleet.md
	// and preserving foreign main.md.
	require.NoError(t, os.Remove(instrPath))
	stdout.Reset()
	require.NoError(t, run(
		t.Context(),
		[]string{"setup", "antigravity", "--uninstall", "--config", cfgPath, "--config-dir", geminiDir},
		&stdout,
		&stderr,
	))
	require.Contains(t, stdout.String(), "remove: "+managedAgentPath+"\n")
	_, statErr = os.Stat(managedAgentPath)
	require.ErrorIs(t, statErr, os.ErrNotExist)
	gotForeign, readErr = os.ReadFile(foreignPath)
	require.NoError(t, readErr)
	require.Equal(t, foreignContent, string(gotForeign))

	// Arrange invalid config with legacy top-level tools and unknown client.
	legacyCfgPath := filepath.Join(subfleetDir, "legacy.yaml")
	require.NoError(t, os.WriteFile(legacyCfgPath, []byte("orchestrator: {tools: [read_file]}\n"), 0o600))
	unknownClientCfgPath := filepath.Join(subfleetDir, "unknown-client.yaml")
	require.NoError(t, os.WriteFile(unknownClientCfgPath, []byte("orchestrator: {clients: {unknown: {}}}\n"), 0o600))

	// Act & Assert setup rejects legacy top-level tools and unknown orchestrator.clients entries.
	err = run(
		t.Context(),
		[]string{"setup", "antigravity", "--config", legacyCfgPath, "--config-dir", geminiDir},
		&bytes.Buffer{},
		&bytes.Buffer{},
	)
	require.ErrorContains(t, err, "tools")

	err = run(
		t.Context(),
		[]string{"setup", "antigravity", "--config", unknownClientCfgPath, "--config-dir", geminiDir},
		&bytes.Buffer{},
		&bytes.Buffer{},
	)
	require.ErrorContains(t, err, "unknown")
}
