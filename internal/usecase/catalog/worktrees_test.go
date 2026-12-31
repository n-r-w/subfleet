//go:build !integration

package catalog

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/config"
)

// TestWorktreeBranchPrefix reads the prefix of each successive catalog publication.
func TestWorktreeBranchPrefix(t *testing.T) {
	t.Parallel()
	// Arrange successive validated snapshots.
	initial, candidate := configWithWorktreePrefix("wt/"), configWithWorktreePrefix("updated/")
	// Act by publishing the initial snapshot.
	service := New(initial, nil)
	// Assert the initial prefix is active.
	require.Equal(t, "wt/", service.WorktreeBranchPrefix())
	// Act by publishing a replacement snapshot.
	service.Publish(candidate)
	// Assert the prefix updates with the publication.
	require.Equal(t, "updated/", service.WorktreeBranchPrefix())
}

// configWithWorktreePrefix builds a snapshot with only the prefix relevant to this test.
func configWithWorktreePrefix(prefix string) config.Config {
	return config.Config{
		Memory:                    config.MemoryConfig{},
		OrchestratorInstructions:  "",
		Port:                      0,
		Web:                       config.WebConfig{},
		MaxDepth:                  0,
		IdleTTLSeconds:            0,
		LogLevel:                  "",
		LogMaxSizeMiB:             0,
		LogMaxArchives:            0,
		AutoArchiveAfterDays:      0,
		StateDir:                  "",
		WorktreesDir:              "",
		WorktreeBranchPrefix:      prefix,
		Orchestrator:              config.Permissions{},
		Workflows:                 nil,
		Backends:                  nil,
		Agents:                    nil,
		ManagedOrchestrators:      nil,
		ManagedAgents:             nil,
		ManagedOrchestratorAgents: nil,
		ServerDriverSettings:      nil,
	}
}
