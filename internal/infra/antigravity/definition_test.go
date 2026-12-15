//go:build !integration

package antigravity

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestRenderAgentDefinitionVerifiesFrontmatterAndLayout checks frontmatter fields, header comment, and body layout.
func TestRenderAgentDefinitionVerifiesFrontmatterAndLayout(t *testing.T) {
	t.Parallel()

	t.Run("omits tools when nil and preserves body verbatim", func(t *testing.T) {
		t.Parallel()

		// Arrange an agent definition with nil tools, no header comment, and a body.
		def := AgentDefinition{
			Name:          "reviewer",
			Description:   "Reviews code changes",
			Tools:         nil,
			HeaderComment: "",
			Body:          "Follow the checklist.",
		}

		// Act by rendering the Markdown definition.
		rendered, err := RenderAgentDefinition(def)

		// Assert exact frontmatter and body layout without a tools key.
		require.NoError(t, err)
		want := "---\nname: reviewer\ndescription: Reviews code changes\n" +
			"mainAgent: true\nsubagent: false\n---\n\nFollow the checklist.\n"
		require.Equal(t, want, rendered)
	})

	t.Run("renders empty tools slice and header comment without body", func(t *testing.T) {
		t.Parallel()

		// Arrange an agent definition with an explicitly empty tools allowlist and an ownership comment.
		empty := []string{}
		def := AgentDefinition{
			Name:          "subfleet",
			Description:   "Orchestrator",
			Tools:         &empty,
			HeaderComment: "<!-- managed by subfleet setup; do not edit manually -->",
			Body:          "",
		}

		// Act by rendering the Markdown definition.
		rendered, err := RenderAgentDefinition(def)

		// Assert tools: [] is emitted and the header comment immediately follows the closing delimiter.
		require.NoError(t, err)
		want := "---\nname: subfleet\ndescription: Orchestrator\n" +
			"mainAgent: true\nsubagent: false\ntools: []\n---\n" +
			"<!-- managed by subfleet setup; do not edit manually -->\n"
		require.Equal(t, want, rendered)
	})

	t.Run("renders header comment and body together", func(t *testing.T) {
		t.Parallel()

		// Arrange an agent definition with explicit tools, header comment, and body.
		tools := []string{"read_file", "search_web"}
		def := AgentDefinition{
			Name:          "explorer",
			Description:   "Explores codebase",
			Tools:         &tools,
			HeaderComment: "<!-- header -->",
			Body:          "Read-only exploration.",
		}

		// Act by rendering the Markdown definition.
		rendered, err := RenderAgentDefinition(def)

		// Assert the header comment precedes the blank line and body.
		require.NoError(t, err)
		want := "---\nname: explorer\ndescription: Explores codebase\n" +
			"mainAgent: true\nsubagent: false\ntools:\n    - read_file\n    - search_web\n---\n" +
			"<!-- header -->\n\nRead-only exploration.\n"
		require.Equal(t, want, rendered)
	})
}

// TestEffectiveToolsComputesAllowlist verifies nil passthrough, empty allowlist, and built-in exclusion expansion.
func TestEffectiveToolsComputesAllowlist(t *testing.T) {
	t.Parallel()

	t.Run("returns nil when include and exclude are both nil", func(t *testing.T) {
		t.Parallel()

		// Act by computing effective tools with neither list set.
		got := EffectiveTools(nil, nil)

		// Assert nil is returned so tools is omitted from frontmatter.
		require.Nil(t, got)
	})

	t.Run("preserves explicitly empty include list", func(t *testing.T) {
		t.Parallel()

		// Act by computing effective tools with an empty non-nil include slice.
		got := EffectiveTools([]string{}, nil)

		// Assert a non-nil pointer to an empty slice is returned.
		require.NotNil(t, got)
		require.Empty(t, *got)
	})

	t.Run("expands built-in tools when only exclude is set", func(t *testing.T) {
		t.Parallel()

		// Act by excluding write_file and edit_file from the built-in tool set.
		got := EffectiveTools(nil, []string{"write_file", "edit_file"})

		// Assert the remaining five built-in tools are preserved in order.
		require.NotNil(t, got)
		require.Equal(t, []string{"read_file", "run_command", "manage_task", "search_web", "schedule"}, *got)
	})

	t.Run("filters include list by exclude list", func(t *testing.T) {
		t.Parallel()

		// Act by applying exclude against an explicit include list.
		got := EffectiveTools([]string{"read_file", "write_file", "run_command"}, []string{"write_file"})

		// Assert excluded tools are removed from the include list.
		require.NotNil(t, got)
		require.Equal(t, []string{"read_file", "run_command"}, *got)
	})
}
