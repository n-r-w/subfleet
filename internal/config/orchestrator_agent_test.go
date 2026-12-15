//go:build !integration

package config

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/n-r-w/subfleet/internal/config/fields"
)

// TestParseOrchestratorAgent checks defaults, field decoding, customization detection, and validation.
func TestParseOrchestratorAgent(t *testing.T) {
	t.Parallel()

	// Arrange valid and invalid orchestrator mappings.
	cases := []struct {
		name              string
		yaml              string
		wantError         string
		wantAgentName     string
		wantDescription   string
		wantTools         mo.Option[[]string]
		wantInstructions  mo.Option[string]
		wantCustomization bool
	}{
		{
			name:              "defaults when empty",
			yaml:              `{}`,
			wantError:         "",
			wantAgentName:     defaultOrchestratorAgentName,
			wantDescription:   defaultOrchestratorAgentDescription,
			wantTools:         mo.None[[]string](),
			wantInstructions:  mo.None[string](),
			wantCustomization: false,
		},
		{
			name:              "custom name and description without customization",
			yaml:              "agent_name: custom-orch\ndescription: Custom description.\n",
			wantError:         "",
			wantAgentName:     "custom-orch",
			wantDescription:   "Custom description.",
			wantTools:         mo.None[[]string](),
			wantInstructions:  mo.None[string](),
			wantCustomization: false,
		},
		{
			name:              "whitespace-only inline instructions are not customization",
			yaml:              "instructions: \"  \\n\\t  \"\n",
			wantError:         "",
			wantAgentName:     defaultOrchestratorAgentName,
			wantDescription:   defaultOrchestratorAgentDescription,
			wantTools:         mo.None[[]string](),
			wantInstructions:  mo.None[string](),
			wantCustomization: false,
		},
		{
			name:              "explicit empty tools list counts as customization",
			yaml:              "tools: []\n",
			wantError:         "",
			wantAgentName:     defaultOrchestratorAgentName,
			wantDescription:   defaultOrchestratorAgentDescription,
			wantTools:         mo.Some([]string{}),
			wantInstructions:  mo.None[string](),
			wantCustomization: true,
		},
		{
			name:              "tools and inline instructions",
			yaml:              "tools: [read_file, write_file]\ninstructions: Always verify.\n",
			wantError:         "",
			wantAgentName:     defaultOrchestratorAgentName,
			wantDescription:   defaultOrchestratorAgentDescription,
			wantTools:         mo.Some([]string{"read_file", "write_file"}),
			wantInstructions:  mo.Some("Always verify."),
			wantCustomization: true,
		},
		{
			name:              "blank agent_name rejected",
			yaml:              "agent_name: '   '\n",
			wantError:         "agent_name",
			wantAgentName:     "",
			wantDescription:   "",
			wantTools:         mo.None[[]string](),
			wantInstructions:  mo.None[string](),
			wantCustomization: false,
		},
		{
			name:              "agent_name with whitespace rejected",
			yaml:              "agent_name: 'my agent'\n",
			wantError:         "agent_name",
			wantAgentName:     "",
			wantDescription:   "",
			wantTools:         mo.None[[]string](),
			wantInstructions:  mo.None[string](),
			wantCustomization: false,
		},
		{
			name:              "agent_name with forward slash rejected",
			yaml:              "agent_name: 'dir/name'\n",
			wantError:         "agent_name",
			wantAgentName:     "",
			wantDescription:   "",
			wantTools:         mo.None[[]string](),
			wantInstructions:  mo.None[string](),
			wantCustomization: false,
		},
		{
			name:              "agent_name with backslash rejected",
			yaml:              "agent_name: 'dir\\name'\n",
			wantError:         "agent_name",
			wantAgentName:     "",
			wantDescription:   "",
			wantTools:         mo.None[[]string](),
			wantInstructions:  mo.None[string](),
			wantCustomization: false,
		},
		{
			name:              "agent_name dot rejected",
			yaml:              "agent_name: '.'\n",
			wantError:         "agent_name",
			wantAgentName:     "",
			wantDescription:   "",
			wantTools:         mo.None[[]string](),
			wantInstructions:  mo.None[string](),
			wantCustomization: false,
		},
		{
			name:              "agent_name dotdot rejected",
			yaml:              "agent_name: '..'\n",
			wantError:         "agent_name",
			wantAgentName:     "",
			wantDescription:   "",
			wantTools:         mo.None[[]string](),
			wantInstructions:  mo.None[string](),
			wantCustomization: false,
		},
		{
			name:              "non-string tool rejected",
			yaml:              "tools: [read_file, 42]\n",
			wantError:         "tools",
			wantAgentName:     "",
			wantDescription:   "",
			wantTools:         mo.None[[]string](),
			wantInstructions:  mo.None[string](),
			wantCustomization: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Act: decode mapping into Fields and parse orchestrator agent config.
			var nodes map[string]yaml.Node
			require.NoError(t, yaml.Unmarshal([]byte(tc.yaml), &nodes))
			f := fields.New("/isolated-config", nodes)
			got, err := readOrchestratorAgent(f, true)

			// Assert either expected validation error or exact parsed struct and customization status.
			if tc.wantError != "" {
				require.ErrorContains(t, err, tc.wantError)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.wantAgentName, got.AgentName)
			require.Equal(t, tc.wantDescription, got.Description)
			require.Equal(t, tc.wantTools, got.Tools)
			require.Equal(t, tc.wantInstructions, got.instructions)
			require.Equal(t, tc.wantCustomization, got.HasCustomization())
		})
	}
}
