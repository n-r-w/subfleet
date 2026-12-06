//go:build integration

package tmux

import (
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/driver/common"
	"github.com/n-r-w/subfleet/internal/usecase/session"
)

// TestManagedDefinitionIsolation verifies non-.md extensions, two-pass hash naming, rematerialization, and pruning.
func TestManagedDefinitionIsolation(t *testing.T) {
	t.Parallel()
	// Arrange a custom profile with a .toml extension and deterministic renderer.
	const kind driver.ProfileKind = "toml-term"
	agentsDir := t.TempDir()
	ctrl := gomock.NewController(t)
	prof := NewMockProfile(ctrl)
	prof.EXPECT().DefinitionExtension().Return(".toml").AnyTimes()
	prof.EXPECT().RenderDefinition(gomock.Any()).DoAndReturn(
		func(in DefinitionInput) (string, error) {
			return "name = " + in.Name + "\nbody = " + in.Body + "\n", nil
		},
	).AnyTimes()
	prof.EXPECT().AgentNames(gomock.Any(), gomock.Any()).DoAndReturn(
		func(agent string, _ []string) []string {
			if agent == "" {
				return nil
			}
			return []string{agent}
		},
	).AnyTimes()

	table, err := common.NewCompatibility("", nil, []common.Route[Profile]{
		{Since: "1.0.0", HandlerID: "h1", Verified: []string{"1.0.0"}, Operations: prof},
	})
	require.NoError(t, err)
	svc := New(t.TempDir(), map[driver.ProfileKind]ProfileRegistration{
		kind: {
			Label:            "TomlTerm",
			DefaultBin:       "toml-bin",
			DefaultDataDir:   t.TempDir(),
			DefaultAgentsDir: agentsDir,
			DefaultEnv:       nil,
			Compatibility:    table,
		},
	})

	backendSettingsBytes, err := json.Marshal(backendSettings{
		Columns:               80,
		Rows:                  24,
		AcknowledgmentTimeout: 5,
		PromptJitter:          0,
		DataDir:               t.TempDir(),
		AgentsDir:             agentsDir,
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
				Bin:       "toml-bin",
				ExtraArgs: nil,
				Env:       nil,
				Settings:  backendSettingsBytes,
			},
		},
		Agents: map[string]policy.Agent{
			"Worker Role": {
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
			"Orphan Role": {
				Backend:          "b",
				Description:      "Orphan",
				Model:            "",
				Thinking:         "",
				Instructions:     "Old instructions.",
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

	// Act by materializing both managed definitions.
	managed, err := svc.Materialize(t.Context(), cfg)
	require.NoError(t, err)
	rawDef := managed["Worker Role"]
	orphanDef := managed["Orphan Role"]
	require.NotEmpty(t, rawDef)
	require.NotEmpty(t, orphanDef)

	// Assert deterministic two-pass hash-derived naming and .toml file creation on disk.
	d, err := decodeDefinition(rawDef)
	require.NoError(t, err)
	orphan, err := decodeDefinition(orphanDef)
	require.NoError(t, err)
	expectedUnsigned := "name = Worker Role\nbody = Be concise.\n"
	expectedHash := sha256.Sum256([]byte(expectedUnsigned))
	require.Equal(t, fmt.Sprintf("subfleet-worker-role-%x", expectedHash[:4]), d.Name)
	require.Equal(t, ".toml", d.Extension)
	require.True(t, strings.HasSuffix(d.path(), ".toml"))
	content, err := os.ReadFile(d.path())
	require.NoError(t, err)
	require.Equal(t, "name = "+d.Name+"\nbody = Be concise.\n", string(content))

	// Assert cold Launch restores a missing saved .toml definition file even when the profile uses a different suffix.
	f := newFakeTmuxFixture(t)
	launchProf := NewMockProfile(ctrl)
	launchProf.EXPECT().DefinitionExtension().Return(".yaml").AnyTimes()
	launchProf.EXPECT().ValidateExtraArgs(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	launchProf.EXPECT().Arguments(gomock.Any()).Return([]string{"--agent", d.Name}, nil).AnyTimes()
	launchTable, err := common.NewCompatibility("", nil, []common.Route[Profile]{
		{Since: "1.0.0", HandlerID: "h1", Verified: []string{"1.0.0"}, Operations: launchProf},
	})
	require.NoError(t, err)
	launchSvc := New(f.logsDir, map[driver.ProfileKind]ProfileRegistration{
		kind: {
			Label:            "TomlTerm",
			DefaultBin:       f.fakeCLI,
			DefaultDataDir:   f.dir,
			DefaultAgentsDir: agentsDir,
			DefaultEnv:       nil,
			Compatibility:    launchTable,
		},
	})
	launchSnapBytes, err := json.Marshal(launchSnapshot{
		Profile:    kind,
		Terminal:   f.fakeTmux,
		Socket:     "subfleet-test",
		Executable: f.fakeCLI,
		Backend: backendSettings{
			Columns:               80,
			Rows:                  24,
			AcknowledgmentTimeout: 5,
			PromptJitter:          0,
			DataDir:               f.dir,
			AgentsDir:             agentsDir,
		},
		Env:       f.env,
		ExtraArgs: nil,
		Model:     "",
		Effort:    "",
		Mode:      "",
		Agent:     d.Name,
		CWD:       f.dir,
	})
	require.NoError(t, err)
	require.NoError(t, os.Remove(d.path()))
	events := make(chan session.DriverEvent, 8)
	drainCtx, stopDrain := context.WithCancel(t.Context())
	defer stopDrain()
	drainEvents(drainCtx, t, events)

	coldHandle, err := launchSvc.Launch(t.Context(), session.PreparedLaunch{
		Driver:           driver.TmuxSession,
		HandlerID:        "h1",
		InstalledVersion: "1.0.0",
		Snapshot:         launchSnapBytes,
		ManagedAgent:     rawDef,
	}, session.LaunchRequest{
		ID:          "sf-cold-def",
		Agent:       "Worker Role",
		Depth:       1,
		Epoch:       1,
		PhysicalCWD: f.dir,
		BackendID:   "conv-cold-1",
		Observation: "",
	}, events)
	require.NoError(t, err)
	t.Cleanup(func() { _ = coldHandle.Close() })
	restoredContent, err := os.ReadFile(d.path())
	require.NoError(t, err)
	require.Equal(t, d.Content, string(restoredContent))

	// Assert decodeDefinition rejects unsafe extensions.
	for _, badExt := range []string{"", ".", "..", "/md", `a\b`, "a/../b"} {
		badJSON, marshalErr := json.Marshal(definition{
			Name:      d.Name,
			Extension: badExt,
			Dir:       agentsDir,
			Content:   "x",
		})
		require.NoError(t, marshalErr)
		_, decErr := decodeDefinition(string(badJSON))
		require.Error(t, decErr)
	}

	// Assert retainNative uses the profile's default-route extension and Prune removes genuinely installed orphan.
	retainedPaths := make(map[string]struct{})
	require.NoError(t, svc.retainNative(retainedPaths, kind, agentsDir, "native-one", nil))
	require.Contains(t, retainedPaths, filepath.Join(agentsDir, "native-one.toml"))

	delete(cfg.Agents, "Orphan Role")
	cfg.ManagedAgents = map[string]string{"Worker Role": rawDef}
	require.NoError(t, svc.Prune(t.Context(), cfg, nil))
	_, err = os.Stat(d.path())
	require.NoError(t, err)
	_, err = os.Stat(orphan.path())
	require.ErrorIs(t, err, os.ErrNotExist)
}
