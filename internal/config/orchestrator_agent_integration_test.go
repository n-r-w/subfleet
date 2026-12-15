//go:build integration

package config

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/samber/mo"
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
		got, err := loadOrchestratorAgent(path, false, true)
		require.NoError(t, err)
		require.True(t, got.IsAbsent())

		// Act & Assert missing explicit config returns fs.ErrNotExist.
		_, err = LoadOrchestratorAgent(path)
		require.ErrorIs(t, err, fs.ErrNotExist)

		// Act & Assert empty YAML file returns None without error.
		require.NoError(t, os.WriteFile(path, []byte("# empty\n"), 0o600))
		got, err = LoadOrchestratorAgent(path)
		require.NoError(t, err)
		require.True(t, got.IsAbsent())

		// Act & Assert config without orchestrator section ignores invalid other sections.
		const otherSections = "server: [not, a, server]\nbackends: invalid\n"
		require.NoError(t, os.WriteFile(path, []byte(otherSections), 0o600))
		got, err = LoadOrchestratorAgent(path)
		require.NoError(t, err)
		require.True(t, got.IsAbsent())
	})

	t.Run("resolves relative instructions_file and combines with inline instructions", func(t *testing.T) {
		t.Parallel()

		// Arrange config.yaml and a relative instructions file under agents/.
		cfgDir := t.TempDir()
		agentsDir := filepath.Join(cfgDir, "agents")
		require.NoError(t, os.MkdirAll(agentsDir, 0o750))
		instrPath := filepath.Join(agentsDir, "main.md")
		require.NoError(t, os.WriteFile(instrPath, []byte("\nFile instructions body.\n"), 0o600))

		cfgPath := filepath.Join(cfgDir, "config.yaml")
		yamlText := `
orchestrator:
  agents: '*'
  workflows: '*'
  agent_name: subfleet-main
  description: Main orchestrator
  tools:
    - read_file
    - edit_file
  instructions: "  Inline header.  "
  instructions_file: agents/main.md
`
		require.NoError(t, os.WriteFile(cfgPath, []byte(yamlText), 0o600))

		// Act: load orchestrator agent config and resolve combined body.
		gotOpt, err := LoadOrchestratorAgent(cfgPath)
		require.NoError(t, err)
		got, ok := gotOpt.Get()
		require.True(t, ok)

		body, err := got.ResolvedBody()
		require.NoError(t, err)

		// Assert resolved path, fields, and combined body joined with double newline.
		require.Equal(t, "subfleet-main", got.AgentName)
		require.Equal(t, "Main orchestrator", got.Description)
		require.Equal(t, mo.Some([]string{"read_file", "edit_file"}), got.Tools)
		require.Equal(t, mo.Some(instrPath), got.InstructionsFile)
		require.True(t, got.HasCustomization())
		require.Equal(t, "Inline header.\n\nFile instructions body.", body)
	})

	t.Run("rejects missing instructions_file, null orchestrator, and unknown keys", func(t *testing.T) {
		t.Parallel()

		cfgDir := t.TempDir()
		cfgPath := filepath.Join(cfgDir, "config.yaml")

		// Arrange missing instructions_file.
		require.NoError(
			t,
			os.WriteFile(cfgPath, []byte("orchestrator: {agent_name: custom, instructions_file: missing.md}\n"), 0o600),
		)
		// Act & Assert install loader rejects missing instructions_file.
		_, err := LoadOrchestratorAgent(cfgPath)
		require.ErrorContains(t, err, "instructions_file")

		// Act & Assert uninstall loader accepts missing instructions_file while keeping agent_name and customization.
		uninstallOpt, err := LoadOrchestratorAgentForUninstall(cfgPath)
		require.NoError(t, err)
		uninstallCfg, ok := uninstallOpt.Get()
		require.True(t, ok)
		require.Equal(t, "custom", uninstallCfg.AgentName)
		require.True(t, uninstallCfg.HasCustomization())

		// Arrange null orchestrator section.
		require.NoError(t, os.WriteFile(cfgPath, []byte("orchestrator: null\n"), 0o600))
		// Act & Assert null orchestrator section is rejected.
		_, err = LoadOrchestratorAgent(cfgPath)
		require.ErrorContains(t, err, "orchestrator")

		// Arrange unknown key under orchestrator.
		require.NoError(t, os.WriteFile(cfgPath, []byte("orchestrator: {unknown_opt: true}\n"), 0o600))
		// Act & Assert unknown key under orchestrator is rejected.
		_, err = LoadOrchestratorAgent(cfgPath)
		require.ErrorContains(t, err, "unknown_opt")
	})
}
