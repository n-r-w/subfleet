//go:build integration

package tmux

import (
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"sync/atomic"
	"testing"

	"github.com/n-r-w/subfleet/internal/domain/execution"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/infra/driver/compat"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestTwoRouteTmuxRecoveryAndErrors verifies saved-handler recovery, drain, dead-pane labels, and error paths.
func TestTwoRouteTmuxRecoveryAndErrors(t *testing.T) {
	t.Parallel()
	// Arrange a two-route tmux service with v1 and v2 restore hooks.
	f := newFakeTmuxFixture(t)
	ctrl := gomock.NewController(t)
	var v1RestoreCalls, v2RestoreCalls atomic.Int32
	var v1ValidateCalls, v1ReleaseCalls, v2ValidateCalls, v2ReleaseCalls atomic.Int32

	v1Sess := NewMockSession(ctrl)
	v1Sess.EXPECT().Identity(gomock.Any(), gomock.Any()).Return("conv-1", nil).AnyTimes()
	v1Sess.EXPECT().Restore(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(context.Context, string, string, bool) (Observer, error) {
			v1RestoreCalls.Add(1)
			var obs Observer
			return obs, nil
		},
	).AnyTimes()
	v1Sess.EXPECT().Close().Return(nil).AnyTimes()

	v1 := NewMockProfile(ctrl)
	v1.EXPECT().ValidateLaunch(gomock.Any()).Return(nil).AnyTimes()
	v1.EXPECT().ValidateRuntime(gomock.Any(), gomock.Any()).DoAndReturn(func(_ string, state []byte) error {
		v1ValidateCalls.Add(1)
		if string(state) == `"bad"` {
			return errors.New("invalid v1 runtime state")
		}
		return nil
	}).AnyTimes()
	v1.EXPECT().ReleaseRuntime(gomock.Any(), gomock.Any()).DoAndReturn(func(string, []byte) error {
		v1ReleaseCalls.Add(1)
		return nil
	}).AnyTimes()
	v1.EXPECT().RestoreSession(gomock.Any(), gomock.Any(), gomock.Any()).Return(v1Sess, nil).AnyTimes()

	v2Sess := NewMockSession(ctrl)
	v2Sess.EXPECT().Identity(gomock.Any(), gomock.Any()).Return("conv-1", nil).AnyTimes()
	v2Sess.EXPECT().Ready(gomock.Any(), false).Return(Readiness{
		Ready:      true,
		WaitingFor: "",
	}, nil).AnyTimes()
	v2Sess.EXPECT().Restore(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(context.Context, string, string, bool) (Observer, error) {
			v2RestoreCalls.Add(1)
			obs := NewMockObserver(ctrl)
			obs.EXPECT().Observe(gomock.Any(), false).Return(Observation{
				Progress: nil,
				Result: mo.Some(Result{
					Response:     "",
					Failure:      nil,
					Stopped:      true,
					NonResumable: false,
					Progress:     nil,
				}),
				Checkpoint: "",
				Idle:       true,
			}, nil).AnyTimes()
			return obs, nil
		},
	).AnyTimes()
	v2Sess.EXPECT().Close().Return(nil).AnyTimes()

	v2 := NewMockProfile(ctrl)
	v2.EXPECT().ValidateLaunch(gomock.Any()).Return(nil).AnyTimes()
	v2.EXPECT().ValidateRuntime(gomock.Any(), gomock.Any()).DoAndReturn(func(_ string, state []byte) error {
		v2ValidateCalls.Add(1)
		if string(state) == `"bad"` {
			return errors.New("invalid v2 runtime state")
		}
		return nil
	}).AnyTimes()
	v2.EXPECT().ReleaseRuntime(gomock.Any(), gomock.Any()).DoAndReturn(func(string, []byte) error {
		v2ReleaseCalls.Add(1)
		return nil
	}).AnyTimes()
	v2.EXPECT().RestoreSession(gomock.Any(), gomock.Any(), gomock.Any()).Return(v2Sess, nil).AnyTimes()

	table, err := compat.NewCompatibility("", nil, []compat.Route[Profile]{
		{Since: "1.0.0", HandlerID: "v1-term", Verified: []string{"1.0.0"}, Operations: v1},
		{Since: "2.0.0", HandlerID: "v2-term", Verified: []string{"2.0.0"}, Operations: v2},
	})
	require.NoError(t, err)
	var emptyTable compat.Compatibility[Profile]
	svc := New(map[driver.ProfileKind]ProfileRegistration{
		testProfileKind: {
			Label:         "CustomTerm",
			DefaultEnv:    nil,
			Compatibility: table,
		},
		"empty": {
			Label:         "Empty",
			DefaultEnv:    nil,
			Compatibility: emptyTable,
		},
	})

	require.NoError(t, os.WriteFile(f.versionFile, []byte("2.0.0\n"), 0o600))
	preparedV2, err := svc.PrepareLaunch(t.Context(), f.launchSettings(nil), f.dir)
	require.NoError(t, err)

	runtimeJSON, err := json.Marshal(retainedRuntime{
		Target:       f.paneTarget,
		ProfileState: []byte(`{}`),
		PaneIdentity: f.paneMatch,
		SocketPath:   "/tmp/subfleet-test",
		InputPending: false,
	})
	require.NoError(t, err)

	events := make(chan executionuc.DriverEvent, 16)
	drainCtx, stopDrain := context.WithCancel(t.Context())
	defer stopDrain()
	drainEvents(drainCtx, t, events)

	// Act and Assert older saved handler v1-term on saved version 2.0.0 resolves v1-term.
	oldHandlerOnNewVer := preparedV2
	oldHandlerOnNewVer.HandlerID = "v1-term"
	oldHandlerOnNewVer.InstalledVersion = "2.0.0"
	recoveredV1, err := svc.Recover(t.Context(), executionuc.RecoveryRequest{
		Operation:  executionuc.ReattachSettled,
		Epoch:      1,
		BackendID:  "conv-1",
		Checkpoint: "",
		Resource: executionuc.RetainedResource{
			Launch:  oldHandlerOnNewVer,
			Runtime: string(runtimeJSON),
		},
	}, events)
	require.NoError(t, err)
	require.NotNil(t, recoveredV1.Handle)
	require.Equal(t, int32(1), v1RestoreCalls.Load())
	require.Equal(t, int32(1), v1ValidateCalls.Load())
	require.Zero(t, v2ValidateCalls.Load())

	// Act and Assert ReleaseResource for a v1-term retained resource invokes v1.ReleaseRuntime, not v2.
	require.NoError(t, svc.ReleaseResource(t.Context(), executionuc.RetainedResource{
		Launch:  oldHandlerOnNewVer,
		Runtime: string(runtimeJSON),
	}))
	require.Equal(t, int32(1), v1ReleaseCalls.Load())
	require.Zero(t, v2ReleaseCalls.Load())
	require.NoError(t, os.WriteFile(f.paneDeadFile, []byte("0"), 0o600))

	// Act and Assert invalid ProfileState is rejected during savedHandle before pane inspection.
	badStateJSON, err := json.Marshal(retainedRuntime{
		Target:       f.paneTarget,
		ProfileState: []byte(`"bad"`),
		PaneIdentity: f.paneMatch,
		SocketPath:   "/tmp/subfleet-test",
		InputPending: false,
	})
	require.NoError(t, err)
	_, err = svc.Recover(t.Context(), executionuc.RecoveryRequest{
		Operation:  executionuc.InspectRetained,
		Epoch:      0,
		BackendID:  "",
		Checkpoint: "",
		Resource: executionuc.RetainedResource{
			Launch:  oldHandlerOnNewVer,
			Runtime: string(badStateJSON),
		},
	}, nil)
	require.ErrorContains(t, err, "invalid v1 runtime state")

	// Act and Assert DrainInterrupted on v2 does not resend InterruptKey.
	drainedV2, err := svc.Recover(t.Context(), executionuc.RecoveryRequest{
		Operation:  executionuc.DrainInterrupted,
		Epoch:      1,
		BackendID:  "conv-1",
		Checkpoint: "",
		Resource: executionuc.RetainedResource{
			Launch:  preparedV2,
			Runtime: string(runtimeJSON),
		},
	}, events)
	require.NoError(t, err)
	require.NotNil(t, drainedV2.Handle)
	require.Equal(t, int32(1), v2RestoreCalls.Load())
	_, statErr := os.Stat(f.keysFile)
	require.ErrorIs(t, statErr, os.ErrNotExist)

	// Act and Assert unsupported saved handler allows InspectRetained and returns handle on ReattachSettled.
	badLaunch := preparedV2
	badLaunch.HandlerID = "removed-term"
	inspected, err := svc.Recover(t.Context(), executionuc.RecoveryRequest{
		Operation:  executionuc.InspectRetained,
		Epoch:      0,
		BackendID:  "",
		Checkpoint: "",
		Resource: executionuc.RetainedResource{
			Launch:  badLaunch,
			Runtime: string(runtimeJSON),
		},
	}, nil)
	require.NoError(t, err)
	require.NotNil(t, inspected.Handle)

	reattachBad, err := svc.Recover(t.Context(), executionuc.RecoveryRequest{
		Operation:  executionuc.ReattachSettled,
		Epoch:      1,
		BackendID:  "conv-1",
		Checkpoint: "",
		Resource: executionuc.RetainedResource{
			Launch:  badLaunch,
			Runtime: string(runtimeJSON),
		},
	}, nil)
	require.EqualError(t, err, `unsupported saved handler "removed-term" for CLI version "2.0.0"`)
	require.NotNil(t, reattachBad.Handle)
	require.NoError(t, svc.ReleaseResource(t.Context(), executionuc.RetainedResource{
		Launch:  badLaunch,
		Runtime: string(runtimeJSON),
	}))
	require.Equal(t, int32(1), v2ReleaseCalls.Load())

	// Act and Assert dead pane formats diagnostic using registered profile label.
	require.NoError(t, os.WriteFile(f.paneDeadFile, []byte("1"), 0o600))
	deadRes, err := svc.Recover(t.Context(), executionuc.RecoveryRequest{
		Operation:  executionuc.InspectRetained,
		Epoch:      0,
		BackendID:  "",
		Checkpoint: "",
		Resource: executionuc.RetainedResource{
			Launch:  badLaunch,
			Runtime: string(runtimeJSON),
		},
	}, nil)
	require.ErrorContains(t, err, "CustomTerm pane exited (status 1, signal TERM)")
	require.True(t, deadRes.Exited)

	// Act and Assert empty-table Materialize error and unregistered Launch/ValidateSaved errors.
	_, matErr := svc.Materialize(t.Context(), config.Config{
		Memory:               config.MemoryConfig{},
		Port:                 0,
		Web:                  config.WebConfig{},
		MaxDepth:             0,
		IdleTTLSeconds:       0,
		LogLevel:             "",
		LogMaxSizeMiB:        0,
		LogMaxArchives:       0,
		AutoArchiveAfterDays: 0,
		WorktreesDir:         "",
		WorktreeBranchPrefix: "",
		StateDir:             "",

		Backends: map[string]config.Backend{
			"empty": {
				Driver:    driver.TmuxSession,
				Profile:   "empty",
				Bin:       f.fakeCLI,
				ExtraArgs: nil,
				Env:       nil,
				Settings:  f.backendSettingsBytes,
			},
		},
		Agents: map[string]config.Agent{
			"w": {
				MemoryScope:      memory.ScopeNone,
				MaxWaitSeconds:   mo.None[int](),
				Permissions:      config.Permissions{},
				InitialWorkflow:  mo.None[string](),
				Backend:          "empty",
				Description:      "",
				Model:            "",
				Thinking:         "",
				Instructions:     "hi",
				InstructionsFile: "",
				Tools:            nil,
				ExcludeTools:     nil,
				Tags:             nil,
				IdleTTLSeconds:   0,
				Settings:         f.agentSettingsBytes,
			},
		},
		ManagedOrchestrators:      nil,
		ManagedAgents:             nil,
		ManagedOrchestratorAgents: nil,
		OrchestratorInstructions:  "",
		ServerDriverSettings:      nil,
		Workflows:                 nil,
		Orchestrator:              config.Permissions{},
	})
	require.ErrorContains(t, matErr, `terminal profile "empty" has no compatibility routes`)

	unregLaunch := preparedV2
	unregLaunch.Snapshot, err = json.Marshal(launchSnapshot{
		Profile:    "missing",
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
		ManagedAgent: "",
		RoleSettings: nil,
		CWD:          f.dir,
	})
	require.NoError(t, err)
	require.ErrorContains(t, svc.ValidateSaved(unregLaunch), `unknown saved terminal profile "missing"`)
	_, launchErr := svc.Launch(t.Context(), unregLaunch, executionuc.LaunchRequest{
		ID:           "sf-unreg",
		AttemptID:    17,
		Agent:        "worker",
		Depth:        1,
		Epoch:        1,
		PhysicalCWD:  f.dir,
		BackendID:    "",
		Observation:  "",
		SessionUsage: mo.None[execution.SessionUsage](),
	}, events)
	require.ErrorContains(t, launchErr, `unknown terminal profile "missing"`)
}
