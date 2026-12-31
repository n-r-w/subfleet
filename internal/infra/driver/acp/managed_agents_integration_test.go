//go:build integration

package acp

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"testing"

	"github.com/samber/mo"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/memory"
)

// managedProfileMock composes the mockgen-generated Profile and ManagedDefinitionProfile mocks.
type managedProfileMock struct {
	*MockProfile
	*MockManagedDefinitionProfile
}

// TestManagedAgentsMaterializePruneAndValidation exercises Materialize, Prune, retention, and validation errors.
func TestManagedAgentsMaterializePruneAndValidation(t *testing.T) {
	t.Parallel()

	// Arrange a service with a mockgen-backed profile supporting managed agent definitions.
	ctrl := gomock.NewController(t)
	agentsDir := t.TempDir()
	mockProf := &managedProfileMock{
		MockProfile:                  NewMockProfile(ctrl),
		MockManagedDefinitionProfile: NewMockManagedDefinitionProfile(ctrl),
	}
	svc := New(map[driver.ProfileKind]ProfileRegistration{
		driver.Antigravity: {
			Label:      "mock-acp",
			DefaultEnv: nil,
			Profile:    mockProf,
		},
	}, "test")

	cfg := policy.Config{
		Memory:               policy.MemoryConfig{},
		Port:                 0,
		Web:                  policy.WebConfig{},
		MaxDepth:             0,
		IdleTTLSeconds:       0,
		LogLevel:             "",
		LogMaxSizeMiB:        0,
		LogMaxArchives:       0,
		AutoArchiveAfterDays: 0,
		StateDir:             "",
		WorktreesDir:         "",
		WorktreeBranchPrefix: "",

		Backends: map[string]policy.Backend{
			"acp_b": {
				Driver:    driver.ACP,
				Profile:   driver.Antigravity,
				Bin:       "/bin/true",
				ExtraArgs: nil,
				Env:       nil,
				Settings:  nil,
			},
		},
		Agents: map[string]policy.Agent{
			"restricted": {
				MemoryScope:      memory.ScopeNone,
				MaxWaitSeconds:   mo.None[int](),
				Permissions:      policy.Permissions{},
				InitialWorkflow:  mo.None[string](),
				Backend:          "acp_b",
				Description:      "restricted worker",
				Model:            "",
				Thinking:         "",
				Instructions:     "be safe",
				InstructionsFile: "",
				Tools:            []string{"read_file"},
				ExcludeTools:     nil,
				Tags:             nil,
				IdleTTLSeconds:   0,
				Settings:         nil,
			},
		},
		ManagedOrchestrators: map[string]policy.ManagedOrchestrator{
			"restricted": {
				Backend:        "acp_b",
				Model:          "",
				Thinking:       "",
				Instructions:   "orchestrator rules",
				Tools:          mo.Some([]string{"read_file"}),
				ExcludeTools:   mo.None[[]string](),
				MaxWaitSeconds: mo.None[int](),
			},
			"unfiltered": {
				Backend:        "acp_b",
				Model:          "",
				Thinking:       "",
				Instructions:   "plain rules",
				Tools:          mo.None[[]string](),
				ExcludeTools:   mo.None[[]string](),
				MaxWaitSeconds: mo.None[int](),
			},
		},
		ManagedAgents:             nil,
		ManagedOrchestratorAgents: nil,
		OrchestratorInstructions:  "",
		ServerDriverSettings:      nil,
		Workflows:                 nil,
		Orchestrator:              policy.Permissions{},
	}

	mockProf.MockManagedDefinitionProfile.EXPECT().
		NeedsManagedDefinition([]string{"read_file"}, nil).
		Return(true).
		Times(2)
	mockProf.MockManagedDefinitionProfile.EXPECT().NeedsManagedDefinition(nil, nil).Return(false)
	mockProf.MockManagedDefinitionProfile.EXPECT().AgentsDir(gomock.Any()).Return(agentsDir, nil).Times(2)
	mockProf.MockManagedDefinitionProfile.EXPECT().DefinitionExtension().Return(".md").Times(2)
	mockProf.MockManagedDefinitionProfile.EXPECT().RenderDefinition(gomock.Any()).DoAndReturn(
		func(in DefinitionInput) (string, error) {
			return "---\nname: " + in.Name + "\ndescription: " + in.Description + "\n---\n" + in.Body + "\n", nil
		},
	).Times(4)

	// Act: Materialize writes separate delegated and managed orchestrator definitions even under the same name.
	managed, err := svc.Materialize(t.Context(), cfg)

	// Assert both namespaces materialized disjoint files and skipped the unfiltered managed orchestrator.
	require.NoError(t, err)
	require.Contains(t, managed.Agents, "restricted")
	require.Contains(t, managed.Orchestrators, "restricted")
	require.NotContains(t, managed.Orchestrators, "unfiltered")
	require.NotEqual(t, managed.Agents["restricted"], managed.Orchestrators["restricted"])

	roleMatches, err := filepath.Glob(filepath.Join(agentsDir, "subfleet-acp-restricted-*.md"))
	require.NoError(t, err)
	require.Len(t, roleMatches, 1)
	filePath := roleMatches[0]

	orchMatches, err := filepath.Glob(filepath.Join(agentsDir, "subfleet-acp-orch-restricted-*.md"))
	require.NoError(t, err)
	require.Len(t, orchMatches, 1)
	orchFilePath := orchMatches[0]
	orchBytes, err := os.ReadFile(orchFilePath)
	require.NoError(t, err)
	require.Contains(t, string(orchBytes), "description: Subfleet managed orchestrator.")
	require.Contains(t, string(orchBytes), "orchestrator rules")

	// Act: Prune with definitions retained (active orchestrator + retained role) preserves both files.
	retained := []driver.AgentReference{{
		Driver:     driver.ACP,
		Definition: managed.Agents["restricted"],
		Launch:     "",
	}}
	activeOrchCfg := policy.Config{
		Memory:               policy.MemoryConfig{},
		Port:                 0,
		Web:                  policy.WebConfig{},
		MaxDepth:             0,
		IdleTTLSeconds:       0,
		LogLevel:             "",
		LogMaxSizeMiB:        0,
		LogMaxArchives:       0,
		AutoArchiveAfterDays: 0,
		StateDir:             "",
		WorktreesDir:         "",
		WorktreeBranchPrefix: "",

		Backends: cfg.Backends,
		Agents:   map[string]policy.Agent{},
		ManagedOrchestrators: map[string]policy.ManagedOrchestrator{
			"restricted": cfg.ManagedOrchestrators["restricted"],
		},
		ManagedAgents:             nil,
		ManagedOrchestratorAgents: managed.Orchestrators,
		OrchestratorInstructions:  "",
		ServerDriverSettings:      nil,
		Workflows:                 nil,
		Orchestrator:              policy.Permissions{},
	}
	require.NoError(t, svc.Prune(t.Context(), activeOrchCfg, retained))

	// Assert both active orchestrator and retained role files remain on disk.
	_, statErr := os.Stat(filePath)
	require.NoError(t, statErr)
	_, statErr = os.Stat(orchFilePath)
	require.NoError(t, statErr)

	// Act: Prune removing the active orchestrator keeps it when retained via saved managed chat reference.
	emptyCfg := activeOrchCfg
	emptyCfg.ManagedOrchestrators = nil
	emptyCfg.ManagedOrchestratorAgents = nil
	require.NoError(t, svc.Prune(t.Context(), emptyCfg, []driver.AgentReference{
		{Driver: driver.ACP, Definition: managed.Orchestrators["restricted"], Launch: ""},
	}))

	// Assert the unreferenced role file was removed while the retained managed orchestrator file survived.
	_, statErr = os.Stat(filePath)
	require.ErrorIs(t, statErr, os.ErrNotExist)
	_, statErr = os.Stat(orchFilePath)
	require.NoError(t, statErr)

	// Act: Prune with a retained native agent name removes unreferenced orchestrator files too.
	snapBytes, err := json.Marshal(LaunchSnapshot{
		Profile:         driver.Antigravity,
		Executable:      "/bin/true",
		ExtraArgs:       nil,
		Env:             nil,
		Model:           "",
		Thinking:        "",
		Mode:            "",
		Instructions:    "",
		ManagedAgent:    "",
		BackendSettings: nil,
		RoleSettings:    nil,
	})
	require.NoError(t, err)
	mockProf.MockManagedDefinitionProfile.EXPECT().AgentsDir(gomock.Any()).Return(agentsDir, nil)
	mockProf.MockManagedDefinitionProfile.EXPECT().DefinitionExtension().Return(".md")
	mockProf.MockManagedDefinitionProfile.EXPECT().
		AgentNames(gomock.Any(), gomock.Any()).
		Return([]string{"custom-native"})

	require.NoError(t, svc.Prune(t.Context(), emptyCfg, []driver.AgentReference{{
		Driver:     driver.ACP,
		Definition: "",
		Launch:     string(snapBytes),
	}}))

	// Assert unreferenced materialized files were removed.
	_, statErr = os.Stat(orchFilePath)
	require.ErrorIs(t, statErr, os.ErrNotExist)

	// Act: Invalid definition extension and relative agents_dir are rejected during Materialize.
	mockProf.MockManagedDefinitionProfile.EXPECT().NeedsManagedDefinition([]string{"read_file"}, nil).Return(true)
	mockProf.MockManagedDefinitionProfile.EXPECT().AgentsDir(gomock.Any()).Return(agentsDir, nil)
	mockProf.MockManagedDefinitionProfile.EXPECT().DefinitionExtension().Return("../bad")
	_, err = svc.Materialize(t.Context(), cfg)
	require.Error(t, err)
	require.Contains(t, err.Error(), "invalid ACP definition extension")

	mockProf.MockManagedDefinitionProfile.EXPECT().NeedsManagedDefinition([]string{"read_file"}, nil).Return(true)
	mockProf.MockManagedDefinitionProfile.EXPECT().AgentsDir(gomock.Any()).Return("relative/dir", nil)
	mockProf.MockManagedDefinitionProfile.EXPECT().DefinitionExtension().Return(".md")
	_, err = svc.Materialize(t.Context(), cfg)
	require.Error(t, err)
	require.Contains(t, err.Error(), "invalid ACP managed definitions directory")
}
