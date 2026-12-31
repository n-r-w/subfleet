//go:build integration

package tmux

import (
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/n-r-w/subfleet/internal/domain/execution"

	"github.com/samber/mo"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/infra/driver/compat"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestManagedDefinitionIsolation verifies non-.md extensions, two-pass hash naming, rematerialization, and pruning.
func TestManagedDefinitionIsolation(t *testing.T) {
	t.Parallel()
	// Arrange a custom profile with a .toml extension and deterministic renderer.
	const kind driver.ProfileKind = "toml-term"
	agentsDir := t.TempDir()
	ctrl := gomock.NewController(t)
	prof := &managedProfileMock{
		MockProfile:                  NewMockProfile(ctrl),
		MockManagedDefinitionProfile: NewMockManagedDefinitionProfile(ctrl),
	}
	prof.MockManagedDefinitionProfile.EXPECT().NeedsManagedDefinition(gomock.Any()).Return(true).AnyTimes()
	prof.MockManagedDefinitionProfile.EXPECT().AgentsDir(gomock.Any()).Return(agentsDir, nil).AnyTimes()
	prof.MockManagedDefinitionProfile.EXPECT().DefinitionExtension().Return(".toml").AnyTimes()
	prof.MockManagedDefinitionProfile.EXPECT().RenderDefinition(gomock.Any()).DoAndReturn(
		func(in DefinitionInput) (string, error) {
			return "name = " + in.Name + "\nbody = " + in.Body + "\n", nil
		},
	).AnyTimes()
	prof.MockManagedDefinitionProfile.EXPECT().AgentNames(gomock.Any(), gomock.Any()).DoAndReturn(
		func(roleSettings []byte, _ []string) []string {
			if len(roleSettings) == 0 {
				return nil
			}
			return []string{string(roleSettings)}
		},
	).AnyTimes()

	table, err := compat.NewCompatibility("", nil, []compat.Route[Profile]{
		{Since: "1.0.0", HandlerID: "h1", Verified: []string{"1.0.0"}, Operations: prof},
	})
	require.NoError(t, err)
	svc := New(map[driver.ProfileKind]ProfileRegistration{
		kind: {
			Label:         "TomlTerm",
			DefaultEnv:    nil,
			Compatibility: table,
		},
	})

	backendSettingsBytes, err := json.Marshal(backendSettings{
		Columns:               80,
		Rows:                  24,
		AcknowledgmentTimeout: 5,
		PromptJitter:          0,
		ProfileSettings:       []byte(`{}`),
	})
	require.NoError(t, err)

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
				MemoryScope:      memory.ScopeNone,
				MaxWaitSeconds:   mo.None[int](),
				Permissions:      policy.Permissions{},
				InitialWorkflow:  mo.None[string](),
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
				Settings:         nil,
			},
			"Orphan Role": {
				MemoryScope:      memory.ScopeNone,
				MaxWaitSeconds:   mo.None[int](),
				Permissions:      policy.Permissions{},
				InitialWorkflow:  mo.None[string](),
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
				Settings:         nil,
			},
		},
		ManagedOrchestrators:      nil,
		ManagedAgents:             nil,
		ManagedOrchestratorAgents: nil,
		OrchestratorInstructions:  "",
		ServerDriverSettings:      nil,
		Workflows:                 nil,
		Orchestrator:              policy.Permissions{},
	}

	// Act by materializing both managed definitions.
	managed, err := svc.Materialize(t.Context(), cfg)
	require.NoError(t, err)
	rawDef := managed.Agents["Worker Role"]
	orphanDef := managed.Agents["Orphan Role"]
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
	require.True(t, strings.HasSuffix(d.Path(), ".toml"))
	content, err := os.ReadFile(d.Path())
	require.NoError(t, err)
	require.Equal(t, "name = "+d.Name+"\nbody = Be concise.\n", string(content))

	// Assert cold Launch restores a missing saved .toml definition file even when the profile uses a different suffix.
	f := newFakeTmuxFixture(t)
	launchSess := NewMockSession(ctrl)
	launchSess.EXPECT().State().Return([]byte(`{}`), nil).AnyTimes()
	launchSess.EXPECT().Arguments().Return([]string{"--agent", d.Name}, nil).AnyTimes()
	launchSess.EXPECT().Close().Return(nil).AnyTimes()
	launchProf := &managedProfileMock{
		MockProfile:                  NewMockProfile(ctrl),
		MockManagedDefinitionProfile: NewMockManagedDefinitionProfile(ctrl),
	}
	launchProf.MockManagedDefinitionProfile.EXPECT().DefinitionExtension().Return(".yaml").AnyTimes()
	launchProf.MockManagedDefinitionProfile.EXPECT().AgentsDir(gomock.Any()).Return(agentsDir, nil).AnyTimes()
	launchProf.MockProfile.EXPECT().ValidateLaunch(gomock.Any()).Return(nil).AnyTimes()
	launchProf.MockProfile.EXPECT().PrepareSession(gomock.Any(), gomock.Any()).Return(launchSess, nil).AnyTimes()
	launchTable, err := compat.NewCompatibility("", nil, []compat.Route[Profile]{
		{Since: "1.0.0", HandlerID: "h1", Verified: []string{"1.0.0"}, Operations: launchProf},
	})
	require.NoError(t, err)
	launchSvc := New(map[driver.ProfileKind]ProfileRegistration{
		kind: {
			Label:         "TomlTerm",
			DefaultEnv:    nil,
			Compatibility: launchTable,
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
			ProfileSettings:       []byte(`{}`),
		},
		Env:          f.env,
		ExtraArgs:    nil,
		Model:        "",
		Effort:       "",
		ManagedAgent: d.Name,
		RoleSettings: nil,
		CWD:          f.dir,
	})
	require.NoError(t, err)
	require.NoError(t, os.Remove(d.Path()))
	prepared := executionuc.PreparedLaunch{
		Driver:           driver.TmuxSession,
		HandlerID:        "h1",
		InstalledVersion: "1.0.0",
		Snapshot:         launchSnapBytes,
		ManagedAgent:     rawDef,
	}
	req := executionuc.LaunchRequest{
		ID:           "sf-cold-def",
		AttemptID:    17,
		Agent:        "Worker Role",
		Depth:        1,
		Epoch:        1,
		PhysicalCWD:  f.dir,
		BackendID:    "conv-cold-1",
		Observation:  "",
		SessionUsage: mo.None[execution.SessionUsage](),
	}

	// Act by granting session preparation but denying restoration of the saved file.
	denied := make(chan executionuc.DriverEvent)
	first := true
	replyToEffects(t, denied, req.Epoch, req.AttemptID, func(event executionuc.DriverEvent) error {
		if event.Kind == executionuc.PrepareEffect && first {
			first = false
			return nil
		}
		return executionuc.ErrStaleHandle
	})
	_, err = launchSvc.Launch(t.Context(), prepared, req, denied)
	close(denied)
	// Assert the definition and pane were not created.
	require.ErrorIs(t, err, executionuc.ErrStaleHandle)
	require.NoFileExists(t, d.Path())
	require.NoFileExists(t, f.argvFile)

	// Act with both preparation grants for a new cold acquisition.
	events := make(chan executionuc.DriverEvent, 8)
	drainCtx, stopDrain := context.WithCancel(t.Context())
	defer stopDrain()
	drainEvents(drainCtx, t, events)
	req.AttemptID++
	coldHandle, err := launchSvc.Launch(t.Context(), prepared, req, events)
	// Assert the original extension and content are preserved.
	require.NoError(t, err)
	t.Cleanup(func() { _ = coldHandle.Close() })
	restoredContent, err := os.ReadFile(d.Path())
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
	require.NoError(t, svc.retainNative(retainedPaths, kind, []byte(`{}`), []byte("native-one"), nil))
	require.Contains(t, retainedPaths, filepath.Join(agentsDir, "native-one.toml"))

	delete(cfg.Agents, "Orphan Role")
	cfg.ManagedAgents = map[string]string{"Worker Role": rawDef}
	require.NoError(t, svc.Prune(t.Context(), cfg, nil))
	_, err = os.Stat(d.Path())
	require.NoError(t, err)
	_, err = os.Stat(orphan.Path())
	require.ErrorIs(t, err, os.ErrNotExist)
}

// TestNonManagedProfileAndLaunchCleanup verifies non-managed profiles, validateManagedDir, and Launch cleanup.
func TestNonManagedProfileAndLaunchCleanup(t *testing.T) {
	t.Parallel()

	// Arrange a profile that does NOT implement ManagedDefinitionProfile.
	const kind driver.ProfileKind = "plain-term"
	f := newFakeTmuxFixture(t)
	ctrl := gomock.NewController(t)
	plainProf := NewMockProfile(ctrl)
	table, err := compat.NewCompatibility("", nil, []compat.Route[Profile]{
		{Since: "1.0.0", HandlerID: "h1", Verified: []string{"1.0.0"}, Operations: plainProf},
	})
	require.NoError(t, err)
	svc := New(map[driver.ProfileKind]ProfileRegistration{
		kind: {
			Label:         "PlainTerm",
			DefaultEnv:    nil,
			Compatibility: table,
		},
	})

	// Act: Materialize and retainNative skip profiles without ManagedDefinitionProfile.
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
			"b": {
				Driver:    driver.TmuxSession,
				Profile:   kind,
				Bin:       f.fakeCLI,
				ExtraArgs: nil,
				Env:       nil,
				Settings:  f.backendSettingsBytes,
			},
		},
		Agents: map[string]policy.Agent{
			"worker": {
				MemoryScope:      memory.ScopeNone,
				MaxWaitSeconds:   mo.None[int](),
				Permissions:      policy.Permissions{},
				InitialWorkflow:  mo.None[string](),
				Backend:          "b",
				Description:      "plain",
				Model:            "",
				Thinking:         "",
				Instructions:     "work",
				InstructionsFile: "",
				Tools:            nil,
				ExcludeTools:     nil,
				Tags:             nil,
				IdleTTLSeconds:   0,
				Settings:         nil,
			},
		},
		ManagedOrchestrators:      nil,
		ManagedAgents:             nil,
		ManagedOrchestratorAgents: nil,
		OrchestratorInstructions:  "",
		ServerDriverSettings:      nil,
		Workflows:                 nil,
		Orchestrator:              policy.Permissions{},
	}
	managed, err := svc.Materialize(t.Context(), cfg)
	require.NoError(t, err)
	require.Empty(t, managed.Agents)
	require.Empty(t, managed.Orchestrators)

	paths := make(map[string]struct{})
	require.NoError(t, svc.retainNative(paths, kind, []byte(`{}`), nil, nil))
	require.Empty(t, paths)

	// Act and Assert: validateManagedDir rejects profiles without ManagedDefinitionProfile and mismatched dirs.
	dirA := t.TempDir()
	dirB := t.TempDir()
	savedDef := definition{
		Name:      "subfleet-worker-12345678",
		Extension: ".md",
		Dir:       dirA,
		Content:   "body",
	}
	snap := launchSnapshot{
		Profile:    kind,
		Terminal:   f.fakeTmux,
		Socket:     "subfleet-test",
		Executable: f.fakeCLI,
		Backend: backendSettings{
			Columns:               80,
			Rows:                  24,
			AcknowledgmentTimeout: 5,
			PromptJitter:          0,
			ProfileSettings:       nil,
		},
		Env:          f.env,
		ExtraArgs:    nil,
		Model:        "",
		Effort:       "",
		ManagedAgent: savedDef.Name,
		RoleSettings: nil,
		CWD:          f.dir,
	}
	require.ErrorContains(t, validateManagedDir(plainProf, snap, savedDef), "does not support managed definitions")

	managedProf := &managedProfileMock{
		MockProfile:                  NewMockProfile(ctrl),
		MockManagedDefinitionProfile: NewMockManagedDefinitionProfile(ctrl),
	}
	managedProf.MockManagedDefinitionProfile.EXPECT().AgentsDir(gomock.Any()).Return(dirB, nil).Times(1)
	require.ErrorContains(t, validateManagedDir(managedProf, snap, savedDef), "invalid managed definition")

	// Act and Assert: Service.Launch closes the prepared session when sess.Arguments fails.
	failSess := NewMockSession(ctrl)
	failSess.EXPECT().Arguments().Return(nil, errors.New("argv build failed")).Times(1)
	failSess.EXPECT().Close().Return(nil).Times(1)
	plainProf.EXPECT().ValidateLaunch(gomock.Any()).Return(nil).Times(1)
	plainProf.EXPECT().PrepareSession(gomock.Any(), gomock.Any()).Return(failSess, nil).Times(1)

	snap.ManagedAgent = ""
	snapBytes, err := json.Marshal(snap)
	require.NoError(t, err)
	events := make(chan executionuc.DriverEvent)
	drainEvents(t.Context(), t, events)
	_, err = svc.Launch(t.Context(), executionuc.PreparedLaunch{
		Driver:           driver.TmuxSession,
		HandlerID:        "h1",
		InstalledVersion: "1.0.0",
		Snapshot:         snapBytes,
		ManagedAgent:     "",
	}, executionuc.LaunchRequest{
		ID:           "sf-fail-args",
		AttemptID:    17,
		Agent:        "worker",
		Depth:        1,
		Epoch:        1,
		PhysicalCWD:  f.dir,
		BackendID:    "",
		Observation:  "",
		SessionUsage: mo.None[execution.SessionUsage](),
	}, events)
	require.ErrorContains(t, err, "argv build failed")
}
