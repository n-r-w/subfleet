//go:build integration

package generic_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/generic"
)

// TestGenericConfigDecoding verifies required bin, opaque mode, tools rejection, and unknown key rejection.
func TestGenericConfigDecoding(t *testing.T) {
	t.Parallel()

	// Arrange an ACP config decoder with the generic profile.
	dec := acp.NewConfigDecoder(map[driver.ProfileKind]acp.ProfileRegistration{
		driver.Generic: generic.Registration(),
	})
	dir := t.TempDir()
	validYAML := `
server: {port: 0, state_dir: state, max_depth: 2}
backends:
  std:
    type: acp
    bin: /bin/true
    extra_args: ["--acp", "--flag"]
  explicit:
    type: acp
    profile: generic
    bin: /bin/true
agents:
  worker:
    backend: std
    description: test worker
    model: test-model
    thinking: high
    mode: custom-mode
    instructions: follow rules

`
	cfgPath := filepath.Join(dir, "valid.yaml")
	require.NoError(t, os.WriteFile(cfgPath, []byte(validYAML), 0o600))

	// Act by loading valid generic ACP configuration (both omitted and explicit profile).
	cfg, err := config.Load(cfgPath, map[driver.Kind]config.DriverConfigDecoder{
		driver.ACP: dec,
	}, nil, nil)

	// Assert both backends and agent loaded cleanly and generic backend settings stay nil.
	require.NoError(t, err)
	require.Equal(t, driver.Generic, cfg.Backends["std"].Profile)
	require.Equal(t, driver.Generic, cfg.Backends["explicit"].Profile)
	require.Equal(t, []string{"--acp", "--flag"}, cfg.Backends["std"].ExtraArgs)
	require.Nil(t, cfg.Backends["std"].Settings)
	require.Nil(t, cfg.Backends["explicit"].Settings)

	// Arrange invalid YAML cases: missing bin, tools, exclude_tools, agents_dir, use_agent, data_dir, unknown profile.
	invalidCases := map[string]string{
		"missing_bin": `
server: {port: 0, state_dir: state, max_depth: 2}
backends:
  std: { type: acp }
agents:
  w: {backend: std, description: d }
`,
		"tools_rejected": `
server: {port: 0, state_dir: state, max_depth: 2}
backends:
  std: { type: acp, bin: /bin/true }
agents:
  w: {backend: std, description: d, tools: [bash] }
`,
		"exclude_tools_rejected": `
server: {port: 0, state_dir: state, max_depth: 2}
backends:
  std: { type: acp, bin: /bin/true }
agents:
  w: {backend: std, description: d, exclude_tools: [bash] }
`,
		"agents_dir_rejected": `
server: {port: 0, state_dir: state, max_depth: 2}
backends:
  std: { type: acp, bin: /bin/true, agents_dir: /tmp }
agents:
  w: {backend: std, description: d }
`,
		"data_dir_rejected": `
server: {port: 0, state_dir: state, max_depth: 2}
backends:
  std: { type: acp, bin: /bin/true, data_dir: /tmp }
agents:
  w: {backend: std, description: d }
`,
		"use_agent_rejected": `
server: {port: 0, state_dir: state, max_depth: 2}
backends:
  std: { type: acp, bin: /bin/true }
agents:
  w: {backend: std, description: d, use_agent: custom }
`,
		"unknown_profile": `
server: {port: 0, state_dir: state, max_depth: 2}
backends:
  std: { type: acp, profile: nonexistent, bin: /bin/true }
agents:
  w: {backend: std, description: d }
`,
		"startup_retry_max_attempts_rejected": `
server: {port: 0, state_dir: state, max_depth: 2}
backends:
  std: { type: acp, profile: generic, bin: /bin/true, startup_retry_max_attempts: 2 }
agents:
  w: {backend: std, description: d }
`,
		"startup_retry_initial_delay_rejected": `
server: {port: 0, state_dir: state, max_depth: 2}
backends:
  std: { type: acp, profile: generic, bin: /bin/true, startup_retry_initial_delay_seconds: 0.5 }
agents:
  w: {backend: std, description: d }
`,
		"startup_retry_multiplier_rejected": `
server: {port: 0, state_dir: state, max_depth: 2}
backends:
  std: { type: acp, profile: generic, bin: /bin/true, startup_retry_multiplier: 2 }
agents:
  w: {backend: std, description: d }
`,
		"startup_retry_timeout_rejected": `
server: {port: 0, state_dir: state, max_depth: 2}
backends:
  std: { type: acp, profile: generic, bin: /bin/true, startup_retry_timeout_seconds: 10 }
agents:
  w: {backend: std, description: d }
`,
		"verification_retry_max_attempts_rejected": `
server: {port: 0, state_dir: state, max_depth: 2}
backends:
  std: { type: acp, profile: generic, bin: /bin/true, verification_retry_max_attempts: 2 }
agents:
  w: {backend: std, description: d }
`,
		"verification_retry_initial_delay_rejected": `
server: {port: 0, state_dir: state, max_depth: 2}
backends:
  std: { type: acp, profile: generic, bin: /bin/true, verification_retry_initial_delay_seconds: 1 }
agents:
  w: {backend: std, description: d }
`,
		"verification_retry_multiplier_rejected": `
server: {port: 0, state_dir: state, max_depth: 2}
backends:
  std: { type: acp, profile: generic, bin: /bin/true, verification_retry_multiplier: 2 }
agents:
  w: {backend: std, description: d }
`,
	}

	for name, body := range invalidCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(dir, name+".yaml")
			require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
			_, loadErr := config.Load(path, map[driver.Kind]config.DriverConfigDecoder{
				driver.ACP: dec,
			}, nil, nil)
			require.Error(t, loadErr)
		})
	}
}

// TestGenericAvailabilityMissingBinary verifies CheckAvailability returns an error for a missing executable.
func TestGenericAvailabilityMissingBinary(t *testing.T) {
	t.Parallel()

	// Arrange the generic profile and an empty PATH directory.
	p := generic.Registration().Profile

	// Act by probing a nonexistent binary name on the isolated PATH.
	avail := p.CheckAvailability(
		t.Context(),
		"definitely-missing-acp-binary-xyz",
		map[string]string{"PATH": t.TempDir()},
	)

	// Assert probing reports unavailability.
	require.Error(t, avail.Failure)
}
