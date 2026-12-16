//go:build !integration

package config

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/n-r-w/subfleet/internal/config/fields"
)

// TestConfigDecoder verifies Claude orchestrator client config decoding, enum validation, and JSON round-trip.
func TestConfigDecoder(t *testing.T) {
	t.Parallel()

	decoder := NewConfigDecoder()

	// Arrange valid and invalid Claude client settings mappings.
	cases := []struct {
		name      string
		yaml      string
		wantError string
		want      Settings
	}{
		{
			name:      "defaults when empty",
			yaml:      `{}`,
			wantError: "",
			want: Settings{
				Description:     DefaultOrchestratorAgentDescription,
				Tools:           mo.None[[]string](),
				DisallowedTools: mo.None[[]string](),
				Model:           mo.None[string](),
				Effort:          mo.None[string](),
				PermissionMode:  mo.None[string](),
			},
		},
		{
			name: "all valid fields",
			yaml: "description: Custom Claude orchestrator.\n" +
				"tools: [Read, Edit, Bash]\n" +
				"disallowed_tools: [WebFetch, WebSearch]\n" +
				"model: sonnet\n" +
				"effort: high\n" +
				"permission_mode: acceptEdits\n",
			wantError: "",
			want: Settings{
				Description:     "Custom Claude orchestrator.",
				Tools:           mo.Some([]string{"Read", "Edit", "Bash"}),
				DisallowedTools: mo.Some([]string{"WebFetch", "WebSearch"}),
				Model:           mo.Some("sonnet"),
				Effort:          mo.Some("high"),
				PermissionMode:  mo.Some("acceptEdits"),
			},
		},
		{
			name:      "explicit empty tools and disallowed_tools preserved",
			yaml:      "tools: []\ndisallowed_tools: []\n",
			wantError: "",
			want: Settings{
				Description:     DefaultOrchestratorAgentDescription,
				Tools:           mo.Some([]string{}),
				DisallowedTools: mo.Some([]string{}),
				Model:           mo.None[string](),
				Effort:          mo.None[string](),
				PermissionMode:  mo.None[string](),
			},
		},
		{
			name:      "blank description rejected",
			yaml:      "description: '   '\n",
			wantError: "description",
			want:      Settings{},
		},
		{
			name:      "blank model rejected",
			yaml:      "model: '   '\n",
			wantError: "model",
			want:      Settings{},
		},
		{
			name:      "blank effort rejected",
			yaml:      "effort: ''\n",
			wantError: "effort",
			want:      Settings{},
		},
		{
			name:      "invalid effort enum rejected",
			yaml:      "effort: ultra\n",
			wantError: "effort",
			want:      Settings{},
		},
		{
			name:      "blank permission_mode rejected",
			yaml:      "permission_mode: ''\n",
			wantError: "permission_mode",
			want:      Settings{},
		},
		{
			name:      "invalid permission_mode enum rejected",
			yaml:      "permission_mode: yolo\n",
			wantError: "permission_mode",
			want:      Settings{},
		},
		{
			name:      "non-string tools entry rejected",
			yaml:      "tools: [Read, 42]\n",
			wantError: "tools",
			want:      Settings{},
		},
		{
			name:      "non-string disallowed_tools entry rejected",
			yaml:      "disallowed_tools: [WebFetch, true]\n",
			wantError: "disallowed_tools",
			want:      Settings{},
		},
		{
			name:      "unknown key rejected",
			yaml:      "unknown_opt: true\n",
			wantError: "unknown_opt",
			want:      Settings{},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Act: decode YAML mapping with Claude ConfigDecoder and round-trip JSON settings.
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
			require.Equal(t, tc.want, settings)
		})
	}

	t.Run("accepts every supported effort and permission_mode enum value", func(t *testing.T) {
		t.Parallel()

		// Arrange all documented Claude effort and permission_mode values.
		efforts := []string{"low", "medium", "high", "xhigh", "max"}
		modes := []string{"default", "acceptEdits", "auto", "dontAsk", "bypassPermissions", "plan"}

		// Act & Assert every effort value decodes cleanly.
		for _, effort := range efforts {
			var nodes map[string]yaml.Node
			require.NoError(t, yaml.Unmarshal([]byte("effort: "+effort+"\n"), &nodes))
			raw, err := decoder.DecodeClient(fields.New("/isolated-config", nodes))
			require.NoError(t, err, effort)
			settings, decErr := DecodeSettings(mo.Some(raw))
			require.NoError(t, decErr, effort)
			require.Equal(t, mo.Some(effort), settings.Effort)
		}

		// Act & Assert every permission_mode value decodes cleanly.
		for _, mode := range modes {
			var nodes map[string]yaml.Node
			require.NoError(t, yaml.Unmarshal([]byte("permission_mode: "+mode+"\n"), &nodes))
			raw, err := decoder.DecodeClient(fields.New("/isolated-config", nodes))
			require.NoError(t, err, mode)
			settings, decErr := DecodeSettings(mo.Some(raw))
			require.NoError(t, decErr, mode)
			require.Equal(t, mo.Some(mode), settings.PermissionMode)
		}
	})

	t.Run(
		"DecodeSettings handles absent data, blank description fallback, invalid JSON, and invalid enums",
		func(t *testing.T) {
			t.Parallel()

			// Act & Assert absent raw settings return default description and empty options.
			absent, err := DecodeSettings(mo.None[[]byte]())
			require.NoError(t, err)
			require.Equal(t, Settings{
				Description:     DefaultOrchestratorAgentDescription,
				Tools:           mo.None[[]string](),
				DisallowedTools: mo.None[[]string](),
				Model:           mo.None[string](),
				Effort:          mo.None[string](),
				PermissionMode:  mo.None[string](),
			}, absent)

			// Act & Assert blank description inside JSON falls back to default.
			blankDesc, err := DecodeSettings(mo.Some([]byte(`{"description":"   "}`)))
			require.NoError(t, err)
			require.Equal(t, DefaultOrchestratorAgentDescription, blankDesc.Description)

			// Act & Assert malformed JSON returns an error.
			_, err = DecodeSettings(mo.Some([]byte("{not-json")))
			require.Error(t, err)

			// Act & Assert invalid enum values in persisted JSON are re-validated and rejected.
			_, err = DecodeSettings(mo.Some([]byte(`{"effort":"invalid"}`)))
			require.ErrorContains(t, err, "effort")

			_, err = DecodeSettings(mo.Some([]byte(`{"permission_mode":"invalid"}`)))
			require.ErrorContains(t, err, "permission_mode")

			// Act & Assert blank tool entries in persisted JSON are rejected and padded values are trimmed.
			_, err = DecodeSettings(mo.Some([]byte(`{"tools":["Read","   "]}`)))
			require.ErrorContains(t, err, "tools[1]")

			_, err = DecodeSettings(mo.Some([]byte(`{"disallowed_tools":[""]}`)))
			require.ErrorContains(t, err, "disallowed_tools[0]")

			trimmed, err := DecodeSettings(
				mo.Some(
					[]byte(
						`{"description":"  Custom  ","tools":[" Read "],"disallowed_tools":[" Write "],"model":" sonnet "}`,
					),
				),
			)
			require.NoError(t, err)
			require.Equal(t, "Custom", trimmed.Description)
			require.Equal(t, mo.Some([]string{"Read"}), trimmed.Tools)
			require.Equal(t, mo.Some([]string{"Write"}), trimmed.DisallowedTools)
			require.Equal(t, mo.Some("sonnet"), trimmed.Model)
		},
	)

	t.Run("trims padded strings and rejects blank tool list entries in DecodeClient", func(t *testing.T) {
		t.Parallel()

		// Arrange padded valid config values.
		var validNodes map[string]yaml.Node
		require.NoError(t, yaml.Unmarshal([]byte(`
description: "  Custom orchestrator  "
tools: [" Read ", " Grep "]
disallowed_tools: [" Write "]
model: " sonnet "
`), &validNodes))

		// Act & Assert DecodeClient trims values cleanly.
		raw, err := decoder.DecodeClient(fields.New("/isolated-config", validNodes))
		require.NoError(t, err)
		settings, err := DecodeSettings(mo.Some(raw))
		require.NoError(t, err)
		require.Equal(t, "Custom orchestrator", settings.Description)
		require.Equal(t, mo.Some([]string{"Read", "Grep"}), settings.Tools)
		require.Equal(t, mo.Some([]string{"Write"}), settings.DisallowedTools)
		require.Equal(t, mo.Some("sonnet"), settings.Model)

		// Act & Assert blank entries in tools and disallowed_tools fail validation.
		for _, tc := range []struct {
			name    string
			yamlDoc string
			wantErr string
		}{
			{name: "blank tools item", yamlDoc: "tools: [\"Read\", \"   \"]\n", wantErr: "tools[1]"},
			{name: "empty disallowed_tools item", yamlDoc: "disallowed_tools: [\"\"]\n", wantErr: "disallowed_tools[0]"},
		} {
			var badNodes map[string]yaml.Node
			require.NoError(t, yaml.Unmarshal([]byte(tc.yamlDoc), &badNodes), tc.name)
			_, err := decoder.DecodeClient(fields.New("/isolated-config", badNodes))
			require.ErrorContains(t, err, tc.wantErr, tc.name)
		}
	})
}
