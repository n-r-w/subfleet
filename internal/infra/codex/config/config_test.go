//go:build !integration

package config

import (
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/n-r-w/subfleet/internal/config/fields"
)

// fieldsFromYAML parses raw YAML into a fields.Fields wrapper for decoder tests.
func fieldsFromYAML(t *testing.T, raw string) fields.Fields {
	t.Helper()
	var doc map[string]yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte(raw), &doc))
	return fields.New("/isolated-config", doc)
}

// TestConfigDecoder verifies valid enum/bool decoding and rejection of invalid or unknown settings.
func TestConfigDecoder(t *testing.T) {
	t.Parallel()

	decoder := NewConfigDecoder()

	t.Run("empty mapping and absent raw decode with all options unset", func(t *testing.T) {
		t.Parallel()

		// Arrange an empty YAML mapping.
		raw, err := decoder.DecodeClient(fieldsFromYAML(t, "{}"))
		require.NoError(t, err)

		// Act decode the marshaled client settings and absent settings.
		settings, err := DecodeSettings(mo.Some(raw))
		require.NoError(t, err)
		absent, err := DecodeSettings(mo.None[[]byte]())
		require.NoError(t, err)

		// Assert every optional Codex setting remains absent.
		for _, got := range []Settings{settings, absent} {
			require.True(t, got.SandboxMode.IsNone())
			require.True(t, got.ApprovalPolicy.IsNone())
			require.True(t, got.WebSearch.IsNone())
			require.True(t, got.ShellTool.IsNone())
		}
	})

	t.Run("all valid enums and shell_tool false/true round-trip", func(t *testing.T) {
		t.Parallel()

		// Arrange all valid combinations of Codex profile settings.
		cases := []struct {
			name           string
			yaml           string
			sandboxMode    string
			approvalPolicy string
			webSearch      string
			shellTool      bool
		}{
			{
				name:           "read-only untrusted disabled false",
				yaml:           "sandbox_mode: read-only\napproval_policy: untrusted\nweb_search: disabled\nshell_tool: false\n",
				sandboxMode:    "read-only",
				approvalPolicy: "untrusted",
				webSearch:      "disabled",
				shellTool:      false,
			},
			{
				name: "workspace-write on-request cached true",
				yaml: "sandbox_mode: workspace-write\napproval_policy: on-request\n" +
					"web_search: cached\nshell_tool: true\n",
				sandboxMode:    "workspace-write",
				approvalPolicy: "on-request",
				webSearch:      "cached",
				shellTool:      true,
			},
			{
				name:           "danger-full-access never live false",
				yaml:           "sandbox_mode: danger-full-access\napproval_policy: never\nweb_search: live\nshell_tool: false\n",
				sandboxMode:    "danger-full-access",
				approvalPolicy: "never",
				webSearch:      "live",
				shellTool:      false,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				// Act decode YAML and unmarshal JSON settings.
				raw, err := decoder.DecodeClient(fieldsFromYAML(t, tc.yaml))
				require.NoError(t, err)
				settings, err := DecodeSettings(mo.Some(raw))
				require.NoError(t, err)

				// Assert all fields match and shell_tool=false stays distinguishable from unset.
				require.Equal(t, tc.sandboxMode, settings.SandboxMode.MustGet())
				require.Equal(t, tc.approvalPolicy, settings.ApprovalPolicy.MustGet())
				require.Equal(t, tc.webSearch, settings.WebSearch.MustGet())
				require.True(t, settings.ShellTool.IsPresent())
				require.Equal(t, tc.shellTool, settings.ShellTool.MustGet())
			})
		}
	})

	t.Run("rejects invalid values and unknown keys", func(t *testing.T) {
		t.Parallel()

		// Arrange invalid Codex client config payloads.
		cases := []struct {
			name string
			yaml string
			want string
		}{
			{"invalid sandbox_mode", "sandbox_mode: full-auto\n", "sandbox_mode"},
			{"blank sandbox_mode", "sandbox_mode: ''\n", "sandbox_mode"},
			{"invalid approval_policy", "approval_policy: always\n", "approval_policy"},
			{"invalid web_search", "web_search: online\n", "web_search"},
			{"non-bool shell_tool", "shell_tool: 'yes'\n", "shell_tool"},
			{"unknown key", "model: gpt-5\n", "model"},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				// Act & Assert DecodeClient fails with a descriptive error.
				_, err := decoder.DecodeClient(fieldsFromYAML(t, tc.yaml))
				require.ErrorContains(t, err, tc.want)
			})
		}

		// Act & Assert DecodeSettings rejects malformed JSON and invalid enum values.
		_, err := DecodeSettings(mo.Some([]byte("{not-json")))
		require.Error(t, err)
		_, err = DecodeSettings(mo.Some([]byte(`{"sandbox_mode":"bad"}`)))
		require.Error(t, err)
		_, err = DecodeSettings(mo.Some([]byte(`{"approval_policy":"bad"}`)))
		require.Error(t, err)
		_, err = DecodeSettings(mo.Some([]byte(`{"web_search":"bad"}`)))
		require.Error(t, err)
	})
}
