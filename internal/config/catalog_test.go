//go:build !integration

package config

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/config/fields"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
)

// TestBackendTypeAndProfileYAML checks two-level backend type and profile resolution rules.
func TestBackendTypeAndProfileYAML(t *testing.T) {
	t.Parallel()

	// Arrange accepted and rejected backend type and profile combinations.
	cases := []struct {
		name        string
		yaml        string
		omitDecoder driver.Kind
		wantDriver  driver.Kind
		wantProfile driver.ProfileKind
		wantError   string
	}{
		{
			name:        "pi without profile",
			yaml:        "backends: {example: {type: pi}}",
			omitDecoder: "",
			wantDriver:  driver.PiRPC,
			wantProfile: "",
			wantError:   "",
		},
		{
			name:        "codex without profile",
			yaml:        "backends: {example: {type: codex}}",
			omitDecoder: "",
			wantDriver:  driver.CodexAppServer,
			wantProfile: "",
			wantError:   "",
		},
		{
			name:        "tmux with antigravity profile",
			yaml:        "backends: {example: {type: tmux, profile: antigravity}}",
			omitDecoder: "",
			wantDriver:  driver.TmuxSession,
			wantProfile: driver.Antigravity,
			wantError:   "",
		},
		{
			name:        "acp defaults to generic profile",
			yaml:        "backends: {example: {type: acp}}",
			omitDecoder: "",
			wantDriver:  driver.ACP,
			wantProfile: driver.Generic,
			wantError:   "",
		},
		{
			name:        "acp with explicit generic profile",
			yaml:        "backends: {example: {type: acp, profile: generic}}",
			omitDecoder: "",
			wantDriver:  driver.ACP,
			wantProfile: driver.Generic,
			wantError:   "",
		},
		{
			name:        "acp with explicit antigravity profile",
			yaml:        "backends: {example: {type: acp, profile: antigravity}}",
			omitDecoder: "",
			wantDriver:  driver.ACP,
			wantProfile: driver.Antigravity,
			wantError:   "",
		},
		{
			name:        "pi rejects explicit profile",
			yaml:        "backends: {example: {type: pi, profile: antigravity}}",
			omitDecoder: "",
			wantDriver:  "",
			wantProfile: "",
			wantError:   `backend type "pi" does not support profile`,
		},
		{
			name:        "pi rejects empty profile",
			yaml:        `backends: {example: {type: pi, profile: ""}}`,
			omitDecoder: "",
			wantDriver:  "",
			wantProfile: "",
			wantError:   "profile must not be blank",
		},
		{
			name:        "codex rejects explicit profile",
			yaml:        "backends: {example: {type: codex, profile: generic}}",
			omitDecoder: "",
			wantDriver:  "",
			wantProfile: "",
			wantError:   `backend type "codex" does not support profile`,
		},
		{
			name:        "tmux requires profile",
			yaml:        "backends: {example: {type: tmux}}",
			omitDecoder: "",
			wantDriver:  "",
			wantProfile: "",
			wantError:   `backend type "tmux" requires profile`,
		},
		{
			name:        "tmux rejects empty profile",
			yaml:        `backends: {example: {type: tmux, profile: ""}}`,
			omitDecoder: "",
			wantDriver:  "",
			wantProfile: "",
			wantError:   "profile must not be blank",
		},
		{
			name:        "tmux rejects blank profile",
			yaml:        `backends: {example: {type: tmux, profile: "   "}}`,
			omitDecoder: "",
			wantDriver:  "",
			wantProfile: "",
			wantError:   "profile must not be blank",
		},
		{
			name:        "acp rejects empty profile",
			yaml:        `backends: {example: {type: acp, profile: ""}}`,
			omitDecoder: "",
			wantDriver:  "",
			wantProfile: "",
			wantError:   "profile must not be blank",
		},
		{
			name:        "acp rejects blank profile",
			yaml:        `backends: {example: {type: acp, profile: "   "}}`,
			omitDecoder: "",
			wantDriver:  "",
			wantProfile: "",
			wantError:   "profile must not be blank",
		},
		{
			name:        "legacy flat antigravity type rejected",
			yaml:        "backends: {example: {type: antigravity}}",
			omitDecoder: "",
			wantDriver:  "",
			wantProfile: "",
			wantError:   `unsupported backend type "antigravity"`,
		},
		{
			name:        "unknown backend type rejected",
			yaml:        "backends: {example: {type: unknown}}",
			omitDecoder: "",
			wantDriver:  "",
			wantProfile: "",
			wantError:   `unsupported backend type "unknown"`,
		},
		{
			name:        "missing driver decoder rejected",
			yaml:        "backends: {example: {type: acp}}",
			omitDecoder: driver.ACP,
			wantDriver:  "",
			wantProfile: "",
			wantError:   `no configuration decoder for "acp"`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Arrange mock driver decoders that verify consumed fields and echo the resolved backend.
			ctrl := gomock.NewController(t)
			mockDecoder := NewMockDriverConfigDecoder(ctrl)
			mockDecoder.EXPECT().DecodeBackend(gomock.Any(), gomock.Any()).DoAndReturn(
				func(f fields.Fields, backend policy.Backend) (policy.Backend, error) {
					if checkErr := f.CheckEmpty(); checkErr != nil {
						return policy.Backend{}, checkErr
					}
					if tc.wantError == "" {
						require.Equal(t, tc.wantDriver, backend.Driver)
						require.Equal(t, tc.wantProfile, backend.Profile)
					}
					return backend, nil
				},
			).AnyTimes()

			backends := map[driver.Kind]DriverConfigDecoder{
				driver.PiRPC:          mockDecoder,
				driver.CodexAppServer: mockDecoder,
				driver.TmuxSession:    mockDecoder,
				driver.ACP:            mockDecoder,
			}
			delete(backends, tc.omitDecoder)

			// Act through YAML decode and startup validation.
			doc := defaultDocument()
			err := fields.Decode(strings.NewReader(tc.yaml), &doc)
			var cfg policy.Config
			if err == nil {
				cfg, err = doc.validate("/isolated-config", decoders{
					backends:            backends,
					server:              nil,
					orchestratorClients: nil,
				})
			}

			// Assert either the expected validation error or the resolved driver and profile.
			if tc.wantError != "" {
				require.ErrorContains(t, err, tc.wantError)
				return
			}
			require.NoError(t, err)
			backend, ok := cfg.Backends["example"]
			require.True(t, ok)
			require.Equal(t, tc.wantDriver, backend.Driver)
			require.Equal(t, tc.wantProfile, backend.Profile)
		})
	}
}
