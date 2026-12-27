//go:build integration

package claude

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	setupuc "github.com/n-r-w/subfleet/internal/usecase/setup"
	claudeuc "github.com/n-r-w/subfleet/internal/usecase/setup/claude"
)

// TestClaudeSetupPathResolution verifies default HOME layout, CLAUDE_CONFIG_DIR override
// (including pointing to $HOME/.claude), and --config-dir precedence over CLAUDE_CONFIG_DIR.
func TestClaudeSetupPathResolution(t *testing.T) {
	// Arrange an isolated HOME directory.
	home := t.TempDir()
	t.Setenv("HOME", home)

	// Act & Assert default layout (no --config-dir, empty CLAUDE_CONFIG_DIR) places .claude.json in $HOME
	// and settings.json + agents/ under $HOME/.claude.
	defaultPaths, err := NewStore("").ResolvePaths("")
	require.NoError(t, err)
	require.Equal(t, claudeuc.ResolvedPaths{
		ConfigDir:     filepath.Join(home, ".claude"),
		MCPConfigPath: filepath.Join(home, ".claude.json"),
		SettingsPath:  filepath.Join(home, ".claude", "settings.json"),
		AgentsDir:     filepath.Join(home, ".claude", "agents"),
	}, defaultPaths)

	// Act & Assert CLAUDE_CONFIG_DIR=$HOME/.claude places .claude.json inside $HOME/.claude.
	homeClaude := filepath.Join(home, ".claude")
	envSameAsDefault, err := NewStore(homeClaude).ResolvePaths("")
	require.NoError(t, err)
	require.Equal(t, claudeuc.ResolvedPaths{
		ConfigDir:     homeClaude,
		MCPConfigPath: filepath.Join(homeClaude, ".claude.json"),
		SettingsPath:  filepath.Join(homeClaude, "settings.json"),
		AgentsDir:     filepath.Join(homeClaude, "agents"),
	}, envSameAsDefault)

	// Act & Assert --config-dir takes precedence over CLAUDE_CONFIG_DIR and expands ~.
	overridePaths, err := NewStore(filepath.Join(home, "from-env")).ResolvePaths("~/from-flag")
	require.NoError(t, err)
	expectedFlagDir := filepath.Join(home, "from-flag")
	require.Equal(t, claudeuc.ResolvedPaths{
		ConfigDir:     expectedFlagDir,
		MCPConfigPath: filepath.Join(expectedFlagDir, ".claude.json"),
		SettingsPath:  filepath.Join(expectedFlagDir, "settings.json"),
		AgentsDir:     filepath.Join(expectedFlagDir, "agents"),
	}, overridePaths)
}

// TestClaudeSetupInstallIdempotencyDryRunAndUninstall exercises full install, idempotent re-run,
// dry-run, agent_name rename, and uninstall against real files on disk.
func TestClaudeSetupInstallIdempotencyDryRunAndUninstall(t *testing.T) {
	t.Parallel()

	// Arrange pre-existing .claude.json and settings.json with unrelated data and custom permissions.
	cfgDir := t.TempDir()
	mcpPath := filepath.Join(cfgDir, ".claude.json")
	settingsPath := filepath.Join(cfgDir, "settings.json")
	agentsDir := filepath.Join(cfgDir, "agents")
	defaultAgentPath := filepath.Join(agentsDir, "subfleet.md")

	initialMCP := `{"projects": {"/repo": {"trust": true}}, ` +
		`"mcpServers": {"other": {"type": "stdio", "command": "/bin/other", "args": []}}}` + "\n"
	initialSettings := `{"env": {"CUSTOM": "1"}, "permissions": {"allow": ["Read"]}, ` +
		`"hooks": {"PreToolUse": [{"matcher": "Bash", ` +
		`"hooks": [{"type": "command", "command": "/bin/user-hook", "timeout": 5}]}]}}` + "\n"
	require.NoError(t, os.WriteFile(mcpPath, []byte(initialMCP), 0o640))
	require.NoError(t, os.Chmod(mcpPath, 0o640))
	require.NoError(t, os.WriteFile(settingsPath, []byte(initialSettings), 0o640))
	require.NoError(t, os.Chmod(settingsPath, 0o640))

	svc := claudeuc.New(NewStore(""))

	// Act & Assert --dry-run reports planned changes without modifying existing files or creating agent file.
	dryActions, err := svc.Setup(t.Context(), setupuc.Options{
		Daemon:            setupuc.Daemon{},
		BinaryPath:        "/usr/local/bin/subfleet",
		ConfigDir:         cfgDir,
		DryRun:            true,
		Uninstall:         false,
		OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
	})
	require.NoError(t, err)
	require.Equal(t, []setupuc.Action{
		{Kind: setupuc.ActionUpdate, Path: mcpPath},
		{Kind: setupuc.ActionUpdate, Path: settingsPath},
		{Kind: setupuc.ActionCreate, Path: defaultAgentPath},
	}, dryActions)
	gotMCP, err := os.ReadFile(mcpPath)
	require.NoError(t, err)
	require.Equal(t, initialMCP, string(gotMCP))
	_, statErr := os.Stat(defaultAgentPath)
	require.ErrorIs(t, statErr, os.ErrNotExist)

	// Act & Assert real install updates .claude.json and settings.json, creates subfleet.md, and preserves permissions.
	installActions, err := svc.Setup(t.Context(), setupuc.Options{
		Daemon:            setupuc.Daemon{},
		BinaryPath:        "/usr/local/bin/subfleet",
		ConfigDir:         cfgDir,
		DryRun:            false,
		Uninstall:         false,
		OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
	})
	require.NoError(t, err)
	require.Equal(t, []setupuc.Action{
		{Kind: setupuc.ActionUpdate, Path: mcpPath},
		{Kind: setupuc.ActionUpdate, Path: settingsPath},
		{Kind: setupuc.ActionCreate, Path: defaultAgentPath},
	}, installActions)

	mcpInfo, err := os.Stat(mcpPath)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o640), mcpInfo.Mode().Perm())
	settingsInfo, err := os.Stat(settingsPath)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o640), settingsInfo.Mode().Perm())

	mcpAfterFirst, err := os.ReadFile(mcpPath)
	require.NoError(t, err)
	settingsAfterFirst, err := os.ReadFile(settingsPath)
	require.NoError(t, err)
	agentAfterFirst, err := os.ReadFile(defaultAgentPath)
	require.NoError(t, err)

	// Act & Assert second install is strictly idempotent with byte-identical files.
	secondActions, err := svc.Setup(t.Context(), setupuc.Options{
		Daemon:            setupuc.Daemon{},
		BinaryPath:        "/usr/local/bin/subfleet",
		ConfigDir:         cfgDir,
		DryRun:            false,
		Uninstall:         false,
		OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
	})
	require.NoError(t, err)
	require.Equal(t, []setupuc.Action{
		{Kind: setupuc.ActionUnchanged, Path: mcpPath},
		{Kind: setupuc.ActionUnchanged, Path: settingsPath},
		{Kind: setupuc.ActionUnchanged, Path: defaultAgentPath},
	}, secondActions)

	mcpAfterSecond, err := os.ReadFile(mcpPath)
	require.NoError(t, err)
	require.Equal(t, mcpAfterFirst, mcpAfterSecond)
	settingsAfterSecond, err := os.ReadFile(settingsPath)
	require.NoError(t, err)
	require.Equal(t, settingsAfterFirst, settingsAfterSecond)
	agentAfterSecond, err := os.ReadFile(defaultAgentPath)
	require.NoError(t, err)
	require.Equal(t, agentAfterFirst, agentAfterSecond)

	// Arrange a renamed managed agent and a foreign user agent in agentsDir.
	renamedAgentPath := filepath.Join(agentsDir, "lead.md")
	_, err = svc.Setup(t.Context(), setupuc.Options{
		Daemon:     setupuc.Daemon{},
		BinaryPath: "/usr/local/bin/subfleet",
		ConfigDir:  cfgDir,
		DryRun:     false,
		Uninstall:  false,
		OrchestratorAgent: mo.Some(setupuc.OrchestratorAgent{
			Name:            "lead",
			HasInstructions: true,
			Body:            "Lead instructions.",
			ClientSettings:  mo.None[[]byte](),
		}),
	})
	require.NoError(t, err)

	foreignAgentPath := filepath.Join(agentsDir, "custom.md")
	foreignContent := "---\nname: custom\ndescription: User agent\n---\nKeep me.\n"
	require.NoError(t, os.WriteFile(foreignAgentPath, []byte(foreignContent), 0o600))

	// Act: uninstall removes Subfleet entries and BOTH managed agents (subfleet.md and lead.md).
	uninstallActions, err := svc.Setup(t.Context(), setupuc.Options{
		Daemon:            setupuc.Daemon{},
		BinaryPath:        "",
		ConfigDir:         cfgDir,
		DryRun:            false,
		Uninstall:         true,
		OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
	})

	// Assert shared files updated, both managed agents removed, unrelated data and foreign agent preserved.
	require.NoError(t, err)
	require.Equal(t, []setupuc.Action{
		{Kind: setupuc.ActionUpdate, Path: mcpPath},
		{Kind: setupuc.ActionUpdate, Path: settingsPath},
		{Kind: setupuc.ActionRemove, Path: renamedAgentPath},
		{Kind: setupuc.ActionRemove, Path: defaultAgentPath},
	}, uninstallActions)

	_, statErr = os.Stat(defaultAgentPath)
	require.ErrorIs(t, statErr, os.ErrNotExist)
	_, statErr = os.Stat(renamedAgentPath)
	require.ErrorIs(t, statErr, os.ErrNotExist)

	gotForeign, err := os.ReadFile(foreignAgentPath)
	require.NoError(t, err)
	require.Equal(t, foreignContent, string(gotForeign))

	var finalMCP map[string]any
	mcpFinalBytes, err := os.ReadFile(mcpPath)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(mcpFinalBytes, &finalMCP))
	require.Contains(t, finalMCP, "projects")
	finalServers := finalMCP["mcpServers"].(map[string]any)
	require.Contains(t, finalServers, "other")
	require.NotContains(t, finalServers, "subfleet")

	var finalSettings map[string]any
	settingsFinalBytes, err := os.ReadFile(settingsPath)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(settingsFinalBytes, &finalSettings))
	require.Contains(t, finalSettings, "env")
	require.Contains(t, finalSettings, "permissions")
	finalHooks := finalSettings["hooks"].(map[string]any)
	require.Contains(t, finalHooks, "PreToolUse")
	require.NotContains(t, finalHooks, "SessionStart")
	require.NotContains(t, finalHooks, "PostToolUse")
}

// TestClaudeSetupForeignAndSymlinkPreFlight verifies neither .claude.json nor settings.json is created or mutated
// when the target agent path is an unmanaged file or symlink.
func TestClaudeSetupForeignAndSymlinkPreFlight(t *testing.T) {
	t.Parallel()

	t.Run("foreign regular file blocks install before any mutation", func(t *testing.T) {
		t.Parallel()

		// Arrange config dir with a foreign subfleet.md and no .claude.json/settings.json.
		cfgDir := t.TempDir()
		agentsDir := filepath.Join(cfgDir, "agents")
		require.NoError(t, os.MkdirAll(agentsDir, 0o750))
		foreignPath := filepath.Join(agentsDir, "subfleet.md")
		foreignContent := "---\nname: subfleet\n---\nHand-crafted.\n"
		require.NoError(t, os.WriteFile(foreignPath, []byte(foreignContent), 0o600))

		// Act: run install.
		_, err := claudeuc.New(NewStore("")).Setup(t.Context(), setupuc.Options{
			Daemon:            setupuc.Daemon{},
			BinaryPath:        "/usr/local/bin/subfleet",
			ConfigDir:         cfgDir,
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
		})

		// Assert error returned and neither .claude.json nor settings.json was created.
		require.ErrorContains(t, err, foreignPath)
		_, statErr := os.Stat(filepath.Join(cfgDir, ".claude.json"))
		require.ErrorIs(t, statErr, os.ErrNotExist)
		_, statErr = os.Stat(filepath.Join(cfgDir, "settings.json"))
		require.ErrorIs(t, statErr, os.ErrNotExist)
		gotForeign, readErr := os.ReadFile(foreignPath)
		require.NoError(t, readErr)
		require.Equal(t, foreignContent, string(gotForeign))
	})

	t.Run("symlink target blocks install and uninstall before any mutation", func(t *testing.T) {
		t.Parallel()

		// Arrange a symlink at agents/subfleet.md pointing to a file containing the marker.
		cfgDir := t.TempDir()
		agentsDir := filepath.Join(cfgDir, "agents")
		require.NoError(t, os.MkdirAll(agentsDir, 0o750))
		realTarget := filepath.Join(cfgDir, "real.md")
		require.NoError(t, os.WriteFile(
			realTarget,
			[]byte("<!-- managed by subfleet setup; do not edit manually -->\n"),
			0o600,
		))
		symlinkPath := filepath.Join(agentsDir, "subfleet.md")
		require.NoError(t, os.Symlink(realTarget, symlinkPath))

		svc := claudeuc.New(NewStore(""))

		// Act & Assert install rejects symlink without creating .claude.json or settings.json.
		_, err := svc.Setup(t.Context(), setupuc.Options{
			Daemon:            setupuc.Daemon{},
			BinaryPath:        "/usr/local/bin/subfleet",
			ConfigDir:         cfgDir,
			DryRun:            false,
			Uninstall:         false,
			OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
		})
		require.ErrorContains(t, err, symlinkPath)
		_, statErr := os.Stat(filepath.Join(cfgDir, ".claude.json"))
		require.ErrorIs(t, statErr, os.ErrNotExist)

		// Act & Assert uninstall also rejects symlink.
		_, err = svc.Setup(t.Context(), setupuc.Options{
			Daemon:            setupuc.Daemon{},
			BinaryPath:        "",
			ConfigDir:         cfgDir,
			DryRun:            false,
			Uninstall:         true,
			OrchestratorAgent: mo.None[setupuc.OrchestratorAgent](),
		})
		require.ErrorContains(t, err, symlinkPath)
	})
}
