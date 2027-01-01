//go:build integration

package config

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestLoadOrchestratorAgentFiles verifies narrow config loading, path resolution, and instruction combining.
func TestLoadOrchestratorAgentFiles(t *testing.T) {
	t.Parallel()

	t.Run("missing implicit vs explicit config and empty YAML", func(t *testing.T) {
		t.Parallel()

		// Arrange a nonexistent config path.
		path := filepath.Join(t.TempDir(), "config.yaml")

		// Act & Assert missing implicit config returns None without error.
		got, err := loadSetup(path, nil, false, false)
		require.NoError(t, err)
		require.True(t, got.Agent.IsAbsent())

		// Act & Assert missing explicit config returns fs.ErrNotExist.
		_, err = LoadSetup(path, nil, false)
		require.ErrorIs(t, err, fs.ErrNotExist)

		// Act & Assert empty YAML file returns None without error.
		require.NoError(t, os.WriteFile(path, []byte("# empty\n"), 0o600))
		got, err = LoadSetup(path, nil, false)
		require.NoError(t, err)
		require.True(t, got.Agent.IsAbsent())

		// Act and assert installation needs a server mapping, but removal does not.
		require.NoError(t, os.WriteFile(path, []byte("server: [not, a, server]"), 0o600))
		_, err = LoadSetup(path, nil, false)
		require.ErrorContains(t, err, "server")
		_, err = LoadSetup(path, nil, true)
		require.NoError(t, err)

		// Act and assert unrelated daemon settings are still ignored during setup.
		const otherSections = "server: {port: 7337, state_dir: ~/.local/state/subfleet, max_depth: invalid}\n" +
			"backends: invalid\n"
		require.NoError(t, os.WriteFile(path, []byte(otherSections), 0o600))
		got, err = LoadSetup(path, nil, false)
		require.NoError(t, err)
		require.True(t, got.Agent.IsAbsent())
		require.Empty(t, got.URL)
		require.Empty(t, got.StateDir)
	})

	t.Run("managed launches do not configure external clients", func(t *testing.T) {
		t.Parallel()

		// Arrange a daemon-only choice without any external client configuration.
		path := filepath.Join(t.TempDir(), "config.yaml")
		const source = "orchestrator: {managed: {coding: {backend: local, max_wait_seconds: null, instructions: private}}}"
		require.NoError(t, os.WriteFile(path, []byte(source), 0o600))

		// Act through both narrow setup readers.
		install, err := LoadSetup(path, nil, false)
		require.NoError(t, err)
		uninstall, err := LoadSetup(path, nil, true)
		require.NoError(t, err)

		// Assert neither client settings nor shared instructions are inferred.
		for _, agent := range []OrchestratorAgent{install.Agent.MustGet(), uninstall.Agent.MustGet()} {
			require.Empty(t, agent.Clients)
			require.False(t, agent.HasInstructions())
		}
	})

	t.Run("resolves relative instructions_file and combines with inline instructions", func(t *testing.T) {
		t.Parallel()

		// Arrange config.yaml and a relative instructions file under agents/.
		cfgDir := t.TempDir()
		agentsDir := filepath.Join(cfgDir, "agents")
		require.NoError(t, os.MkdirAll(agentsDir, 0o750))
		instrPath := filepath.Join(agentsDir, "main.md")
		require.NoError(t, os.WriteFile(instrPath, []byte("\n{{../shared.txt}} body.\n"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(cfgDir, "shared.txt"), []byte("File instructions"), 0o600))

		cfgPath := filepath.Join(cfgDir, "config.yaml")
		yamlText := `
orchestrator:
  agents: '*'
  workflows: '*'
  agent_name: subfleet-main
  instructions: "  Inline header.  "
  instructions_file: agents/main.md
`
		require.NoError(t, os.WriteFile(cfgPath, []byte(yamlText), 0o600))

		// Act: load orchestrator agent config and resolve combined body.
		gotOpt, err := LoadSetup(cfgPath, nil, false)
		require.NoError(t, err)
		got, ok := gotOpt.Agent.Get()
		require.True(t, ok)

		require.NoError(t, os.WriteFile(instrPath, []byte("Changed"), 0o600))
		body := got.ResolvedBody()

		// Assert fields, and combined body joined with double newline.
		require.Equal(t, "subfleet-main", got.AgentName)
		require.Empty(t, got.Clients)
		require.True(t, got.HasInstructions())
		require.Equal(t, "Inline header.\n\nFile instructions body.", body)

		// Act load the edited document as the daemon.
		cfg, err := Load(cfgPath, nil, nil)

		// Assert the published snapshot carries the complete resolved instructions.
		require.NoError(t, err)
		require.Equal(t, "Inline header.\n\nChanged", cfg.OrchestratorInstructions)
	})

	t.Run("rejects missing instructions_file, null orchestrator, and unknown keys", func(t *testing.T) {
		t.Parallel()

		cfgDir := t.TempDir()
		cfgPath := filepath.Join(cfgDir, "config.yaml")

		// Arrange missing instructions_file.
		require.NoError(
			t,
			os.WriteFile(
				cfgPath,
				[]byte("orchestrator: {agent_name: custom, instructions: Inline, instructions_file: missing.md}\n"),
				0o600,
			),
		)
		// Act & Assert install loader rejects missing instructions_file.
		_, err := LoadSetup(cfgPath, nil, false)
		require.ErrorContains(t, err, "instructions_file")

		// Act & Assert uninstall loader accepts missing instructions_file while keeping agent_name and instructions flag.
		uninstallOpt, err := LoadSetup(cfgPath, nil, true)
		require.NoError(t, err)
		uninstallCfg, ok := uninstallOpt.Agent.Get()
		require.True(t, ok)
		require.Equal(t, "custom", uninstallCfg.AgentName)
		require.True(t, uninstallCfg.HasInstructions())
		require.Empty(t, uninstallCfg.ResolvedBody())

		// Arrange invalid orchestrator.clients (unknown client and invalid client keys) and deleted instructions_file.
		const invalidClientsYAML = "orchestrator:\n  agent_name: custom\n  instructions_file: missing.md\n" +
			"  clients:\n    unknown: {bad_key: true}\n    codex: {web_search: invalid}\n"
		require.NoError(t, os.WriteFile(cfgPath, []byte(invalidClientsYAML), 0o600))

		// Act & Assert uninstall loader ignores orchestrator.clients validation while keeping agent_name.
		uninstallOpt, err = LoadSetup(cfgPath, nil, true)
		require.NoError(t, err)
		uninstallCfg, ok = uninstallOpt.Agent.Get()
		require.True(t, ok)
		require.Equal(t, "custom", uninstallCfg.AgentName)
		require.Empty(t, uninstallCfg.Clients)

		// Arrange null orchestrator section.
		require.NoError(t, os.WriteFile(cfgPath, []byte("orchestrator: null\n"), 0o600))
		// Act & Assert null orchestrator section is rejected.
		_, err = LoadSetup(cfgPath, nil, false)
		require.ErrorContains(t, err, "orchestrator")

		// Arrange unknown key under orchestrator.
		require.NoError(t, os.WriteFile(cfgPath, []byte("orchestrator: {unknown_opt: true}\n"), 0o600))
		// Act & Assert unknown key under orchestrator is rejected.
		_, err = LoadSetup(cfgPath, nil, false)
		require.ErrorContains(t, err, "unknown_opt")

		// Arrange legacy top-level tools under orchestrator.
		require.NoError(t, os.WriteFile(cfgPath, []byte("orchestrator: {tools: [read_file]}\n"), 0o600))
		// Act & Assert legacy top-level tools key is rejected.
		_, err = LoadSetup(cfgPath, nil, false)
		require.ErrorContains(t, err, "tools")

		// Arrange unknown client under orchestrator.clients.
		require.NoError(t, os.WriteFile(cfgPath, []byte("orchestrator: {clients: {unknown: {}}}\n"), 0o600))
		// Act & Assert unknown client under orchestrator.clients is rejected.
		_, err = LoadSetup(cfgPath, nil, false)
		require.ErrorContains(t, err, "unknown")
	})
}
