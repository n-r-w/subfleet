//go:build !integration

package antigravity

import (
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	aguc "github.com/n-r-w/subfleet/internal/usecase/setup/antigravity"
)

const (
	testFrontMatterDelimiter = "---\n"
	testOwnershipMarker      = "<!-- managed by subfleet setup; do not edit manually -->"
)

type testOrchestratorFrontMatter struct {
	Name        string    `yaml:"name"`
	Description string    `yaml:"description"`
	MainAgent   bool      `yaml:"mainAgent"`
	Subagent    bool      `yaml:"subagent"`
	Tools       *[]string `yaml:"tools,omitempty"`
}

// TestBuildMCPServerAndHookEntries verifies MCP and hook spec formatting and shell quoting.
func TestBuildMCPServerAndHookEntries(t *testing.T) {
	t.Parallel()

	// Arrange MCP and hook specs with plain and space-containing binary paths.
	mcpSpec := aguc.MCPServerSpec{
		ServerKey:      "subfleet",
		Command:        "/usr/local/bin/subfleet",
		Args:           []string{"mcp", "--managed-by-hooks"},
		TimeoutSeconds: -1,
		Tools: []aguc.ToolSpec{
			{Name: "subagent_start", Eager: true, Background: ""},
			{Name: "subagent_wait", Eager: true, Background: "always"},
		},
	}
	hooksPlainSpec := aguc.HooksSpec{
		GroupKey: "subfleet",
		SessionStart: []aguc.CommandHookSpec{
			{
				BinaryPath: "/usr/local/bin/subfleet",
				Args:       []string{"hook", "antigravity", "session-start", "--managed-by-hooks"},
				Timeout:    10,
			},
		},
		PostToolUse: []aguc.MatcherHookSpec{
			{
				Matcher: "mcp_subfleet_.*|call_mcp_tool",
				Hooks: []aguc.CommandHookSpec{
					{
						BinaryPath: "/usr/local/bin/subfleet",
						Args:       []string{"hook", "antigravity", "post-tool"},
						Timeout:    10,
					},
				},
			},
		},
		PreInvocation: []aguc.CommandHookSpec{
			{
				BinaryPath: "/usr/local/bin/subfleet",
				Args:       []string{"hook", "antigravity", "pre-invocation", "--managed-by-hooks"},
				Timeout:    10,
			},
		},
	}
	hooksSpacedSpec := hooksPlainSpec
	hooksSpacedSpec.SessionStart = []aguc.CommandHookSpec{
		{
			BinaryPath: "/opt/my tools/subfleet",
			Args:       []string{"hook", "antigravity", "session-start", "--managed-by-hooks"},
			Timeout:    10,
		},
	}

	// Act build JSON DTOs from specs.
	mcpEntry := buildMCPServerEntry(mcpSpec)
	hooksPlain := buildHookGroupEntry(hooksPlainSpec)
	hooksSpaced := buildHookGroupEntry(hooksSpacedSpec)

	// Assert MCP server entry preserves command, args, timeout, and tool annotations.
	require.Equal(t, "/usr/local/bin/subfleet", mcpEntry.Command)
	require.Equal(t, []string{"mcp", "--managed-by-hooks"}, mcpEntry.Args)
	require.Equal(t, -1, mcpEntry.TimeoutSeconds)
	require.Equal(t, map[string]toolAnnotation{
		"subagent_start": {Eager: true, Background: ""},
		"subagent_wait":  {Eager: true, Background: "always"},
	}, mcpEntry.Tools)

	// Assert hook group formats commands with expected matcher and command type.
	require.Len(t, hooksPlain.SessionStart, 1)
	require.Equal(t, hookCommandType, hooksPlain.SessionStart[0].Type)
	require.Equal(
		t,
		"/usr/local/bin/subfleet hook antigravity session-start --managed-by-hooks",
		hooksPlain.SessionStart[0].Command,
	)
	require.Len(t, hooksPlain.PostToolUse, 1)
	require.Equal(t, "mcp_subfleet_.*|call_mcp_tool", hooksPlain.PostToolUse[0].Matcher)
	require.Len(t, hooksPlain.PostToolUse[0].Hooks, 1)
	require.Equal(t, "/usr/local/bin/subfleet hook antigravity post-tool", hooksPlain.PostToolUse[0].Hooks[0].Command)
	require.Len(t, hooksPlain.PreInvocation, 1)
	require.Equal(
		t,
		"/usr/local/bin/subfleet hook antigravity pre-invocation --managed-by-hooks",
		hooksPlain.PreInvocation[0].Command,
	)

	// Assert paths with spaces are safely shell-quoted.
	require.Equal(
		t,
		"'/opt/my tools/subfleet' hook antigravity session-start --managed-by-hooks",
		hooksSpaced.SessionStart[0].Command,
	)
}

// TestRenderAgent verifies YAML frontmatter, ownership marker placement, and optional tools/body.
func TestRenderAgent(t *testing.T) {
	t.Parallel()

	store := NewStore()

	t.Run("renders tools, marker after closing fence, and body", func(t *testing.T) {
		t.Parallel()

		// Arrange an orchestrator agent spec with tools and instruction body.
		spec := aguc.AgentSpec{
			Name:            "subfleet",
			Description:     "Subfleet orchestrator agent.",
			Tools:           mo.Some([]string{"read_file", "edit_file"}),
			OwnershipMarker: testOwnershipMarker,
			Body:            "Delegate implementation tasks.\nVerify outputs.",
		}

		// Act: render the Antigravity agent Markdown definition.
		renderedBytes, err := store.RenderAgent(spec)
		require.NoError(t, err)
		rendered := string(renderedBytes)

		// Assert frontmatter parses cleanly and marker sits immediately after closing fence.
		parts := strings.SplitN(rendered, testFrontMatterDelimiter, 3)
		require.Len(t, parts, 3)
		require.Empty(t, parts[0])

		var matter testOrchestratorFrontMatter
		require.NoError(t, yaml.Unmarshal([]byte(parts[1]), &matter))
		require.Equal(t, "subfleet", matter.Name)
		require.Equal(t, "Subfleet orchestrator agent.", matter.Description)
		require.True(t, matter.MainAgent)
		require.False(t, matter.Subagent)
		require.NotNil(t, matter.Tools)
		require.Equal(t, []string{"read_file", "edit_file"}, *matter.Tools)

		require.True(t, strings.HasPrefix(parts[2], testOwnershipMarker+"\n\n"))
		require.True(t, strings.HasSuffix(parts[2], "Delegate implementation tasks.\nVerify outputs.\n"))
	})

	t.Run("omits tools when absent and preserves empty tools when explicitly set", func(t *testing.T) {
		t.Parallel()

		// Act: render an agent spec with omitted tools and no body.
		omittedBytes, err := store.RenderAgent(aguc.AgentSpec{
			Name:            "subfleet",
			Description:     "Subfleet orchestrator agent.",
			Tools:           mo.None[[]string](),
			OwnershipMarker: testOwnershipMarker,
			Body:            "",
		})

		// Assert tools field is omitted and marker terminates the file.
		require.NoError(t, err)
		omitted := string(omittedBytes)
		require.NotContains(t, omitted, "tools:")
		require.True(t, strings.HasSuffix(omitted, testFrontMatterDelimiter+testOwnershipMarker+"\n"))

		// Act: render an agent spec with an explicit empty tools list.
		emptyToolsBytes, err := store.RenderAgent(aguc.AgentSpec{
			Name:            "subfleet",
			Description:     "Subfleet orchestrator agent.",
			Tools:           mo.Some([]string{}),
			OwnershipMarker: testOwnershipMarker,
			Body:            "",
		})

		// Assert explicit empty tools sequence is preserved in YAML.
		require.NoError(t, err)
		require.Contains(t, string(emptyToolsBytes), "tools: []")
	})
}
