//go:build !integration

package antigravity

import (
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/config/fields"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/infra/driver/compat"
	"github.com/n-r-w/subfleet/internal/infra/driver/tmux"
	"github.com/n-r-w/subfleet/internal/infra/driver/tmux/antigravity/launch"
)

// TestRegistrationAndDefinitionRendering verifies Antigravity defaults, prefix routing, and YAML frontmatter rendering.
func TestRegistrationAndDefinitionRendering(t *testing.T) {
	t.Parallel()
	// Arrange the exported registration and a sample definition input.
	reg := Registration("/tmp/tmux-logs")
	input := tmux.DefinitionInput{
		Name:         "worker",
		Description:  "Test role",
		Body:         "Do work.",
		Tools:        nil,
		ExcludeTools: []string{"schedule"},
	}

	// Act by selecting a verified version with prefix, decoding defaults, and rendering a managed definition.
	avail, prof := reg.Compatibility.Select(t.Context(), "antigravity CLI version: 1.6.6")
	belowMin, _ := reg.Compatibility.Select(t.Context(), "antigravity CLI version: 1.6.5")
	mdp, hasManaged := prof.(tmux.ManagedDefinitionProfile)
	require.True(t, hasManaged)
	rendered, err := mdp.RenderDefinition(input)
	decoded, decErr := prof.DecodeBackend(fields.Fields{}, policy.Backend{
		Driver:    "",
		Profile:   "",
		Bin:       "",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	})
	require.NoError(t, decErr)
	bOpts, bErr := decodeBackendSettings(decoded.Settings)
	require.NoError(t, bErr)

	// Assert Antigravity defaults, version selection, and rendered YAML frontmatter.
	home, homeErr := os.UserHomeDir()
	require.NoError(t, homeErr)
	require.Equal(t, "Antigravity", reg.Label)
	require.Equal(t, "agy", decoded.Bin)
	require.Equal(t, filepath.Join(home, ".gemini", "antigravity-cli"), bOpts.DataDir)
	require.Equal(t, filepath.Join(home, ".gemini", "config", "agents"), bOpts.AgentsDir)
	require.Equal(t, map[string]string{"AGY_CLI_DISABLE_AUTO_UPDATE": "true"}, reg.DefaultEnv)
	require.NoError(t, avail.Failure)
	require.Empty(t, avail.Warning)
	require.Equal(t, "interactive-transcript-sqlite", avail.HandlerID)
	require.ErrorContains(t, belowMin.Failure, "below the minimum supported version 1.6.6")
	require.Equal(t, ".md", mdp.DefinitionExtension())
	require.NoError(t, err)
	require.Contains(t, rendered, "mainAgent: true")
	require.Contains(t, rendered, "subagent: false")
	require.Contains(t, rendered, "read_file")
	require.NotContains(t, rendered, "schedule")
	require.Contains(t, rendered, "Do work.")

	// Act on a configured installation's custom data directory, environment and flags.
	protected, ok := prof.(tmux.ProtectedPathsProfile)
	require.True(t, ok)
	roots := protected.ProtectedRoots(
		[]byte(`{"data_dir":"/custom"}`),
		map[string]string{"GEMINI_CLI_HOME": "/env"},
		[]string{"--gemini-dir=/flags"},
	)
	// Assert every override is forwarded for protection.
	require.ElementsMatch(t, []string{"/custom", "/env", "/flags"}, roots)

	// Arrange a two-route compatibility table where v2 tightens --legacy-ag and relaxes --headless.
	v1 := defaultProfile("/tmp/tmux-logs")
	v2 := defaultProfile("/tmp/tmux-logs")
	v2.validateExtraArgs = func(args []string, agentSelected bool) error {
		filtered := make([]string, 0, len(args))
		for _, arg := range args {
			if arg == "--legacy-ag" {
				return errors.New("legacy option unsupported on 1.6.0")
			}
			if arg == "--headless" {
				continue
			}
			filtered = append(filtered, arg)
		}
		return launch.ValidateExtraArgs(filtered, agentSelected)
	}
	v2.interruptKey = func() string { return "C-c" }

	twoRoute, err := compat.NewCompatibility("", []string{"agy"}, []compat.Route[tmux.Profile]{
		{Since: "1.5.20", HandlerID: "ag-v1", Verified: []string{"1.5.20"}, Operations: v1},
		{Since: "1.6.0", HandlerID: "ag-v2", Verified: []string{"1.6.0"}, Operations: v2},
	})
	require.NoError(t, err)

	// Act by probing 1.5.20 vs 1.6.0 on the two-route Antigravity table.
	a1, p1 := twoRoute.Select(t.Context(), "agy 1.5.20")
	a2, p2 := twoRoute.Select(t.Context(), "agy 1.6.0")
	rawBackend, err := json.Marshal(backendSettings{
		DataDir:   "/tmp/data",
		AgentsDir: "/tmp/agents",
	})
	require.NoError(t, err)

	// Assert the selected route overrides only the changed operations while v2 ValidateLaunch admits --headless.
	require.NoError(t, a1.Failure)
	require.NoError(t, a2.Failure)
	require.NoError(t, p1.ValidateLaunch(tmux.LaunchContext{
		CWD:             "/tmp/work",
		BackendID:       "",
		Model:           "m",
		Effort:          "",
		ManagedAgent:    "",
		ExtraArgs:       []string{"--legacy-ag"},
		BackendSettings: rawBackend,
		RoleSettings:    nil,
	}))
	require.Error(t, p2.ValidateLaunch(tmux.LaunchContext{
		CWD:             "/tmp/work",
		BackendID:       "",
		Model:           "m",
		Effort:          "",
		ManagedAgent:    "",
		ExtraArgs:       []string{"--legacy-ag"},
		BackendSettings: rawBackend,
		RoleSettings:    nil,
	}))
	require.Error(t, p1.ValidateLaunch(tmux.LaunchContext{
		CWD:             "/tmp/work",
		BackendID:       "",
		Model:           "m",
		Effort:          "",
		ManagedAgent:    "",
		ExtraArgs:       []string{"--headless"},
		BackendSettings: rawBackend,
		RoleSettings:    nil,
	}))
	require.NoError(t, p2.ValidateLaunch(tmux.LaunchContext{
		CWD:             "/tmp/work",
		BackendID:       "",
		Model:           "m",
		Effort:          "",
		ManagedAgent:    "",
		ExtraArgs:       []string{"--headless"},
		BackendSettings: rawBackend,
		RoleSettings:    nil,
	}))
	require.Equal(t, "Escape", v1.interruptKey())
	require.Equal(t, "C-c", v2.interruptKey())
	args, argErr := v2.arguments(launch.ArgsInput{
		CWD:       "/tmp/work",
		LogPath:   "/tmp/log",
		BackendID: "",
		Model:     "m",
		Effort:    "",
		Mode:      "",
		Agent:     "",
		ExtraArgs: []string{"--headless"},
	})
	require.NoError(t, argErr)
	require.Contains(t, args, "--headless")
}
