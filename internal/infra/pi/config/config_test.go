//go:build !integration

package config

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/n-r-w/subfleet/internal/config/fields"
)

// TestConfigDecoder verifies Pi orchestrator client config decoding, trimming, validation, and JSON round-trip.
func TestConfigDecoder(t *testing.T) {
	t.Parallel()

	decoder := NewConfigDecoder()

	// Arrange valid and invalid Pi client settings mappings.
	cases := []struct {
		name                    string
		yaml                    string
		wantError               string
		wantTools               mo.Option[[]string]
		wantExcludeTools        mo.Option[[]string]
		wantReplaceSystemPrompt bool
	}{
		{
			name:                    "omitted fields default to none and false",
			yaml:                    `{}`,
			wantError:               "",
			wantTools:               mo.None[[]string](),
			wantExcludeTools:        mo.None[[]string](),
			wantReplaceSystemPrompt: false,
		},
		{
			name:                    "explicit empty tools preserved as some empty slice",
			yaml:                    "tools: []\n",
			wantError:               "",
			wantTools:               mo.Some([]string{}),
			wantExcludeTools:        mo.None[[]string](),
			wantReplaceSystemPrompt: false,
		},
		{
			name:                    "explicit empty exclude_tools preserved as some empty slice",
			yaml:                    "exclude_tools: []\n",
			wantError:               "",
			wantTools:               mo.None[[]string](),
			wantExcludeTools:        mo.Some([]string{}),
			wantReplaceSystemPrompt: false,
		},
		{
			name: "all fields decoded and trimmed",
			yaml: "tools: ['  read ', 'mcp__subfleet__*  ']\n" +
				"exclude_tools: [' bash ', 'edit']\n" +
				"replace_system_prompt: true\n",
			wantError:               "",
			wantTools:               mo.Some([]string{"read", "mcp__subfleet__*"}),
			wantExcludeTools:        mo.Some([]string{"bash", "edit"}),
			wantReplaceSystemPrompt: true,
		},
		{
			name:                    "replace_system_prompt false explicit",
			yaml:                    "replace_system_prompt: false\n",
			wantError:               "",
			wantTools:               mo.None[[]string](),
			wantExcludeTools:        mo.None[[]string](),
			wantReplaceSystemPrompt: false,
		},
		{
			name:                    "blank entry in tools rejected",
			yaml:                    "tools: [read, '   ']\n",
			wantError:               "tools",
			wantTools:               mo.None[[]string](),
			wantExcludeTools:        mo.None[[]string](),
			wantReplaceSystemPrompt: false,
		},
		{
			name:                    "empty entry in tools rejected",
			yaml:                    "tools: ['']\n",
			wantError:               "tools",
			wantTools:               mo.None[[]string](),
			wantExcludeTools:        mo.None[[]string](),
			wantReplaceSystemPrompt: false,
		},
		{
			name:                    "blank entry in exclude_tools rejected",
			yaml:                    "exclude_tools: [bash, '  ']\n",
			wantError:               "exclude_tools",
			wantTools:               mo.None[[]string](),
			wantExcludeTools:        mo.None[[]string](),
			wantReplaceSystemPrompt: false,
		},
		{
			name:                    "non-string tool entry rejected",
			yaml:                    "tools: [read, 42]\n",
			wantError:               "tools",
			wantTools:               mo.None[[]string](),
			wantExcludeTools:        mo.None[[]string](),
			wantReplaceSystemPrompt: false,
		},
		{
			name:                    "non-string exclude_tools entry rejected",
			yaml:                    "exclude_tools: [true]\n",
			wantError:               "exclude_tools",
			wantTools:               mo.None[[]string](),
			wantExcludeTools:        mo.None[[]string](),
			wantReplaceSystemPrompt: false,
		},
		{
			name:                    "non-bool replace_system_prompt rejected",
			yaml:                    "replace_system_prompt: 'yes'\n",
			wantError:               "replace_system_prompt",
			wantTools:               mo.None[[]string](),
			wantExcludeTools:        mo.None[[]string](),
			wantReplaceSystemPrompt: false,
		},
		{
			name:                    "unknown key rejected",
			yaml:                    "unknown_opt: true\n",
			wantError:               "unknown_opt",
			wantTools:               mo.None[[]string](),
			wantExcludeTools:        mo.None[[]string](),
			wantReplaceSystemPrompt: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Act: decode YAML mapping with Pi ConfigDecoder and round-trip JSON settings.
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
			require.Equal(t, tc.wantTools, settings.Tools)
			require.Equal(t, tc.wantExcludeTools, settings.ExcludeTools)
			require.Equal(t, tc.wantReplaceSystemPrompt, settings.ReplaceSystemPrompt)
		})
	}

	t.Run("absent empty and invalid JSON in DecodeSettings", func(t *testing.T) {
		t.Parallel()

		// Act & Assert absent raw settings return None options and false.
		absent, err := DecodeSettings(mo.None[[]byte]())
		require.NoError(t, err)
		require.True(t, absent.Tools.IsNone())
		require.True(t, absent.ExcludeTools.IsNone())
		require.False(t, absent.ReplaceSystemPrompt)

		// Act & Assert empty byte slice returns None options and false.
		empty, err := DecodeSettings(mo.Some([]byte{}))
		require.NoError(t, err)
		require.True(t, empty.Tools.IsNone())
		require.True(t, empty.ExcludeTools.IsNone())
		require.False(t, empty.ReplaceSystemPrompt)

		// Act & Assert blank entry in JSON is rejected.
		_, err = DecodeSettings(mo.Some([]byte(`{"tools":["  "]}`)))
		require.ErrorContains(t, err, "tools")

		// Act & Assert malformed JSON returns an error.
		_, err = DecodeSettings(mo.Some([]byte("{not-json")))
		require.Error(t, err)
	})
}
