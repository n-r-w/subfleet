//go:build !integration

package config

import (
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/config/fields"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
)

// TestRegisteredAuthoredTypeRoutesAgent verifies that a registered type need not be known by shared YAML loading.
func TestRegisteredAuthoredTypeRoutesAgent(t *testing.T) {
	t.Parallel()
	// Arrange two installations and an agent using an authored decoder-specific name.
	const authored = `backends: {example: {type: custom, profile: "test"}, second: {type: custom}}
agents: {worker: {backend: example, description: Worker}}`
	ctrl := gomock.NewController(t)
	decoder := NewMockDriverConfigDecoder(ctrl)
	decoder.EXPECT().AuthoredType().Return("custom")
	decoder.EXPECT().DecodeBackend(gomock.Any(), gomock.Any(), mo.Some(driver.ProfileKind("test"))).DoAndReturn(
		func(_ fields.Fields, backend policy.Backend, profile mo.Option[driver.ProfileKind]) (policy.Backend, error) {
			backend.Profile = profile.OrEmpty()
			return backend, nil
		},
	)
	decoder.EXPECT().DecodeBackend(gomock.Any(), gomock.Any(), mo.None[driver.ProfileKind]()).DoAndReturn(
		func(_ fields.Fields, backend policy.Backend, _ mo.Option[driver.ProfileKind]) (policy.Backend, error) {
			return backend, nil
		},
	)
	decoder.EXPECT().DecodeAgent(gomock.Any(), gomock.Any(), gomock.Cond(func(backend policy.Backend) bool {
		return backend.Driver == driver.PiRPC && backend.Profile == "test"
	})).Return([]byte(`{"enabled":true}`), nil)

	// Act through YAML decode and catalog validation.
	doc := defaultDocument()
	require.NoError(t, fields.Decode(strings.NewReader(authored), &doc))
	cfg, err := doc.validate("/isolated-config", decoders{
		backends:            map[driver.Kind]DriverConfigDecoder{driver.PiRPC: decoder},
		server:              nil,
		orchestratorClients: nil,
	})

	// Assert the runtime key and decoded agent settings were retained.
	require.NoError(t, err)
	require.Equal(t, driver.PiRPC, cfg.Backends["example"].Driver)
	require.Equal(t, driver.ProfileKind("test"), cfg.Backends["example"].Profile)
	require.JSONEq(t, `{"enabled":true}`, string(cfg.Agents["worker"].Settings))
}

// TestBackendTypeAndProfileYAML checks shared input validation before backend-specific decoding.
func TestBackendTypeAndProfileYAML(t *testing.T) {
	t.Parallel()
	// Arrange all registered backend types, each expecting no decode call on invalid YAML.
	registered := map[driver.Kind]string{
		driver.PiRPC: "pi", driver.CodexAppServer: "codex", driver.TmuxSession: "tmux", driver.ACP: "acp",
	}
	for _, name := range []string{"pi", "codex", "tmux", "acp", "unknown"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for _, profile := range []string{`""`, `"   "`, `"generic"`} {
				if name != "unknown" && profile == `"generic"` {
					continue
				}
				// Arrange a decoder catalog and an invalid backend.
				ctrl := gomock.NewController(t)
				backends := make(map[driver.Kind]DriverConfigDecoder, len(registered))
				for kind, authored := range registered {
					decoder := NewMockDriverConfigDecoder(ctrl)
					decoder.EXPECT().AuthoredType().Return(authored)
					backends[kind] = decoder
				}
				doc := defaultDocument()
				input := "backends: {example: {type: " + name + ", profile: " + profile + "}}"
				require.NoError(t, fields.Decode(strings.NewReader(input), &doc))

				// Act through the shared configuration entry point.
				_, err := doc.validate("/isolated-config", decoders{
					backends:            backends,
					server:              nil,
					orchestratorClients: nil,
				})

				// Assert generic YAML diagnostics are unchanged and do not reach the backend decoder.
				if profile == `"generic"` {
					require.ErrorContains(t, err, `unsupported backend type "unknown"`)
				} else {
					require.ErrorContains(t, err, "profile must not be blank")
				}
			}
		})
	}
}
