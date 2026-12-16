//go:build !integration

package claude

import (
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

// TestRenderAgentDefinitionVerifiesFrontmatterAndLayout checks frontmatter fields, disallowedTools enforcement,
// header comment placement, body layout, and YAML round-trip parsing.
func TestRenderAgentDefinitionVerifiesFrontmatterAndLayout(t *testing.T) {
	t.Parallel()

	t.Run("minimal render omits optional fields and ensures Agent in disallowedTools", func(t *testing.T) {
		t.Parallel()

		// Arrange a minimal Claude agent definition with an ownership comment and no body.
		def := AgentDefinition{
			Name:            "subfleet",
			Description:     "Subfleet orchestrator agent.",
			Tools:           nil,
			DisallowedTools: nil,
			Model:           mo.None[string](),
			Effort:          mo.None[string](),
			PermissionMode:  mo.None[string](),
			HeaderComment:   "<!-- managed by subfleet setup; do not edit manually -->",
			Body:            "",
		}

		// Act: render the Markdown definition.
		rendered, err := RenderAgentDefinition(def)

		// Assert opening delimiter is on line 1, disallowedTools contains Agent, and comment follows closing delimiter.
		require.NoError(t, err)
		require.True(t, strings.HasPrefix(rendered, "---\n"))
		want := "---\n" +
			"name: subfleet\n" +
			"description: Subfleet orchestrator agent.\n" +
			"disallowedTools:\n" +
			"    - Agent\n" +
			"---\n" +
			"<!-- managed by subfleet setup; do not edit manually -->\n"
		require.Equal(t, want, rendered)
	})

	t.Run("full render emits all optional fields and preserves body", func(t *testing.T) {
		t.Parallel()

		// Arrange a Claude agent definition with all optional fields populated.
		tools := []string{"Read", "Edit", "Bash"}
		def := AgentDefinition{
			Name:            "custom-orch",
			Description:     "Custom Claude orchestrator.",
			Tools:           &tools,
			DisallowedTools: []string{"WebFetch", "WebSearch"},
			Model:           mo.Some("sonnet"),
			Effort:          mo.Some("high"),
			PermissionMode:  mo.Some("acceptEdits"),
			HeaderComment:   "<!-- managed by subfleet setup; do not edit manually -->",
			Body:            "Always verify changes.",
		}

		// Act: render the Markdown definition and parse back its YAML frontmatter.
		rendered, err := RenderAgentDefinition(def)

		// Assert exact layout and YAML round-trip values.
		require.NoError(t, err)
		want := "---\n" +
			"name: custom-orch\n" +
			"description: Custom Claude orchestrator.\n" +
			"tools:\n" +
			"    - Read\n" +
			"    - Edit\n" +
			"    - Bash\n" +
			"disallowedTools:\n" +
			"    - WebFetch\n" +
			"    - WebSearch\n" +
			"    - Agent\n" +
			"model: sonnet\n" +
			"effort: high\n" +
			"permissionMode: acceptEdits\n" +
			"---\n" +
			"<!-- managed by subfleet setup; do not edit manually -->\n" +
			"\n" +
			"Always verify changes.\n"
		require.Equal(t, want, rendered)

		parts := strings.SplitN(rendered, "---\n", 3)
		require.Len(t, parts, 3)
		require.Empty(t, parts[0])
		var parsed map[string]any
		require.NoError(t, yaml.Unmarshal([]byte(parts[1]), &parsed))
		require.Equal(t, "custom-orch", parsed["name"])
		require.Equal(t, "Custom Claude orchestrator.", parsed["description"])
		require.Equal(t, []any{"Read", "Edit", "Bash"}, parsed["tools"])
		require.Equal(t, []any{"WebFetch", "WebSearch", "Agent"}, parsed["disallowedTools"])
		require.Equal(t, "sonnet", parsed["model"])
		require.Equal(t, "high", parsed["effort"])
		require.Equal(t, "acceptEdits", parsed["permissionMode"])
	})

	t.Run("deduplicates disallowedTools preserving order when Agent already present", func(t *testing.T) {
		t.Parallel()

		// Arrange disallowedTools containing duplicates, whitespace, and Agent in the middle.
		def := AgentDefinition{
			Name:            "subfleet",
			Description:     "Orchestrator",
			Tools:           nil,
			DisallowedTools: []string{" WebFetch ", "", "Agent", "WebFetch", " Agent ", "WebSearch"},
			Model:           mo.None[string](),
			Effort:          mo.None[string](),
			PermissionMode:  mo.None[string](),
			HeaderComment:   "",
			Body:            "Follow instructions.",
		}

		// Act: render the Markdown definition.
		rendered, err := RenderAgentDefinition(def)

		// Assert duplicates and blank entries are stripped while preserving order without appending a second Agent.
		require.NoError(t, err)
		want := "---\n" +
			"name: subfleet\n" +
			"description: Orchestrator\n" +
			"disallowedTools:\n" +
			"    - WebFetch\n" +
			"    - Agent\n" +
			"    - WebSearch\n" +
			"---\n" +
			"\n" +
			"Follow instructions.\n"
		require.Equal(t, want, rendered)
	})

	t.Run("distinguishes explicit empty tools slice from nil tools", func(t *testing.T) {
		t.Parallel()

		// Arrange an agent definition with an explicit empty tools slice.
		empty := []string{}
		def := AgentDefinition{
			Name:            "subfleet",
			Description:     "Orchestrator",
			Tools:           &empty,
			DisallowedTools: nil,
			Model:           mo.None[string](),
			Effort:          mo.None[string](),
			PermissionMode:  mo.None[string](),
			HeaderComment:   "",
			Body:            "",
		}

		// Act: render the Markdown definition.
		rendered, err := RenderAgentDefinition(def)

		// Assert tools: [] is rendered explicitly.
		require.NoError(t, err)
		want := "---\n" +
			"name: subfleet\n" +
			"description: Orchestrator\n" +
			"tools: []\n" +
			"disallowedTools:\n" +
			"    - Agent\n" +
			"---\n"
		require.Equal(t, want, rendered)
	})
}
