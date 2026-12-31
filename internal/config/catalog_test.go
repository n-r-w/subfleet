//go:build !integration

package config

import (
	"strings"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"go.yaml.in/yaml/v3"

	"github.com/n-r-w/subfleet/internal/config/fields"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/memory"
)

// TestRegisteredAuthoredTypeRoutesAgent verifies that a registered type need not be known by shared YAML loading.
func TestRegisteredAuthoredTypeRoutesAgent(t *testing.T) {
	t.Parallel()
	// Arrange two installations and an agent using an authored decoder-specific name.
	const authored = `backends: {example: {type: custom, profile: "test"}, second: {type: custom}}
agents: {worker: {backend: example, description: Worker, memory_scope: workspace}}`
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
	})).DoAndReturn(
		func(f fields.Fields, agent policy.Agent, _ policy.Backend) ([]byte, error) {
			require.NoError(t, f.CheckEmpty())
			require.Equal(t, memory.ScopeWorkspace, agent.MemoryScope)
			return []byte(`{"enabled":true}`), nil
		},
	)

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

// TestMaxWaitSecondsYAML checks strict bounds in both launch sections, including roles without grants.
func TestMaxWaitSecondsYAML(t *testing.T) {
	t.Parallel()
	// Arrange absent, valid, and malformed wait limits.
	for _, tc := range []struct {
		name, field string
		want        mo.Option[int]
		invalid     bool
	}{
		{"absent", "", mo.None[int](), false},
		{"valid", ", max_wait_seconds: 300", mo.Some(300), false},
		{"zero", ", max_wait_seconds: 0", mo.None[int](), true},
		{"negative", ", max_wait_seconds: -10", mo.None[int](), true},
		{"fractional", ", max_wait_seconds: 1.5", mo.None[int](), true},
		{"string", `, max_wait_seconds: "300"`, mo.None[int](), true},
		{"boolean", ", max_wait_seconds: true", mo.None[int](), true},
		{"null", ", max_wait_seconds: null", mo.None[int](), true},
		{"overflow", ", max_wait_seconds: 9223372037", mo.None[int](), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Arrange distinct field sets since each decoder consumes its fields.
			decode := func(record string) fields.Fields {
				var nodes map[string]yaml.Node
				require.NoError(t, fields.Decode(strings.NewReader(record+tc.field+"}"), &nodes))
				return fields.New("/isolated-config", nodes)
			}

			// Act through the role and managed profile decoders.
			role, roleErr := readAgent(decode("{backend: local, description: Worker"), nil)
			choice, managedErr := readManagedChoice(decode("{backend: local"), "")

			// Assert valid values are retained and invalid scalars identify the key.
			if tc.invalid {
				require.ErrorContains(t, roleErr, "max_wait_seconds")
				require.ErrorContains(t, managedErr, "max_wait_seconds")
				return
			}
			require.NoError(t, roleErr)
			require.NoError(t, managedErr)
			require.Equal(t, tc.want, role.MaxWaitSeconds)
			require.Equal(t, tc.want, choice.MaxWaitSeconds)
		})
	}
}

// TestManagedToolsYAML verifies managed tools and exclude_tools decoding (omitted vs empty vs malformed).
func TestManagedToolsYAML(t *testing.T) {
	t.Parallel()

	// Arrange YAML variants covering omitted lists, populated lists, explicit empty lists, and malformed types.
	for _, tc := range []struct {
		name             string
		extra            string
		wantTools        mo.Option[[]string]
		wantExcludeTools mo.Option[[]string]
		wantErr          string
	}{
		{"omitted", "", mo.None[[]string](), mo.None[[]string](), ""},
		{
			"tools allowlist",
			", tools: [read_file, edit_file]",
			mo.Some([]string{"read_file", "edit_file"}),
			mo.None[[]string](),
			"",
		},
		{"exclude list", ", exclude_tools: [schedule]", mo.None[[]string](), mo.Some([]string{"schedule"}), ""},
		{"explicit empty tools", ", tools: []", mo.Some([]string{}), mo.None[[]string](), ""},
		{"explicit empty exclude", ", exclude_tools: []", mo.None[[]string](), mo.Some([]string{}), ""},
		{"invalid tools scalar", ", tools: read_file", mo.None[[]string](), mo.None[[]string](), "tools"},
		{"invalid exclude scalar", ", exclude_tools: 42", mo.None[[]string](), mo.None[[]string](), "exclude_tools"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var nodes map[string]yaml.Node
			require.NoError(t, fields.Decode(strings.NewReader("{backend: local"+tc.extra+"}"), &nodes))

			// Act through readManagedChoice.
			choice, err := readManagedChoice(fields.New("/isolated-config", nodes), "")

			// Assert decoded tool options distinguish None from Some(empty) and invalid values report their key.
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.wantTools, choice.Tools)
			require.Equal(t, tc.wantExcludeTools, choice.ExcludeTools)
		})
	}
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
