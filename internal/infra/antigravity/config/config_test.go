//go:build !integration

package config

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/n-r-w/subfleet/internal/config/fields"
)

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
			wantDescription: DefaultOrchestratorAgentDescription,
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
			wantDescription: DefaultOrchestratorAgentDescription,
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
			settings, decErr := DecodeSettings(mo.Some(raw))
			require.NoError(t, decErr)
			require.Equal(t, tc.wantDescription, settings.Description)
			require.Equal(t, tc.wantTools, settings.Tools)
		})
	}

	t.Run("absent or blank settings decode to defaults and invalid JSON fails", func(t *testing.T) {
		t.Parallel()

		// Act & Assert absent raw settings return default description and no tools.
		absent, err := DecodeSettings(mo.None[[]byte]())
		require.NoError(t, err)
		require.Equal(t, DefaultOrchestratorAgentDescription, absent.Description)
		require.True(t, absent.Tools.IsNone())

		// Act & Assert blank description inside JSON falls back to default.
		blankDesc, err := DecodeSettings(mo.Some([]byte(`{"description":"   "}`)))
		require.NoError(t, err)
		require.Equal(t, DefaultOrchestratorAgentDescription, blankDesc.Description)

		// Act & Assert malformed JSON returns an error.
		_, err = DecodeSettings(mo.Some([]byte("{not-json")))
		require.Error(t, err)
	})
}
