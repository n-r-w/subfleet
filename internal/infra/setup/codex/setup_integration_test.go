//go:build integration

package codex

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/pelletier/go-toml/v2"
	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/n-r-w/subfleet/internal/config/env"
	"github.com/n-r-w/subfleet/internal/config/fields"
	setupctrl "github.com/n-r-w/subfleet/internal/controller/setup"
	"github.com/n-r-w/subfleet/internal/domain/client"
	codexconfig "github.com/n-r-w/subfleet/internal/infra/codex/config"
	"github.com/n-r-w/subfleet/internal/testutil/testfs"
	codexuc "github.com/n-r-w/subfleet/internal/usecase/setup/codex"
)

// TestCodexSetupInstallIdempotentAndPreservesExisting verifies clean install, preservation, and byte-identical re-run.
func TestCodexSetupInstallIdempotentAndPreservesExisting(t *testing.T) {
	t.Parallel()

	// Arrange existing config.toml with comments/unrelated tables and hooks.json with third-party hooks.
	cfgDir := t.TempDir()
	rpcLog := filepath.Join(t.TempDir(), "rpc.log")
	shim := makeFakeCodexShim(t, fakeCodexOpts{
		rpcLogPath:    rpcLog,
		forbiddenHome: "",
		failWrite:     false,
	})
	ctrl := newTestCodexController(shim)
	binPath := "/usr/local/bin/subfleet"

	existingConfig := `# User Codex config comment
model = "gpt-5"

[projects."/work"]
trust_level = "trusted"
`
	existingHooks := `{
  "extraTop": "preserve",
  "hooks": {
    "SessionStart": [
      {"hooks": [{"type": "command", "command": "echo existing-session", "timeout": 5}]}
    ]
  }
}
`
	require.NoError(t, os.WriteFile(filepath.Join(cfgDir, configFileName), []byte(existingConfig), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(cfgDir, testHooksConfigFileName), []byte(existingHooks), 0o600))

	clientRaw, err := codexconfig.NewConfigDecoder().DecodeClient(fieldsFromYAMLIntegration(t, `
sandbox_mode: workspace-write
approval_policy: on-request
web_search: cached
shell_tool: false
`))
	require.NoError(t, err)

	req := setupctrl.Request{
		URL:        "",
		StateDir:   "",
		Client:     setupctrl.NewClient(client.Codex),
		BinaryPath: binPath,
		ConfigDir:  cfgDir,
		DryRun:     false,
		Uninstall:  false,
		OrchestratorAgent: mo.Some(setupctrl.OrchestratorAgent{
			Name:            "subfleet",
			HasInstructions: true,
			Body:            "Orchestrate \"carefully\" with C:\\path.\nSecond line.",
			ClientSettings:  mo.Some(clientRaw),
		}),
	}

	// Act: first install.
	var out bytes.Buffer
	require.NoError(t, ctrl.Run(t.Context(), req, &out))

	// Assert actions, preserved comments/tables, trusted Subfleet hooks, and valid profile TOML.
	cfgPath := filepath.Join(cfgDir, configFileName)
	hooksPath := filepath.Join(cfgDir, testHooksConfigFileName)
	profPath := filepath.Join(cfgDir, "subfleet.config.toml")
	require.Contains(t, out.String(), "update: "+cfgPath+"\n")
	require.Contains(t, out.String(), "update: "+hooksPath+"\n")
	require.Contains(t, out.String(), "create: "+profPath+"\n")
	require.Equal(t, 1, countRPCCalls(t, rpcLog, "config/batchWrite"))

	cfgBytes1, err := os.ReadFile(cfgPath)
	require.NoError(t, err)
	require.Contains(t, string(cfgBytes1), "# User Codex config comment")
	desiredMCP := codexuc.MCPServerSpec{
		Command:        binPath,
		Args:           []string{"mcp", "--managed-by-hooks"},
		EnvVars:        []string{env.SessionIDEnv},
		ToolTimeoutSec: 3600,
	}
	snap, err := NewStore("").ReadConfigSnapshot(cfgPath, mo.Some(desiredMCP))
	require.NoError(t, err)
	require.True(t, snap.MatchesDesiredMCP)
	require.Len(t, snap.HooksState, 3)
	for key, st := range snap.HooksState {
		require.NotContains(t, key, "/some/project/.codex/hooks.json", "project hook noise must be filtered out")
		require.True(t, st.Enabled)
		require.NotEmpty(t, st.TrustedHash)
	}

	hooksBytes1, err := os.ReadFile(hooksPath)
	require.NoError(t, err)
	require.Contains(t, string(hooksBytes1), `"extraTop": "preserve"`)
	require.Contains(t, string(hooksBytes1), `"echo existing-session"`)
	require.Contains(t, string(hooksBytes1), `"additionalContextLimit": 0`)
	require.Contains(t, string(hooksBytes1), `"matcher": "^mcp__subfleet__"`)
	require.Contains(t, string(hooksBytes1), `"matcher": "^(send_message_to_user_async|request_user_input_async)$"`)
	require.Contains(t, string(hooksBytes1), `hook codex pre-tool`)

	profBytes1, err := os.ReadFile(profPath)
	require.NoError(t, err)
	require.True(t, hasTestProfileOwnershipMarker(profBytes1))
	var parsedProf map[string]any
	require.NoError(t, toml.Unmarshal(profBytes1, &parsedProf))
	require.Equal(t, "workspace-write", parsedProf["sandbox_mode"])
	require.Equal(t, "on-request", parsedProf["approval_policy"])
	require.Equal(t, "cached", parsedProf["web_search"])
	require.NotContains(t, parsedProf, "developer_instructions")
	require.Equal(t, false, parsedProf["agents"].(map[string]any)["enabled"])
	require.Equal(t, false, parsedProf["features"].(map[string]any)["shell_tool"])

	// Act: second install (idempotent re-run).
	out.Reset()
	require.NoError(t, ctrl.Run(t.Context(), req, &out))

	// Assert all three files report unchanged, files are byte-identical, and zero extra batchWrite calls occurred.
	require.Contains(t, out.String(), "unchanged: "+cfgPath+"\n")
	require.Contains(t, out.String(), "unchanged: "+hooksPath+"\n")
	require.Contains(t, out.String(), "unchanged: "+profPath+"\n")
	require.Equal(t, 1, countRPCCalls(t, rpcLog, "config/batchWrite"))

	cfgBytes2, err := os.ReadFile(cfgPath)
	require.NoError(t, err)
	hooksBytes2, err := os.ReadFile(hooksPath)
	require.NoError(t, err)
	profBytes2, err := os.ReadFile(profPath)
	require.NoError(t, err)
	require.Equal(t, cfgBytes1, cfgBytes2)
	require.Equal(t, hooksBytes1, hooksBytes2)
	require.Equal(t, profBytes1, profBytes2)
}

// TestCodexSetupDryRunNeverTouchesConfigDir verifies --dry-run on missing and existing dirs without mutating configDir.
func TestCodexSetupDryRunNeverTouchesConfigDir(t *testing.T) {
	t.Parallel()

	// Arrange a non-existent configDir marked forbidden for the fake codex app-server.
	missingDir := filepath.Join(t.TempDir(), "does-not-exist-codex")
	rpcLog := filepath.Join(t.TempDir(), "rpc-dry.log")
	dryShim := makeFakeCodexShim(t, fakeCodexOpts{
		rpcLogPath:    rpcLog,
		forbiddenHome: missingDir,
		failWrite:     false,
	})
	dryCtrl := newTestCodexController(dryShim)
	binPath := "/usr/local/bin/subfleet"

	// Act: run --dry-run against non-existent configDir.
	var out bytes.Buffer
	require.NoError(t, dryCtrl.Run(t.Context(), setupctrl.Request{
		URL:               "",
		StateDir:          "",
		Client:            setupctrl.NewClient(client.Codex),
		BinaryPath:        binPath,
		ConfigDir:         missingDir,
		DryRun:            true,
		Uninstall:         false,
		OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
	}, &out))

	// Assert planned creations reported, zero batchWrite calls, and missingDir still does not exist.
	require.Contains(t, out.String(), "create: "+filepath.Join(missingDir, configFileName)+" (dry-run)\n")
	require.Contains(t, out.String(), "create: "+filepath.Join(missingDir, testHooksConfigFileName)+" (dry-run)\n")
	require.Contains(t, out.String(), "create: "+filepath.Join(missingDir, "subfleet.config.toml")+" (dry-run)\n")
	require.Equal(t, 0, countRPCCalls(t, rpcLog, "config/batchWrite"))
	_, statErr := os.Stat(missingDir)
	require.ErrorIs(t, statErr, os.ErrNotExist)

	// Arrange an installed existing configDir, then forbid fake codex from accessing it during dry-run.
	existingDir := t.TempDir()
	realShim := makeFakeCodexShim(t, fakeCodexOpts{})
	require.NoError(t, newTestCodexController(realShim).Run(t.Context(), setupctrl.Request{
		URL:               "",
		StateDir:          "",
		Client:            setupctrl.NewClient(client.Codex),
		BinaryPath:        binPath,
		ConfigDir:         existingDir,
		DryRun:            false,
		Uninstall:         false,
		OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
	}, &bytes.Buffer{}))

	existingDryLog := filepath.Join(t.TempDir(), "rpc-existing-dry.log")
	existingDryShim := makeFakeCodexShim(t, fakeCodexOpts{
		rpcLogPath:    existingDryLog,
		forbiddenHome: existingDir,
		failWrite:     false,
	})

	// Act: dry-run against already-installed existingDir with same binary reports unchanged.
	out.Reset()
	require.NoError(t, newTestCodexController(existingDryShim).Run(t.Context(), setupctrl.Request{
		URL:               "",
		StateDir:          "",
		Client:            setupctrl.NewClient(client.Codex),
		BinaryPath:        binPath,
		ConfigDir:         existingDir,
		DryRun:            true,
		Uninstall:         false,
		OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
	}, &out))
	require.Contains(t, out.String(), "unchanged: "+filepath.Join(existingDir, configFileName)+" (dry-run)\n")
	require.Contains(t, out.String(), "unchanged: "+filepath.Join(existingDir, testHooksConfigFileName)+" (dry-run)\n")
	require.Contains(t, out.String(), "unchanged: "+filepath.Join(existingDir, "subfleet.config.toml")+" (dry-run)\n")
	require.Equal(t, 0, countRPCCalls(t, existingDryLog, "config/batchWrite"))

	// Act: dry-run with a new binary path reports update without touching files.
	out.Reset()
	require.NoError(t, newTestCodexController(existingDryShim).Run(t.Context(), setupctrl.Request{
		URL:               "",
		StateDir:          "",
		Client:            setupctrl.NewClient(client.Codex),
		BinaryPath:        "/opt/upgraded/subfleet",
		ConfigDir:         existingDir,
		DryRun:            true,
		Uninstall:         false,
		OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
	}, &out))
	require.Contains(t, out.String(), "update: "+filepath.Join(existingDir, configFileName)+" (dry-run)\n")
	require.Contains(t, out.String(), "update: "+filepath.Join(existingDir, testHooksConfigFileName)+" (dry-run)\n")
	require.Contains(t, out.String(), "unchanged: "+filepath.Join(existingDir, "subfleet.config.toml")+" (dry-run)\n")
	require.Equal(t, 0, countRPCCalls(t, existingDryLog, "config/batchWrite"))
}

// TestCodexSetupUninstallReKeyCollisionAndShortCircuit verifies uninstall, re-keying, restore, and short-circuit.
func TestCodexSetupUninstallReKeyCollisionAndShortCircuit(t *testing.T) {
	t.Parallel()

	// Arrange configDir with Subfleet at index 0 followed by third-party A (enabled) and B (disabled),
	// plus two managed profiles (current + renamed) and one foreign *.config.toml.
	cfgDir := t.TempDir()
	canonDir := evalSymlinksOrClean(cfgDir)
	canonHooks := filepath.Join(canonDir, testHooksConfigFileName)
	binPath := "/usr/local/bin/subfleet"

	hooksJSON := fmt.Sprintf(`{
  "hooks": {
    "SessionStart": [
      {"hooks": [{
        "type": "command",
        "command": "%s hook codex session-start --managed-by-hooks",
        "timeout": 10,
        "additionalContextLimit": 0
      }]},
      {"hooks": [{"type": "command", "command": "echo third-party-A", "timeout": 5}]},
      {"hooks": [{"type": "command", "command": "echo third-party-B", "timeout": 5}]}
    ],
    "PostToolUse": [
      {
        "matcher": "^mcp__subfleet__",
        "hooks": [{"type": "command", "command": "%s hook codex post-tool", "timeout": 10}]
      }
    ],
    "PreToolUse": [
      {
        "matcher": "^(send_message_to_user_async|request_user_input_async)$",
        "hooks": [{"type": "command", "command": "%s hook codex pre-tool", "timeout": 10}]
      },
      {
        "matcher": "Bash",
        "hooks": [{"type": "command", "command": "echo third-party-pre", "timeout": 5}]
      }
    ]
  }
}
`, binPath, binPath, binPath)
	require.NoError(t, os.WriteFile(filepath.Join(cfgDir, testHooksConfigFileName), []byte(hooksJSON), 0o600))

	hashSubSS := fakeHookHash("session_start", "", binPath+" hook codex session-start --managed-by-hooks")
	hashA := fakeHookHash("session_start", "", "echo third-party-A")
	hashB := fakeHookHash("session_start", "", "echo third-party-B")
	hashSubPT := fakeHookHash("post_tool_use", "^mcp__subfleet__", binPath+" hook codex post-tool")
	hashSubPre := fakeHookHash(
		"pre_tool_use",
		"^(send_message_to_user_async|request_user_input_async)$",
		binPath+" hook codex pre-tool",
	)
	hashPreOther := fakeHookHash("pre_tool_use", "Bash", "echo third-party-pre")

	k0 := canonHooks + ":session_start:0:0"
	k1 := canonHooks + ":session_start:1:0"
	k2 := canonHooks + ":session_start:2:0"
	kPT := canonHooks + ":post_tool_use:0:0"
	kPre0 := canonHooks + ":pre_tool_use:0:0"
	kPre1 := canonHooks + ":pre_tool_use:1:0"

	configTOML := fmt.Sprintf(`# Keep this comment
model = "gpt-5"

[mcp_servers.subfleet]
command = %q
args = ["mcp", "--managed-by-hooks"]
env_vars = ["SUBFLEET_SESSION_ID"]
tool_timeout_sec = 3600

[hooks.state.%q]
enabled = true
trusted_hash = %q

[hooks.state.%q]
enabled = true
trusted_hash = %q

[hooks.state.%q]
enabled = false
trusted_hash = %q

[hooks.state.%q]
enabled = true
trusted_hash = %q

[hooks.state.%q]
enabled = true
trusted_hash = %q

[hooks.state.%q]
enabled = true
trusted_hash = %q
`, binPath, k0, hashSubSS, k1, hashA, k2, hashB, kPT, hashSubPT, kPre0, hashSubPre, kPre1, hashPreOther)
	require.NoError(t, os.WriteFile(filepath.Join(cfgDir, configFileName), []byte(configTOML), 0o600))

	managed1 := filepath.Join(cfgDir, "subfleet.config.toml")
	managed2 := filepath.Join(cfgDir, "renamed-old.config.toml")
	foreignProf := filepath.Join(cfgDir, "custom.config.toml")
	require.NoError(
		t,
		os.WriteFile(managed1, []byte(testIntegrationProfileMarker+"\n[agents]\nenabled = false\n"), 0o600),
	)
	require.NoError(
		t,
		os.WriteFile(managed2, []byte(testIntegrationProfileMarker+"\n[agents]\nenabled = false\n"), 0o600),
	)
	require.NoError(t, os.WriteFile(foreignProf, []byte("# User custom profile\nmodel = \"gpt-5\"\n"), 0o600))

	// Act & Assert --uninstall --dry-run never touches configDir.
	dryShim := makeFakeCodexShim(t, fakeCodexOpts{
		rpcLogPath:    "",
		forbiddenHome: cfgDir,
		failWrite:     false,
	})
	var out bytes.Buffer
	require.NoError(t, newTestCodexController(dryShim).Run(t.Context(), setupctrl.Request{
		URL:               "",
		StateDir:          "",
		Client:            setupctrl.NewClient(client.Codex),
		BinaryPath:        "",
		ConfigDir:         cfgDir,
		DryRun:            true,
		Uninstall:         true,
		OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
	}, &out))
	require.Contains(t, out.String(), "update: "+filepath.Join(cfgDir, configFileName)+" (dry-run)\n")
	require.Contains(t, out.String(), "update: "+filepath.Join(cfgDir, testHooksConfigFileName)+" (dry-run)\n")
	require.Contains(t, out.String(), "remove: "+managed1+" (dry-run)\n")
	require.Contains(t, out.String(), "remove: "+managed2+" (dry-run)\n")
	require.NotContains(t, out.String(), foreignProf)

	// Act & Assert best-effort hooks.json restore when config/batchWrite fails during uninstall.
	failShim := makeFakeCodexShim(t, fakeCodexOpts{
		rpcLogPath:    "",
		forbiddenHome: "",
		failWrite:     true,
	})
	err := newTestCodexController(failShim).Run(t.Context(), setupctrl.Request{
		URL:               "",
		StateDir:          "",
		Client:            setupctrl.NewClient(client.Codex),
		BinaryPath:        "",
		ConfigDir:         cfgDir,
		DryRun:            false,
		Uninstall:         true,
		OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
	}, &bytes.Buffer{})
	require.ErrorContains(t, err, "simulated batchWrite failure")
	restoredHooks, err := os.ReadFile(filepath.Join(cfgDir, testHooksConfigFileName))
	require.NoError(t, err)
	require.True(t, bytes.Equal([]byte(hooksJSON), restoredHooks))
	_, statErr := os.Stat(managed1)
	require.NoError(t, statErr, "managed profile must remain intact when batchWrite fails")

	// Act: real uninstall succeeds, re-keys A (k1->k0) and B (k2->k1), deletes k2 and kPT, removes managed profiles.
	realShim := makeFakeCodexShim(t, fakeCodexOpts{})
	out.Reset()
	require.NoError(t, newTestCodexController(realShim).Run(t.Context(), setupctrl.Request{
		URL:               "",
		StateDir:          "",
		Client:            setupctrl.NewClient(client.Codex),
		BinaryPath:        "",
		ConfigDir:         cfgDir,
		DryRun:            false,
		Uninstall:         true,
		OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
	}, &out))

	// Assert config.toml has no mcp_servers.subfleet, comment preserved, A at k0 (enabled=true), B at k1 (enabled=false).
	finalCfgRaw, err := os.ReadFile(filepath.Join(cfgDir, configFileName))
	require.NoError(t, err)
	require.Contains(t, string(finalCfgRaw), "# Keep this comment")
	snap, err := NewStore("").ReadConfigSnapshot(
		filepath.Join(cfgDir, configFileName),
		mo.None[codexuc.MCPServerSpec](),
	)
	require.NoError(t, err)
	require.False(t, snap.HasMCP)
	require.Len(t, snap.HooksState, 3)
	require.True(t, snap.HooksState[k0].Enabled)
	require.Equal(t, hashA, snap.HooksState[k0].TrustedHash)
	require.False(t, snap.HooksState[k1].Enabled)
	require.Equal(t, hashB, snap.HooksState[k1].TrustedHash)
	require.True(t, snap.HooksState[kPre0].Enabled)
	require.Equal(t, hashPreOther, snap.HooksState[kPre0].TrustedHash)
	require.NotContains(t, snap.HooksState, k2)
	require.NotContains(t, snap.HooksState, kPT)
	require.NotContains(t, snap.HooksState, kPre1)

	// Assert managed profiles were removed and foreign profile was preserved.
	_, err = os.Stat(managed1)
	require.ErrorIs(t, err, os.ErrNotExist)
	_, err = os.Stat(managed2)
	require.ErrorIs(t, err, os.ErrNotExist)
	_, err = os.Stat(foreignProf)
	require.NoError(t, err)

	// Act & Assert short-circuit when already clean AND when configDir does not exist (using invalid codex binary).
	deadCtrl := newTestCodexController("/nonexistent/codex-must-not-run")
	out.Reset()
	require.NoError(t, deadCtrl.Run(t.Context(), setupctrl.Request{
		URL:               "",
		StateDir:          "",
		Client:            setupctrl.NewClient(client.Codex),
		BinaryPath:        "",
		ConfigDir:         cfgDir,
		DryRun:            false,
		Uninstall:         true,
		OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
	}, &out))
	require.Contains(t, out.String(), "unchanged: "+filepath.Join(cfgDir, configFileName)+"\n")
	require.Contains(t, out.String(), "unchanged: "+filepath.Join(cfgDir, testHooksConfigFileName)+"\n")

	missingDir := filepath.Join(t.TempDir(), "absent-codex")
	out.Reset()
	require.NoError(t, deadCtrl.Run(t.Context(), setupctrl.Request{
		URL:               "",
		StateDir:          "",
		Client:            setupctrl.NewClient(client.Codex),
		BinaryPath:        "",
		ConfigDir:         missingDir,
		DryRun:            false,
		Uninstall:         true,
		OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
	}, &out))
	require.Contains(t, out.String(), "unchanged: "+filepath.Join(missingDir, configFileName)+"\n")
}

// TestCodexSetupPreflightProtection verifies foreign profiles, symlinks, and invalid names fail before touching files.
func TestCodexSetupPreflightProtection(t *testing.T) {
	t.Parallel()

	// Use an invalid codex binary to prove pre-flight rejects locally before spawning codex app-server.
	deadCtrl := newTestCodexController("/nonexistent/codex-must-not-run")
	binPath := "/usr/local/bin/subfleet"

	t.Run("foreign profile without ownership marker fails install and uninstall", func(t *testing.T) {
		t.Parallel()

		// Arrange a foreign profile file without the Subfleet ownership marker.
		cfgDir := t.TempDir()
		foreignPath := filepath.Join(cfgDir, "subfleet.config.toml")
		require.NoError(t, os.WriteFile(foreignPath, []byte("model = \"gpt-5\"\n"), 0o600))

		// Act & Assert install and uninstall reject the foreign profile in both dry-run and real mode.
		for _, dryRun := range []bool{true, false} {
			err := deadCtrl.Run(t.Context(), setupctrl.Request{
				URL:               "",
				StateDir:          "",
				Client:            setupctrl.NewClient(client.Codex),
				BinaryPath:        binPath,
				ConfigDir:         cfgDir,
				DryRun:            dryRun,
				Uninstall:         false,
				OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
			}, &bytes.Buffer{})
			require.ErrorContains(t, err, foreignPath)

			err = deadCtrl.Run(t.Context(), setupctrl.Request{
				URL:               "",
				StateDir:          "",
				Client:            setupctrl.NewClient(client.Codex),
				BinaryPath:        "",
				ConfigDir:         cfgDir,
				DryRun:            dryRun,
				Uninstall:         true,
				OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
			}, &bytes.Buffer{})
			require.ErrorContains(t, err, foreignPath)
		}

		// Assert config.toml and hooks.json were never created.
		_, err := os.Stat(filepath.Join(cfgDir, configFileName))
		require.ErrorIs(t, err, os.ErrNotExist)
		_, err = os.Stat(filepath.Join(cfgDir, testHooksConfigFileName))
		require.ErrorIs(t, err, os.ErrNotExist)
	})

	t.Run("symlink profile target fails pre-flight", func(t *testing.T) {
		t.Parallel()

		// Arrange a symlink at subfleet.config.toml pointing to a marked file outside configDir.
		cfgDir := t.TempDir()
		target := filepath.Join(t.TempDir(), "real.toml")
		require.NoError(
			t,
			os.WriteFile(target, []byte(testIntegrationProfileMarker+"\n[agents]\nenabled = false\n"), 0o600),
		)
		linkPath := filepath.Join(cfgDir, "subfleet.config.toml")
		require.NoError(t, os.Symlink(target, linkPath))

		// Act & Assert install rejects the symlink before spawning codex.
		err := deadCtrl.Run(t.Context(), setupctrl.Request{
			URL:               "",
			StateDir:          "",
			Client:            setupctrl.NewClient(client.Codex),
			BinaryPath:        binPath,
			ConfigDir:         cfgDir,
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
		}, &bytes.Buffer{})
		require.ErrorContains(t, err, "not a regular file")
	})

	t.Run("invalid codex profile name fails pre-flight in dry-run and real mode", func(t *testing.T) {
		t.Parallel()

		// Arrange an empty configDir and an invalid Codex profile name containing a dot.
		cfgDir := t.TempDir()
		// Act & Assert install rejects the invalid profile name in both dry-run and real mode.
		for _, dryRun := range []bool{true, false} {
			err := deadCtrl.Run(t.Context(), setupctrl.Request{
				URL:        "",
				StateDir:   "",
				Client:     setupctrl.NewClient(client.Codex),
				BinaryPath: binPath,
				ConfigDir:  cfgDir,
				DryRun:     dryRun,
				Uninstall:  false,
				OrchestratorAgent: mo.Some(setupctrl.OrchestratorAgent{
					Name:            "my.agent",
					HasInstructions: false,
					Body:            "",
					ClientSettings:  mo.None[[]byte](),
				}),
			}, &bytes.Buffer{})
			require.ErrorContains(t, err, "my.agent")
		}
	})
}

// TestResolveConfigDirPrecedence verifies --config-dir, $CODEX_HOME, and ~/.codex resolution with ~/ expansion.
func TestResolveConfigDirPrecedence(t *testing.T) {
	home, err := os.UserHomeDir()
	require.NoError(t, err)

	// Arrange $CODEX_HOME with ~/ prefix injected through Store constructor.
	t.Setenv(HomeEnvVar, "~/custom-codex")
	storeWithEnv := NewStore(os.Getenv(HomeEnvVar))

	// Act & Assert explicit --config-dir overrides $CODEX_HOME and expands ~/.
	got, err := storeWithEnv.ResolveConfigDir("~/override-codex")
	require.NoError(t, err)
	require.Equal(t, filepath.Join(home, "override-codex"), got)

	// Act & Assert $CODEX_HOME is used when --config-dir is empty.
	got, err = storeWithEnv.ResolveConfigDir("")
	require.NoError(t, err)
	require.Equal(t, filepath.Join(home, "custom-codex"), got)

	// Act & Assert ~/.codex is used when both --config-dir and $CODEX_HOME are empty.
	t.Setenv(HomeEnvVar, "")
	storeWithoutEnv := NewStore(os.Getenv(HomeEnvVar))
	got, err = storeWithoutEnv.ResolveConfigDir("")
	require.NoError(t, err)
	require.Equal(t, filepath.Join(home, defaultConfigRelDir), got)

	// Act & Assert bare "~" expands to home directory.
	got, err = storeWithoutEnv.ResolveConfigDir("~")
	require.NoError(t, err)
	require.Equal(t, home, got)
}

// TestCodexSetupEdgeCases verifies duplicate collapse, hooks-only uninstall dry-run, profile-only uninstall, & errors.
func TestCodexSetupEdgeCases(t *testing.T) {
	t.Parallel()

	t.Run(
		"install collapses duplicate subfleet hooks and cleans stale hooks.state in dry-run and real run",
		func(t *testing.T) {
			t.Parallel()

			// Arrange configDir with duplicate Subfleet SessionStart entries both trusted in config.toml.
			cfgDir := t.TempDir()
			canonHooks := filepath.Join(evalSymlinksOrClean(cfgDir), testHooksConfigFileName)
			binPath := "/usr/local/bin/subfleet"
			dupHooks := fmt.Sprintf(`{
  "hooks": {
    "SessionStart": [
      {"hooks": [{
        "type": "command",
        "command": "%s hook codex session-start --managed-by-hooks",
        "timeout": 10,
        "additionalContextLimit": 0
      }]},
      {"hooks": [{
        "type": "command",
        "command": "/old/subfleet hook codex session-start --managed-by-hooks",
        "timeout": 10
      }]}
    ],
    "PostToolUse": [
      {
        "matcher": "^mcp__subfleet__",
        "hooks": [{"type": "command", "command": "%s hook codex post-tool", "timeout": 10}]
      }
    ]
  }
}
`, binPath, binPath)
			require.NoError(t, os.WriteFile(filepath.Join(cfgDir, testHooksConfigFileName), []byte(dupHooks), 0o600))

			k0 := canonHooks + ":session_start:0:0"
			kDup := canonHooks + ":session_start:1:0"
			kPT := canonHooks + ":post_tool_use:0:0"
			h0 := fakeHookHash("session_start", "", binPath+" hook codex session-start --managed-by-hooks")
			hDup := fakeHookHash("session_start", "", "/old/subfleet hook codex session-start --managed-by-hooks")
			hPT := fakeHookHash("post_tool_use", "^mcp__subfleet__", binPath+" hook codex post-tool")
			cfgTOML := fmt.Sprintf(`[mcp_servers.subfleet]
command = %q
args = ["mcp", "--managed-by-hooks"]
env_vars = ["SUBFLEET_SESSION_ID"]
tool_timeout_sec = 3600

[hooks.state.%q]
enabled = true
trusted_hash = %q

[hooks.state.%q]
enabled = true
trusted_hash = %q

[hooks.state.%q]
enabled = true
trusted_hash = %q
`, binPath, k0, h0, kDup, hDup, kPT, hPT)
			require.NoError(t, os.WriteFile(filepath.Join(cfgDir, configFileName), []byte(cfgTOML), 0o600))

			shim := makeFakeCodexShim(t, fakeCodexOpts{})
			ctrl := newTestCodexController(shim)

			// Act: dry-run detects stale key cleanup without touching configDir.
			var dryOut bytes.Buffer
			require.NoError(t, ctrl.Run(t.Context(), setupctrl.Request{
				URL:               "",
				StateDir:          "",
				Client:            setupctrl.NewClient(client.Codex),
				BinaryPath:        binPath,
				ConfigDir:         cfgDir,
				DryRun:            true,
				Uninstall:         false,
				OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
			}, &dryOut))
			require.Contains(t, dryOut.String(), "update: "+filepath.Join(cfgDir, configFileName)+" (dry-run)\n")

			// Act: real install collapses duplicate hook and deletes stale kDup from config.toml.
			require.NoError(t, ctrl.Run(t.Context(), setupctrl.Request{
				URL:               "",
				StateDir:          "",
				Client:            setupctrl.NewClient(client.Codex),
				BinaryPath:        binPath,
				ConfigDir:         cfgDir,
				DryRun:            false,
				Uninstall:         false,
				OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
			}, &bytes.Buffer{}))

			snap, err := NewStore("").ReadConfigSnapshot(
				filepath.Join(cfgDir, configFileName),
				mo.None[codexuc.MCPServerSpec](),
			)
			require.NoError(t, err)
			require.Contains(t, snap.HooksState, k0)
			require.Contains(t, snap.HooksState, kPT)
			require.Contains(t, snap.HooksState, canonHooks+":pre_tool_use:0:0")
			require.NotContains(t, snap.HooksState, kDup)
		},
	)

	t.Run(
		"install re-keys shifted third-party hooks.state entries across mixed and duplicate groups and survives uninstall",
		func(t *testing.T) {
			t.Parallel()

			// Arrange duplicate SessionStart Subfleet groups ahead of a trusted third-party hook
			// and a mixed PreToolUse group [Subfleet, disabled third-party].
			cfgDir := t.TempDir()
			canonHooks := filepath.Join(evalSymlinksOrClean(cfgDir), testHooksConfigFileName)
			binPath := "/usr/local/bin/subfleet"
			initialHooks := fmt.Sprintf(`{
  "hooks": {
    "SessionStart": [
      {"hooks": [{
        "type": "command",
        "command": "%s hook codex session-start --managed-by-hooks",
        "timeout": 10,
        "additionalContextLimit": 0
      }]},
      {"hooks": [{
        "type": "command",
        "command": "/old/subfleet hook codex session-start --managed-by-hooks",
        "timeout": 10
      }]},
      {"hooks": [{"type": "command", "command": "echo third-party-ss", "timeout": 5}]}
    ],
    "PostToolUse": [
      {
        "matcher": "^mcp__subfleet__",
        "hooks": [{"type": "command", "command": "%s hook codex post-tool", "timeout": 10}]
      }
    ],
    "PreToolUse": [
      {
        "matcher": "Bash",
        "hooks": [
          {"type": "command", "command": "%s hook codex pre-tool", "timeout": 10},
          {"type": "command", "command": "echo third-party-pre", "timeout": 5}
        ]
      }
    ]
  }
}
`, binPath, binPath, binPath)
			require.NoError(
				t,
				os.WriteFile(filepath.Join(cfgDir, testHooksConfigFileName), []byte(initialHooks), 0o600),
			)

			kSS0 := canonHooks + ":session_start:0:0"
			kSS1 := canonHooks + ":session_start:1:0"
			kSS2 := canonHooks + ":session_start:2:0"
			kPT0 := canonHooks + ":post_tool_use:0:0"
			kPre00 := canonHooks + ":pre_tool_use:0:0"
			kPre01 := canonHooks + ":pre_tool_use:0:1"
			kPre10 := canonHooks + ":pre_tool_use:1:0"

			hSS0 := fakeHookHash("session_start", "", binPath+" hook codex session-start --managed-by-hooks")
			hSS1 := fakeHookHash("session_start", "", "/old/subfleet hook codex session-start --managed-by-hooks")
			hSSOther := fakeHookHash("session_start", "", "echo third-party-ss")
			hPT0 := fakeHookHash("post_tool_use", "^mcp__subfleet__", binPath+" hook codex post-tool")
			hPreSubOld := fakeHookHash("pre_tool_use", "Bash", binPath+" hook codex pre-tool")
			hPreOther := fakeHookHash("pre_tool_use", "Bash", "echo third-party-pre")

			cfgTOML := fmt.Sprintf(`[mcp_servers.subfleet]
command = %q
args = ["mcp", "--managed-by-hooks"]
env_vars = ["SUBFLEET_SESSION_ID"]
tool_timeout_sec = 3600

[hooks.state.%q]
enabled = true
trusted_hash = %q

[hooks.state.%q]
enabled = true
trusted_hash = %q

[hooks.state.%q]
enabled = true
trusted_hash = %q

[hooks.state.%q]
enabled = true
trusted_hash = %q

[hooks.state.%q]
enabled = true
trusted_hash = %q

[hooks.state.%q]
enabled = false
trusted_hash = %q
`, binPath, kSS0, hSS0, kSS1, hSS1, kSS2, hSSOther, kPT0, hPT0, kPre00, hPreSubOld, kPre01, hPreOther)
			require.NoError(t, os.WriteFile(filepath.Join(cfgDir, configFileName), []byte(cfgTOML), 0o600))

			// Act: dry-run detects config.toml update without mutating configDir.
			dryShim := makeFakeCodexShim(t, fakeCodexOpts{
				rpcLogPath:    "",
				forbiddenHome: cfgDir,
				failWrite:     false,
			})
			var dryOut bytes.Buffer
			require.NoError(t, newTestCodexController(dryShim).Run(t.Context(), setupctrl.Request{
				URL:               "",
				StateDir:          "",
				Client:            setupctrl.NewClient(client.Codex),
				BinaryPath:        binPath,
				ConfigDir:         cfgDir,
				DryRun:            true,
				Uninstall:         false,
				OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
			}, &dryOut))
			require.Contains(t, dryOut.String(), "update: "+filepath.Join(cfgDir, configFileName)+" (dry-run)\n")

			// Act: live install compacts both groups and re-keys shifted third-party state.
			ctrl := newTestCodexController(makeFakeCodexShim(t, fakeCodexOpts{}))
			require.NoError(t, ctrl.Run(t.Context(), setupctrl.Request{
				URL:               "",
				StateDir:          "",
				Client:            setupctrl.NewClient(client.Codex),
				BinaryPath:        binPath,
				ConfigDir:         cfgDir,
				DryRun:            false,
				Uninstall:         false,
				OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
			}, &bytes.Buffer{}))

			// Assert third-party SessionStart moved 2:0 -> 1:0, third-party PreToolUse moved 0:1 -> 0:0 (disabled),
			// Subfleet PreToolUse is trusted at 1:0, and stale keys kSS2 and kPre01 are gone.
			snap, err := NewStore("").ReadConfigSnapshot(
				filepath.Join(cfgDir, configFileName),
				mo.None[codexuc.MCPServerSpec](),
			)
			require.NoError(t, err)
			require.Len(t, snap.HooksState, 5)
			require.True(t, snap.HooksState[kSS0].Enabled)
			require.Equal(t, hSS0, snap.HooksState[kSS0].TrustedHash)
			require.True(t, snap.HooksState[kSS1].Enabled)
			require.Equal(t, hSSOther, snap.HooksState[kSS1].TrustedHash)
			require.NotContains(t, snap.HooksState, kSS2)
			require.True(t, snap.HooksState[kPT0].Enabled)
			require.False(t, snap.HooksState[kPre00].Enabled)
			require.Equal(t, hPreOther, snap.HooksState[kPre00].TrustedHash)
			require.NotContains(t, snap.HooksState, kPre01)
			require.True(t, snap.HooksState[kPre10].Enabled)
			require.Equal(
				t,
				fakeHookHash(
					"pre_tool_use",
					"^(send_message_to_user_async|request_user_input_async)$",
					binPath+" hook codex pre-tool",
				),
				snap.HooksState[kPre10].TrustedHash,
			)

			// Act & Assert second install is a no-op across all targets.
			var rerunOut bytes.Buffer
			require.NoError(t, ctrl.Run(t.Context(), setupctrl.Request{
				URL:               "",
				StateDir:          "",
				Client:            setupctrl.NewClient(client.Codex),
				BinaryPath:        binPath,
				ConfigDir:         cfgDir,
				DryRun:            false,
				Uninstall:         false,
				OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
			}, &rerunOut))
			require.Contains(t, rerunOut.String(), "unchanged: "+filepath.Join(cfgDir, configFileName)+"\n")
			require.Contains(t, rerunOut.String(), "unchanged: "+filepath.Join(cfgDir, testHooksConfigFileName)+"\n")

			// Act & Assert uninstall removes Subfleet hooks and preserves both third-party states cleanly.
			require.NoError(t, ctrl.Run(t.Context(), setupctrl.Request{
				URL:               "",
				StateDir:          "",
				Client:            setupctrl.NewClient(client.Codex),
				BinaryPath:        "",
				ConfigDir:         cfgDir,
				DryRun:            false,
				Uninstall:         true,
				OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
			}, &bytes.Buffer{}))

			afterUninstall, err := NewStore("").ReadConfigSnapshot(
				filepath.Join(cfgDir, configFileName),
				mo.None[codexuc.MCPServerSpec](),
			)
			require.NoError(t, err)
			require.Len(t, afterUninstall.HooksState, 2)
			require.True(t, afterUninstall.HooksState[kSS0].Enabled)
			require.Equal(t, hSSOther, afterUninstall.HooksState[kSS0].TrustedHash)
			require.False(t, afterUninstall.HooksState[kPre00].Enabled)
			require.Equal(t, hPreOther, afterUninstall.HooksState[kPre00].TrustedHash)
		},
	)

	t.Run("uninstall dry-run checks hooks.state when mcp_servers.subfleet is absent", func(t *testing.T) {
		t.Parallel()

		// Arrange configDir with hooks.json and [hooks.state] only (no mcp_servers.subfleet, no profile).
		cfgDir := t.TempDir()
		canonHooks := filepath.Join(evalSymlinksOrClean(cfgDir), testHooksConfigFileName)
		hooksJSON := `{
  "hooks": {
    "SessionStart": [
      {"hooks": [{
        "type": "command",
        "command": "/bin/subfleet hook codex session-start --managed-by-hooks",
        "timeout": 10
      }]}
    ]
  }
}
`
		require.NoError(t, os.WriteFile(filepath.Join(cfgDir, testHooksConfigFileName), []byte(hooksJSON), 0o600))
		k0 := canonHooks + ":session_start:0:0"
		cfgTOML := fmt.Sprintf("[hooks.state.%q]\nenabled = true\ntrusted_hash = \"sha256:abc\"\n", k0)
		require.NoError(t, os.WriteFile(filepath.Join(cfgDir, configFileName), []byte(cfgTOML), 0o600))

		// Act: run --uninstall --dry-run without accessing configDir.
		dryShim := makeFakeCodexShim(t, fakeCodexOpts{
			rpcLogPath:    "",
			forbiddenHome: cfgDir,
			failWrite:     false,
		})
		var out bytes.Buffer
		require.NoError(t, newTestCodexController(dryShim).Run(t.Context(), setupctrl.Request{
			URL:               "",
			StateDir:          "",
			Client:            setupctrl.NewClient(client.Codex),
			BinaryPath:        "",
			ConfigDir:         cfgDir,
			DryRun:            true,
			Uninstall:         true,
			OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
		}, &out))

		// Assert dry-run detects config.toml update via hooks.state inspection and unchanged profile target.
		require.Contains(t, out.String(), "update: "+filepath.Join(cfgDir, configFileName)+" (dry-run)\n")
		require.Contains(t, out.String(), "update: "+filepath.Join(cfgDir, testHooksConfigFileName)+" (dry-run)\n")
		require.Contains(t, out.String(), "unchanged: "+filepath.Join(cfgDir, "subfleet.config.toml")+" (dry-run)\n")
	})

	t.Run(
		"uninstall removes hooks.json and profile without spawning codex when config.toml has no subfleet state",
		func(t *testing.T) {
			t.Parallel()

			// Arrange hooks.json and managed profile with no config.toml.
			cfgDir := t.TempDir()
			hooksPath := filepath.Join(cfgDir, testHooksConfigFileName)
			profPath := filepath.Join(cfgDir, "subfleet.config.toml")
			hooksContent := `{"hooks":{"PostToolUse":[{"matcher":"^mcp__subfleet__",` +
				`"hooks":[{"type":"command","command":"/bin/subfleet hook codex post-tool","timeout":10}]}]}}`
			require.NoError(t, os.WriteFile(hooksPath, []byte(hooksContent), 0o600))
			require.NoError(
				t,
				os.WriteFile(profPath, []byte(testIntegrationProfileMarker+"\n[agents]\nenabled = false\n"), 0o600),
			)

			// Act: uninstall succeeds even with invalid codex binary because config.toml needs zero RPC edits.
			var out bytes.Buffer
			require.NoError(t, newTestCodexController("/nonexistent/codex").Run(t.Context(), setupctrl.Request{
				URL:               "",
				StateDir:          "",
				Client:            setupctrl.NewClient(client.Codex),
				BinaryPath:        "",
				ConfigDir:         cfgDir,
				DryRun:            false,
				Uninstall:         true,
				OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
			}, &out))
			require.Contains(t, out.String(), "unchanged: "+filepath.Join(cfgDir, configFileName)+"\n")
			require.Contains(t, out.String(), "update: "+hooksPath+"\n")
			require.Contains(t, out.String(), "remove: "+profPath+"\n")
		},
	)

	t.Run("rejects empty binary path, invalid TOML, and invalid hooks JSON before spawning codex", func(t *testing.T) {
		t.Parallel()

		// Arrange a controller pointing to a nonexistent codex binary.
		deadCtrl := newTestCodexController("/nonexistent/codex")
		// Act & Assert empty binary path fails before spawning codex.
		require.ErrorContains(t, deadCtrl.Run(t.Context(), setupctrl.Request{
			URL:               "",
			StateDir:          "",
			Client:            setupctrl.NewClient(client.Codex),
			BinaryPath:        "",
			ConfigDir:         t.TempDir(),
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
		}, &bytes.Buffer{}), "binary path")

		// Arrange a configDir with invalid config.toml syntax.
		badTOMLDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(badTOMLDir, configFileName), []byte("[[[broken toml"), 0o600))
		// Act & Assert install fails with a TOML parse error before spawning codex.
		require.ErrorContains(t, deadCtrl.Run(t.Context(), setupctrl.Request{
			URL:               "",
			StateDir:          "",
			Client:            setupctrl.NewClient(client.Codex),
			BinaryPath:        "/bin/subfleet",
			ConfigDir:         badTOMLDir,
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
		}, &bytes.Buffer{}), "parse TOML")

		// Arrange a configDir with invalid hooks.json syntax.
		badJSONDir := t.TempDir()
		require.NoError(
			t,
			os.WriteFile(filepath.Join(badJSONDir, testHooksConfigFileName), []byte("{broken json"), 0o600),
		)
		// Act & Assert install fails with a JSON parse error before spawning codex.
		require.ErrorContains(t, deadCtrl.Run(t.Context(), setupctrl.Request{
			URL:               "",
			StateDir:          "",
			Client:            setupctrl.NewClient(client.Codex),
			BinaryPath:        "/bin/subfleet",
			ConfigDir:         badJSONDir,
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
		}, &bytes.Buffer{}), "parse JSON")
	})

	t.Run("surfaces codex app-server stderr on premature EOF and handles empty config.toml", func(t *testing.T) {
		t.Parallel()

		// Arrange a fake codex binary that prints to stderr and exits immediately before responding.
		dir := t.TempDir()
		eofBin := filepath.Join(dir, "codex-eof")
		require.NoError(
			t,
			testfs.WriteExecutable(eofBin, []byte("#!/bin/sh\necho 'boom on stderr' >&2\nexit 1\n")),
		)

		cfgDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(cfgDir, configFileName), []byte("   \n"), 0o600))

		// Act & Assert initialize fails with stderr included in the error message.
		err := newTestCodexController(eofBin).Run(t.Context(), setupctrl.Request{
			URL:               "",
			StateDir:          "",
			Client:            setupctrl.NewClient(client.Codex),
			BinaryPath:        "/bin/subfleet",
			ConfigDir:         cfgDir,
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[setupctrl.OrchestratorAgent](),
		}, &bytes.Buffer{})
		require.ErrorContains(t, err, "boom on stderr")
	})
}

func fieldsFromYAMLIntegration(t *testing.T, raw string) fields.Fields {
	t.Helper()
	var doc map[string]yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte(raw), &doc))
	return fields.New(t.TempDir(), doc)
}
