//go:build !integration

package antigravity

import (
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/n-r-w/subfleet/internal/config/fields"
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

// TestConfigDecoder verifies Antigravity orchestrator client config decoding and validation.
func TestConfigDecoder(t *testing.T) {
	t.Parallel()

	decoder := NewConfigDecoder()

	// Arrange valid and invalid Antigravity client settings mappings.
	cases := []struct {
		name            string
		yaml            string
		wantError       string
		wantDescription string
		wantTools       mo.Option[[]string]
	}{
		{
			name:            "defaults when empty",
			yaml:            `{}`,
			wantError:       "",
			wantDescription: defaultOrchestratorAgentDescription,
			wantTools:       mo.None[[]string](),
		},
		{
			name:            "custom description without tools",
			yaml:            "description: Custom orchestrator.\n",
			wantError:       "",
			wantDescription: "Custom orchestrator.",
			wantTools:       mo.None[[]string](),
		},
		{
			name:            "explicit empty tools preserved",
			yaml:            "tools: []\n",
			wantError:       "",
			wantDescription: defaultOrchestratorAgentDescription,
			wantTools:       mo.Some([]string{}),
		},
		{
			name:            "tools list and description",
			yaml:            "description: Main.\ntools: [read_file, write_file]\n",
			wantError:       "",
			wantDescription: "Main.",
			wantTools:       mo.Some([]string{"read_file", "write_file"}),
		},
		{
			name:            "blank description rejected",
			yaml:            "description: '   '\n",
			wantError:       "description",
			wantDescription: "",
			wantTools:       mo.None[[]string](),
		},
		{
			name:            "non-string tool rejected",
			yaml:            "tools: [read_file, 42]\n",
			wantError:       "tools",
			wantDescription: "",
			wantTools:       mo.None[[]string](),
		},
		{
			name:            "unknown key rejected",
			yaml:            "unknown_opt: true\n",
			wantError:       "unknown_opt",
			wantDescription: "",
			wantTools:       mo.None[[]string](),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Act: decode YAML mapping with Antigravity ConfigDecoder and round-trip JSON settings.
			var nodes map[string]yaml.Node
			require.NoError(t, yaml.Unmarshal([]byte(tc.yaml), &nodes))
			raw, err := decoder.DecodeClient(fields.New("/isolated-config", nodes))

			// Assert either expected validation error or exact decoded settings.
			if tc.wantError != "" {
				require.ErrorContains(t, err, tc.wantError)
				return
			}
			require.NoError(t, err)
			settings, decErr := decodeClientSettings(mo.Some(raw))
			require.NoError(t, decErr)
			require.Equal(t, tc.wantDescription, settings.description)
			require.Equal(t, tc.wantTools, settings.tools)
		})
	}
}

// TestRenderOrchestratorAgent verifies YAML frontmatter, ownership marker placement, and optional tools/body.
func TestRenderOrchestratorAgent(t *testing.T) {
	t.Parallel()

	t.Run("renders tools, marker after closing fence, and body", func(t *testing.T) {
		t.Parallel()

		// Arrange an orchestrator agent with tools and instruction body.
		agent := setup.OrchestratorAgent{
			Name:            "subfleet",
			HasInstructions: true,
			Body:            "Delegate implementation tasks.\nVerify outputs.",
			ClientSettings:  mo.None[[]byte](),
		}
		settings := decodedClientSettings{
			description: "Subfleet orchestrator agent.",
			tools:       mo.Some([]string{"read_file", "edit_file"}),
		}

		// Act: render the Antigravity agent Markdown definition.
		rendered, err := renderOrchestratorAgent(agent, settings)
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
			Name:            "subfleet",
			HasInstructions: false,
			Body:            "",
			ClientSettings:  mo.None[[]byte](),
		}
		omittedSettings := decodedClientSettings{
			description: "Subfleet orchestrator agent.",
			tools:       mo.None[[]string](),
		}

		// Act: render the omitted-tools agent definition.
		omitted, err := renderOrchestratorAgent(omittedAgent, omittedSettings)

		// Assert tools field is omitted and marker terminates the file.
		require.NoError(t, err)
		require.NotContains(t, omitted, "tools:")
		require.True(t, strings.HasSuffix(omitted, testFrontMatterDelimiter+orchestratorOwnershipMarker+"\n"))

		// Arrange an agent with an explicit empty tools list.
		emptyToolsSettings := decodedClientSettings{
			description: "Subfleet orchestrator agent.",
			tools:       mo.Some([]string{}),
		}

		// Act: render the empty-tools agent definition.
		emptyTools, err := renderOrchestratorAgent(omittedAgent, emptyToolsSettings)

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
