//go:build integration

package tmux

import (
	"encoding/json/v2"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/driver/common"
)

// TestPruneEmptyStoreShortCircuitsAndNonEmptyValidates verifies empty-store Prune skips reference parsing
// while non-empty-store Prune validates retained references after real Materialize.
func TestPruneEmptyStoreShortCircuitsAndNonEmptyValidates(t *testing.T) {
	t.Parallel()

	// Arrange a Service with a mocked profile and an invalid retained launch reference.
	ctrl := gomock.NewController(t)
	prof := NewMockProfile(ctrl)
	prof.EXPECT().DefinitionExtension().Return(".md").AnyTimes()
	prof.EXPECT().AgentNames(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	prof.EXPECT().RenderDefinition(gomock.Any()).DoAndReturn(func(in DefinitionInput) (string, error) {
		return "name=" + in.Name + "\n" + in.Body, nil
	}).AnyTimes()

	table, err := common.NewCompatibility("", nil, []common.Route[Profile]{
		{Since: "1.0.0", HandlerID: "h1", Verified: []string{"1.0.0"}, Operations: prof},
	})
	require.NoError(t, err)

	const kind driver.ProfileKind = "test-prune"
	svc := New(t.TempDir(), map[driver.ProfileKind]ProfileRegistration{
		kind: {
			Label:            "TestPrune",
			DefaultBin:       "test-bin",
			DefaultDataDir:   t.TempDir(),
			DefaultAgentsDir: t.TempDir(),
			DefaultEnv:       nil,
			Compatibility:    table,
		},
	})

	invalidRef := []driver.AgentReference{{
		Driver:     driver.TmuxSession,
		Launch:     "{invalid json",
		Definition: "",
	}}

	// Act and Assert: empty store short-circuits before referencedPaths and returns nil.
	require.NoError(t, svc.Prune(t.Context(), policy.Config{}, invalidRef))

	// Arrange: materialize one managed agent in a real temp directory so the store becomes non-empty.
	backendSettingsBytes, err := json.Marshal(backendSettings{
		Columns:               80,
		Rows:                  24,
		AcknowledgmentTimeout: 5,
		PromptJitter:          0,
		DataDir:               t.TempDir(),
		AgentsDir:             t.TempDir(),
	})
	require.NoError(t, err)
	agentSettingsBytes, err := json.Marshal(agentSettings{
		UseAgent: "",
		Mode:     "",
	})
	require.NoError(t, err)
	cfg := policy.Config{
		Port:           0,
		MaxDepth:       0,
		IdleTTLSeconds: 0,
		LogLevel:       "",
		LogMaxSizeMiB:  0,
		LogMaxArchives: 0,
		StateDir:       "",
		Callers:        policy.Callers{},
		Backends: map[string]policy.Backend{
			"b": {
				Driver:    driver.TmuxSession,
				Profile:   kind,
				Bin:       "test-bin",
				ExtraArgs: nil,
				Env:       nil,
				Settings:  backendSettingsBytes,
			},
		},
		Agents: map[string]policy.Agent{
			"Worker": {
				Backend:          "b",
				Description:      "Test",
				Model:            "",
				Thinking:         "",
				Instructions:     "Be concise.",
				InstructionsFile: "",
				Tools:            nil,
				ExcludeTools:     nil,
				Tags:             nil,
				IdleTTLSeconds:   0,
				Settings:         agentSettingsBytes,
			},
		},
		ManagedAgents:        nil,
		ServerDriverSettings: nil,
	}

	_, err = svc.Materialize(t.Context(), cfg)
	require.NoError(t, err)

	// Act and Assert: non-empty store validates retained references and returns the decode error.
	err = svc.Prune(t.Context(), cfg, invalidRef)
	require.Error(t, err)
	require.Contains(t, err.Error(), "decode retained terminal selection")
}
