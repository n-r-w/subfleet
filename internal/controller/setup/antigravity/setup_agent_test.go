//go:build !integration

package antigravity

import (
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/n-r-w/subfleet/internal/controller/setup"
)

const testFrontMatterDelimiter = "---\n"

type testOrchestratorFrontMatter struct {
	Name        string    `yaml:"name"`
	Description string    `yaml:"description"`
	MainAgent   bool      `yaml:"mainAgent"`
	Subagent    bool      `yaml:"subagent"`
	Tools       *[]string `yaml:"tools,omitempty"`
}

// TestRenderOrchestratorAgent verifies YAML frontmatter, ownership marker placement, and optional tools/body.
func TestRenderOrchestratorAgent(t *testing.T) {
	t.Parallel()

	t.Run("renders tools, marker after closing fence, and body", func(t *testing.T) {
		t.Parallel()

		// Arrange an orchestrator agent with tools and instruction body.
		agent := setup.OrchestratorAgent{
			Name:        "subfleet",
			Description: "Subfleet orchestrator agent.",
			Tools:       mo.Some([]string{"read_file", "edit_file"}),
			Body:        "Delegate implementation tasks.\nVerify outputs.",
		}

		// Act: render the Antigravity agent Markdown definition.
		rendered, err := renderOrchestratorAgent(agent)
		require.NoError(t, err)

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

		require.True(t, strings.HasPrefix(parts[2], orchestratorOwnershipMarker+"\n\n"))
		require.True(t, strings.HasSuffix(parts[2], "Delegate implementation tasks.\nVerify outputs.\n"))
		require.True(t, hasOwnershipMarker([]byte(rendered)))
	})

	t.Run("omits tools when absent and preserves empty tools when explicitly set", func(t *testing.T) {
		t.Parallel()

		// Arrange an agent with omitted tools and no body.
		omittedAgent := setup.OrchestratorAgent{
			Name:        "subfleet",
			Description: "Subfleet orchestrator agent.",
			Tools:       mo.None[[]string](),
			Body:        "",
		}

		// Act: render the omitted-tools agent definition.
		omitted, err := renderOrchestratorAgent(omittedAgent)

		// Assert tools field is omitted and marker terminates the file.
		require.NoError(t, err)
		require.NotContains(t, omitted, "tools:")
		require.True(t, strings.HasSuffix(omitted, testFrontMatterDelimiter+orchestratorOwnershipMarker+"\n"))

		// Arrange an agent with an explicit empty tools list.
		emptyToolsAgent := setup.OrchestratorAgent{
			Name:        "subfleet",
			Description: "Subfleet orchestrator agent.",
			Tools:       mo.Some([]string{}),
			Body:        "",
		}

		// Act: render the empty-tools agent definition.
		emptyTools, err := renderOrchestratorAgent(emptyToolsAgent)

		// Assert explicit empty tools sequence is preserved in YAML.
		require.NoError(t, err)
		require.Contains(t, emptyTools, "tools: []")
	})
}

// TestHasOwnershipMarker checks exact line matching for Subfleet ownership markers.
func TestHasOwnershipMarker(t *testing.T) {
	t.Parallel()

	// Arrange inputs with exact marker, CRLF marker, inline mention, and absent marker.
	unixMarked := []byte("---\nname: subfleet\n---\n" + orchestratorOwnershipMarker + "\n")
	crlfMarked := []byte("---\r\nname: subfleet\r\n---\r\n" + orchestratorOwnershipMarker + "\r\n")
	inlineMention := []byte("note: " + orchestratorOwnershipMarker + "\n")
	unmarked := []byte("---\nname: main\n---\nUser authored.\n")

	// Act & Assert only exact standalone marker lines match.
	require.True(t, hasOwnershipMarker(unixMarked))
	require.True(t, hasOwnershipMarker(crlfMarked))
	require.False(t, hasOwnershipMarker(inlineMention))
	require.False(t, hasOwnershipMarker(unmarked))
}
