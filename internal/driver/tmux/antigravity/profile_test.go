//go:build !integration

package antigravity

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/driver/common"
	"github.com/n-r-w/subfleet/internal/driver/tmux"
	"github.com/n-r-w/subfleet/internal/driver/tmux/antigravity/launch"
)

// TestRegistrationAndDefinitionRendering verifies Antigravity defaults, prefix routing, and YAML frontmatter rendering.
func TestRegistrationAndDefinitionRendering(t *testing.T) {
	t.Parallel()
	// Arrange the exported registration and a sample definition input.
	reg := Registration()
	input := tmux.DefinitionInput{
		Name:         "worker",
		Description:  "Test role",
		Body:         "Do work.",
		Tools:        nil,
		ExcludeTools: []string{"schedule"},
	}

	// Act by selecting a verified version with prefix and rendering a managed definition.
	avail, prof := reg.Compatibility.Select("antigravity CLI version: 1.5.22")
	rendered, err := prof.RenderDefinition(input)

	// Assert Antigravity defaults, version selection, interrupt key, and rendered YAML frontmatter.
	require.Equal(t, "Antigravity", reg.Label)
	require.Equal(t, "agy", reg.DefaultBin)
	require.Equal(t, "~/.gemini/antigravity-cli", reg.DefaultDataDir)
	require.Equal(t, "~/.gemini/config/agents", reg.DefaultAgentsDir)
	require.Equal(t, map[string]string{"AGY_CLI_DISABLE_AUTO_UPDATE": "true"}, reg.DefaultEnv)
	require.NoError(t, avail.Failure)
	require.Empty(t, avail.Warning)
	require.Equal(t, "interactive-transcript-sqlite", avail.HandlerID)
	require.Equal(t, ".md", prof.DefinitionExtension())
	require.Equal(t, "Escape", prof.InterruptKey())
	require.NoError(t, err)
	require.Contains(t, rendered, "mainAgent: true")
	require.Contains(t, rendered, "subagent: false")
	require.Contains(t, rendered, "read_file")
	require.NotContains(t, rendered, "schedule")
	require.Contains(t, rendered, "Do work.")

	// Arrange a two-route compatibility table where v2 tightens --legacy-ag and relaxes --headless.
	v1 := defaultProfile()
	v2 := defaultProfile()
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

	twoRoute, err := common.NewCompatibility("", []string{"agy"}, []common.Route[tmux.Profile]{
		{Since: "1.5.20", HandlerID: "ag-v1", Verified: []string{"1.5.20"}, Operations: v1},
		{Since: "1.6.0", HandlerID: "ag-v2", Verified: []string{"1.6.0"}, Operations: v2},
	})
	require.NoError(t, err)

	// Act by probing 1.5.20 vs 1.6.0 on the two-route Antigravity table.
	a1, p1 := twoRoute.Select("agy 1.5.20")
	a2, p2 := twoRoute.Select("agy 1.6.0")

	// Assert the selected route overrides only the changed operations while Antigravity Arguments admits --headless.
	require.NoError(t, a1.Failure)
	require.NoError(t, a2.Failure)
	require.Equal(t, "Escape", p1.InterruptKey())
	require.Equal(t, "C-c", p2.InterruptKey())
	require.NoError(t, p1.ValidateExtraArgs([]string{"--legacy-ag"}, false))
	require.Error(t, p2.ValidateExtraArgs([]string{"--legacy-ag"}, false))
	require.Error(t, p1.ValidateExtraArgs([]string{"--headless"}, false))
	require.NoError(t, p2.ValidateExtraArgs([]string{"--headless"}, false))
	args, argErr := p2.Arguments(tmux.LaunchContext{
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
