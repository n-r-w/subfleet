//go:build !integration

package antigravity

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
)

// TestRenderDefinition verifies Antigravity YAML frontmatter rendering for tool allowlists, exclusions, and bodies.
func TestRenderDefinition(t *testing.T) {
	t.Parallel()

	// Arrange test cases covering include, exclude, include+exclude, empty allowlist, and instruction body.
	cases := []struct {
		name         string
		input        acp.DefinitionInput
		wantContains []string
		wantAbsent   []string
	}{
		{
			name: "explicit tools with body",
			input: acp.DefinitionInput{
				Name:         "subfleet-acp-reviewer-12345678",
				Description:  "Code reviewer",
				Body:         "Review changes carefully.",
				Tools:        []string{"read_file", "search_web"},
				ExcludeTools: nil,
			},
			wantContains: []string{
				"name: subfleet-acp-reviewer-12345678",
				"description: Code reviewer",
				"mainAgent: true",
				"subagent: false",
				"- read_file",
				"- search_web",
				"Review changes carefully.",
			},
			wantAbsent: []string{"write_file", "run_command"},
		},
		{
			name: "exclude_tools filters builtin list",
			input: acp.DefinitionInput{
				Name:         "subfleet-acp-safe-12345678",
				Description:  "Safe worker",
				Body:         "",
				Tools:        nil,
				ExcludeTools: []string{"run_command", "schedule"},
			},
			wantContains: []string{
				"- read_file",
				"- write_file",
				"- edit_file",
				"- manage_task",
				"- search_web",
			},
			wantAbsent: []string{"- run_command", "- schedule"},
		},
		{
			name: "include and exclude combined",
			input: acp.DefinitionInput{
				Name:         "subfleet-acp-narrow-12345678",
				Description:  "Narrow",
				Body:         "Stay read-only.",
				Tools:        []string{"read_file", "write_file", "edit_file"},
				ExcludeTools: []string{"write_file"},
			},
			wantContains: []string{"- read_file", "- edit_file", "Stay read-only."},
			wantAbsent:   []string{"- write_file"},
		},
		{
			name: "explicit empty allowlist renders empty tools array",
			input: acp.DefinitionInput{
				Name:         "subfleet-acp-notools-12345678",
				Description:  "No tools",
				Body:         "",
				Tools:        []string{},
				ExcludeTools: nil,
			},
			wantContains: []string{"tools: []"},
			wantAbsent:   []string{"read_file"},
		},
	}

	// Act and assert each rendered Markdown definition matches expected frontmatter and body.
	var p profile
	require.Equal(t, ".md", p.DefinitionExtension())
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rendered, err := p.RenderDefinition(tc.input)
			require.NoError(t, err)
			for _, want := range tc.wantContains {
				require.Contains(t, rendered, want)
			}
			for _, absent := range tc.wantAbsent {
				require.NotContains(t, rendered, absent)
			}
		})
	}
}
