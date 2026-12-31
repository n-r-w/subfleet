//go:build !integration

package acp

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
)

// TestProtectedPaths delegates only this driver's installations to their registered profiles.
func TestProtectedPaths(t *testing.T) {
	t.Parallel()
	// Arrange an optional capability on a synthetic profile and a foreign backend.
	const kind driver.ProfileKind = "custom"
	prof := NewMockProtectedPathsProfile(gomock.NewController(t))

	svc := New(map[driver.ProfileKind]ProfileRegistration{kind: {
		Label: "custom", DefaultEnv: nil, Profile: prof,
	}}, "test")
	backend := config.Backend{
		Driver:    driver.ACP,
		Profile:   kind,
		Bin:       "bin",
		ExtraArgs: []string{"arg"},
		Env:       map[string]string{"KEY": "value"},
		Settings:  []byte(`x`),
	}
	other := backend
	other.Driver = driver.PiRPC
	cfg := config.Config{
		Memory:                    config.MemoryConfig{},
		Port:                      0,
		Web:                       config.WebConfig{},
		StateDir:                  "",
		MaxDepth:                  0,
		IdleTTLSeconds:            0,
		LogLevel:                  "",
		LogMaxSizeMiB:             0,
		LogMaxArchives:            0,
		AutoArchiveAfterDays:      0,
		WorktreesDir:              "",
		WorktreeBranchPrefix:      "",
		ManagedOrchestrators:      nil,
		ManagedAgents:             nil,
		ManagedOrchestratorAgents: nil,
		OrchestratorInstructions:  "",
		ServerDriverSettings:      nil,
		Workflows:                 nil,
		Orchestrator:              config.Permissions{},
		Backends:                  map[string]config.Backend{"own": backend, "other": other},
		Agents:                    nil,
	}
	prof.EXPECT().ProtectedRoots([]byte("x"), backend.Env, backend.ExtraArgs).Return([]string{"/root"})
	// Act with the active catalog configuration.
	roots := svc.ProtectedPaths(cfg)
	// Assert profile settings are unwrapped and the foreign installation is ignored.
	require.Equal(t, []string{"/root"}, roots)
}
