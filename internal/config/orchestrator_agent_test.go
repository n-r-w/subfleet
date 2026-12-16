//go:build !integration

package config

import (
	"errors"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"go.yaml.in/yaml/v3"

	"github.com/n-r-w/subfleet/internal/config/fields"
	domainconfig "github.com/n-r-w/subfleet/internal/domain/config"
)

// TestParseOrchestratorAgent checks defaults, field decoding, client decoders, instruction detection, and validation.
func TestParseOrchestratorAgent(t *testing.T) {
	t.Parallel()

	// Arrange valid and invalid orchestrator mappings.
	cases := []struct {
		name             string
		yaml             string
		setupClients     func(ctrl *gomock.Controller) map[string]OrchestratorClientConfigDecoder
		wantError        string
		wantAgentName    string
		wantClients      map[string][]byte
		wantInstructions mo.Option[string]
		wantHasInstr     bool
	}{
		{
			name:             "defaults when empty",
			yaml:             `{}`,
			setupClients:     nil,
			wantError:        "",
			wantAgentName:    domainconfig.DefaultOrchestratorAgentName,
			wantClients:      nil,
			wantInstructions: mo.None[string](),
			wantHasInstr:     false,
		},
		{
			name:             "custom name without instructions",
			yaml:             "agent_name: custom-orch\n",
			setupClients:     nil,
			wantError:        "",
			wantAgentName:    "custom-orch",
			wantClients:      nil,
			wantInstructions: mo.None[string](),
			wantHasInstr:     false,
		},
		{
			name:             "whitespace-only inline instructions are not instructions",
			yaml:             "instructions: \"  \\n\\t  \"\n",
			setupClients:     nil,
			wantError:        "",
			wantAgentName:    domainconfig.DefaultOrchestratorAgentName,
			wantClients:      nil,
			wantInstructions: mo.None[string](),
			wantHasInstr:     false,
		},
		{
			name:             "inline instructions set HasInstructions",
			yaml:             "instructions: Always verify.\n",
			setupClients:     nil,
			wantError:        "",
			wantAgentName:    domainconfig.DefaultOrchestratorAgentName,
			wantClients:      nil,
			wantInstructions: mo.Some("Always verify."),
			wantHasInstr:     true,
		},
		{
			name: "decodes registered client settings",
			yaml: "clients:\n  antigravity:\n    description: Custom\n",
			setupClients: func(ctrl *gomock.Controller) map[string]OrchestratorClientConfigDecoder {
				dec := NewMockOrchestratorClientConfigDecoder(ctrl)
				dec.EXPECT().DecodeClient(gomock.Any()).DoAndReturn(func(f fields.Fields) ([]byte, error) {
					var desc string
					if err := f.ReadNonempty("description", &desc); err != nil {
						return nil, err
					}
					if err := f.CheckEmpty(); err != nil {
						return nil, err
					}
					return []byte(`{"description":"` + desc + `"}`), nil
				})
				return map[string]OrchestratorClientConfigDecoder{"antigravity": dec}
			},
			wantError:        "",
			wantAgentName:    domainconfig.DefaultOrchestratorAgentName,
			wantClients:      map[string][]byte{"antigravity": []byte(`{"description":"Custom"}`)},
			wantInstructions: mo.None[string](),
			wantHasInstr:     false,
		},
		{
			name: "decodes multiple registered clients including null block",
			yaml: "clients:\n  antigravity:\n    description: Custom\n  claude: null\n",
			setupClients: func(ctrl *gomock.Controller) map[string]OrchestratorClientConfigDecoder {
				agDec := NewMockOrchestratorClientConfigDecoder(ctrl)
				agDec.EXPECT().DecodeClient(gomock.Any()).DoAndReturn(func(f fields.Fields) ([]byte, error) {
					var desc string
					if err := f.ReadNonempty("description", &desc); err != nil {
						return nil, err
					}
					if err := f.CheckEmpty(); err != nil {
						return nil, err
					}
					return []byte(`{"description":"` + desc + `"}`), nil
				})
				claudeDec := NewMockOrchestratorClientConfigDecoder(ctrl)
				claudeDec.EXPECT().DecodeClient(gomock.Any()).DoAndReturn(func(f fields.Fields) ([]byte, error) {
					if err := f.CheckEmpty(); err != nil {
						return nil, err
					}
					return []byte(`{"description":"default"}`), nil
				})
				return map[string]OrchestratorClientConfigDecoder{
					"antigravity": agDec,
					"claude":      claudeDec,
				}
			},
			wantError:     "",
			wantAgentName: domainconfig.DefaultOrchestratorAgentName,
			wantClients: map[string][]byte{
				"antigravity": []byte(`{"description":"Custom"}`),
				"claude":      []byte(`{"description":"default"}`),
			},
			wantInstructions: mo.None[string](),
			wantHasInstr:     false,
		},
		{
			name: "null client mapping decodes as empty fields",
			yaml: "clients:\n  antigravity: null\n",
			setupClients: func(ctrl *gomock.Controller) map[string]OrchestratorClientConfigDecoder {
				dec := NewMockOrchestratorClientConfigDecoder(ctrl)
				dec.EXPECT().DecodeClient(gomock.Any()).DoAndReturn(func(f fields.Fields) ([]byte, error) {
					if err := f.CheckEmpty(); err != nil {
						return nil, err
					}
					return []byte(`{}`), nil
				})
				return map[string]OrchestratorClientConfigDecoder{"antigravity": dec}
			},
			wantError:        "",
			wantAgentName:    domainconfig.DefaultOrchestratorAgentName,
			wantClients:      map[string][]byte{"antigravity": []byte(`{}`)},
			wantInstructions: mo.None[string](),
			wantHasInstr:     false,
		},
		{
			name: "empty client mapping decodes as empty fields",
			yaml: "clients:\n  antigravity: {}\n",
			setupClients: func(ctrl *gomock.Controller) map[string]OrchestratorClientConfigDecoder {
				dec := NewMockOrchestratorClientConfigDecoder(ctrl)
				dec.EXPECT().DecodeClient(gomock.Any()).Return([]byte(`{}`), nil)
				return map[string]OrchestratorClientConfigDecoder{"antigravity": dec}
			},
			wantError:        "",
			wantAgentName:    domainconfig.DefaultOrchestratorAgentName,
			wantClients:      map[string][]byte{"antigravity": []byte(`{}`)},
			wantInstructions: mo.None[string](),
			wantHasInstr:     false,
		},
		{
			name: "unknown client rejected",
			yaml: "clients:\n  unknown: {}\n",
			setupClients: func(ctrl *gomock.Controller) map[string]OrchestratorClientConfigDecoder {
				return map[string]OrchestratorClientConfigDecoder{
					"antigravity": NewMockOrchestratorClientConfigDecoder(ctrl),
				}
			},
			wantError:        "unknown",
			wantAgentName:    "",
			wantClients:      nil,
			wantInstructions: mo.None[string](),
			wantHasInstr:     false,
		},
		{
			name: "client key lookup is exact lowercase without case-folding",
			yaml: "clients:\n  Antigravity: {}\n",
			setupClients: func(ctrl *gomock.Controller) map[string]OrchestratorClientConfigDecoder {
				return map[string]OrchestratorClientConfigDecoder{
					"antigravity": NewMockOrchestratorClientConfigDecoder(ctrl),
				}
			},
			wantError:        "Antigravity",
			wantAgentName:    "",
			wantClients:      nil,
			wantInstructions: mo.None[string](),
			wantHasInstr:     false,
		},
		{
			name: "non-mapping client entry rejected",
			yaml: "clients:\n  antigravity: [a, b]\n",
			setupClients: func(ctrl *gomock.Controller) map[string]OrchestratorClientConfigDecoder {
				return map[string]OrchestratorClientConfigDecoder{
					"antigravity": NewMockOrchestratorClientConfigDecoder(ctrl),
				}
			},
			wantError:        "expected a mapping",
			wantAgentName:    "",
			wantClients:      nil,
			wantInstructions: mo.None[string](),
			wantHasInstr:     false,
		},
		{
			name:             "non-mapping clients section rejected",
			yaml:             "clients: [antigravity]\n",
			setupClients:     nil,
			wantError:        "clients",
			wantAgentName:    "",
			wantClients:      nil,
			wantInstructions: mo.None[string](),
			wantHasInstr:     false,
		},
		{
			name: "client decoder error propagated",
			yaml: "clients:\n  antigravity:\n    bad: true\n",
			setupClients: func(ctrl *gomock.Controller) map[string]OrchestratorClientConfigDecoder {
				dec := NewMockOrchestratorClientConfigDecoder(ctrl)
				dec.EXPECT().DecodeClient(gomock.Any()).Return(nil, errors.New("bad option"))
				return map[string]OrchestratorClientConfigDecoder{"antigravity": dec}
			},
			wantError:        "bad option",
			wantAgentName:    "",
			wantClients:      nil,
			wantInstructions: mo.None[string](),
			wantHasInstr:     false,
		},
		{
			name:             "legacy top-level tools rejected by CheckEmpty",
			yaml:             "tools: [read_file]\n",
			setupClients:     nil,
			wantError:        "tools",
			wantAgentName:    "",
			wantClients:      nil,
			wantInstructions: mo.None[string](),
			wantHasInstr:     false,
		},
		{
			name:             "legacy top-level description rejected by CheckEmpty",
			yaml:             "description: Legacy description\n",
			setupClients:     nil,
			wantError:        "description",
			wantAgentName:    "",
			wantClients:      nil,
			wantInstructions: mo.None[string](),
			wantHasInstr:     false,
		},
		{
			name:             "blank agent_name rejected",
			yaml:             "agent_name: '   '\n",
			setupClients:     nil,
			wantError:        "agent_name",
			wantAgentName:    "",
			wantClients:      nil,
			wantInstructions: mo.None[string](),
			wantHasInstr:     false,
		},
		{
			name:             "agent_name with whitespace rejected",
			yaml:             "agent_name: 'my agent'\n",
			setupClients:     nil,
			wantError:        "agent_name",
			wantAgentName:    "",
			wantClients:      nil,
			wantInstructions: mo.None[string](),
			wantHasInstr:     false,
		},
		{
			name:             "agent_name with forward slash rejected",
			yaml:             "agent_name: 'dir/name'\n",
			setupClients:     nil,
			wantError:        "agent_name",
			wantAgentName:    "",
			wantClients:      nil,
			wantInstructions: mo.None[string](),
			wantHasInstr:     false,
		},
		{
			name:             "agent_name with backslash rejected",
			yaml:             "agent_name: 'dir\\name'\n",
			setupClients:     nil,
			wantError:        "agent_name",
			wantAgentName:    "",
			wantClients:      nil,
			wantInstructions: mo.None[string](),
			wantHasInstr:     false,
		},
		{
			name:             "agent_name dot rejected",
			yaml:             "agent_name: '.'\n",
			setupClients:     nil,
			wantError:        "agent_name",
			wantAgentName:    "",
			wantClients:      nil,
			wantInstructions: mo.None[string](),
			wantHasInstr:     false,
		},
		{
			name:             "agent_name dotdot rejected",
			yaml:             "agent_name: '..'\n",
			setupClients:     nil,
			wantError:        "agent_name",
			wantAgentName:    "",
			wantClients:      nil,
			wantInstructions: mo.None[string](),
			wantHasInstr:     false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange client decoders for this case.
			ctrl := gomock.NewController(t)
			var clients map[string]OrchestratorClientConfigDecoder
			if tc.setupClients != nil {
				clients = tc.setupClients(ctrl)
			}

			// Act: decode mapping into Fields, parse orchestrator agent config, and reject leftover keys.
			var nodes map[string]yaml.Node
			require.NoError(t, yaml.Unmarshal([]byte(tc.yaml), &nodes))
			f := fields.New("/isolated-config", nodes)
			got, err := readOrchestratorAgent(f, clients, true)
			if err == nil {
				err = f.CheckEmpty()
			}

			// Assert either expected validation error or exact parsed struct and instruction status.
			if tc.wantError != "" {
				require.ErrorContains(t, err, tc.wantError)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.wantAgentName, got.AgentName)
			if len(tc.wantClients) == 0 {
				require.Empty(t, got.Clients)
			} else {
				require.Equal(t, tc.wantClients, got.Clients)
			}
			require.Equal(t, tc.wantInstructions, got.instructions)
			require.Equal(t, tc.wantHasInstr, got.HasInstructions())
		})
	}
}
