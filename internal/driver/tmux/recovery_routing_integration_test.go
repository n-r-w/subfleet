//go:build integration

package tmux

import (
	"context"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/driver/common"
	"github.com/n-r-w/subfleet/internal/usecase/session"
)

// TestTwoRouteTmuxRecoveryAndErrors verifies saved-handler recovery, drain, dead-pane labels, and error paths.
func TestTwoRouteTmuxRecoveryAndErrors(t *testing.T) {
	t.Parallel()
	// Arrange a two-route tmux service with v1 and v2 restore hooks.
	f := newFakeTmuxFixture(t)
	ctrl := gomock.NewController(t)
	var v1RestoreCalls, v2RestoreCalls atomic.Int32

	v1 := NewMockProfile(ctrl)
	v1.EXPECT().ValidateExtraArgs(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	v1.EXPECT().Arguments(gomock.Any()).Return([]string{"--v1"}, nil).AnyTimes()
	v1.EXPECT().Identity(gomock.Any(), gomock.Any(), gomock.Any()).Return("conv-1", nil).AnyTimes()
	v1.EXPECT().Restore(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(context.Context, ObservationContext, string, bool) (Observer, error) {
			v1RestoreCalls.Add(1)
			var obs Observer
			return obs, nil
		},
	).AnyTimes()

	v2 := NewMockProfile(ctrl)
	v2.EXPECT().ValidateExtraArgs(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	v2.EXPECT().Arguments(gomock.Any()).Return([]string{"--v2"}, nil).AnyTimes()
	v2.EXPECT().Identity(gomock.Any(), gomock.Any(), gomock.Any()).Return("conv-1", nil).AnyTimes()
	v2.EXPECT().Ready(gomock.Any(), "").Return(Readiness{
		Ready:      true,
		WaitingFor: "",
	}, nil).AnyTimes()
	v2.EXPECT().Restore(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(context.Context, ObservationContext, string, bool) (Observer, error) {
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

	table, err := common.NewCompatibility("", nil, []common.Route[Profile]{
		{Since: "1.0.0", HandlerID: "v1-term", Verified: []string{"1.0.0"}, Operations: v1},
		{Since: "2.0.0", HandlerID: "v2-term", Verified: []string{"2.0.0"}, Operations: v2},
	})
	require.NoError(t, err)
	var emptyTable common.Compatibility[Profile]
	svc := New(f.logsDir, map[driver.ProfileKind]ProfileRegistration{
		testProfileKind: {
			Label:            "CustomTerm",
			DefaultBin:       f.fakeCLI,
			DefaultDataDir:   f.dir,
			DefaultAgentsDir: f.dir,
			DefaultEnv:       nil,
			Compatibility:    table,
		},
		"empty": {
			Label:            "Empty",
			DefaultBin:       f.fakeCLI,
			DefaultDataDir:   f.dir,
			DefaultAgentsDir: f.dir,
			DefaultEnv:       nil,
			Compatibility:    emptyTable,
		},
	})

	require.NoError(t, os.WriteFile(f.versionFile, []byte("2.0.0\n"), 0o600))
	preparedV2, err := svc.PrepareLaunch(t.Context(), f.launchSettings(nil), f.dir)
	require.NoError(t, err)

	runtimeJSON, err := json.Marshal(retainedRuntime{
		Target:       f.paneTarget,
		LogPath:      filepath.Join(f.logsDir, f.paneTarget+".log"),
		PaneIdentity: f.paneMatch,
		SocketPath:   "/tmp/subfleet-test",
		InputPending: false,
	})
	require.NoError(t, err)

	events := make(chan session.DriverEvent, 16)
	drainCtx, stopDrain := context.WithCancel(t.Context())
	defer stopDrain()
	drainEvents(drainCtx, t, events)

	// Act and Assert older saved handler v1-term on saved version 2.0.0 resolves v1-term.
	oldHandlerOnNewVer := preparedV2
	oldHandlerOnNewVer.HandlerID = "v1-term"
	oldHandlerOnNewVer.InstalledVersion = "2.0.0"
	recoveredV1, err := svc.Recover(t.Context(), session.RecoveryRequest{
		Operation:  session.ReattachSettled,
		Epoch:      1,
		BackendID:  "conv-1",
		Checkpoint: "",
		Resource: session.RetainedResource{
			Launch:  oldHandlerOnNewVer,
			Runtime: string(runtimeJSON),
		},
	}, events)
	require.NoError(t, err)
	require.NotNil(t, recoveredV1.Handle)
	require.Equal(t, int32(1), v1RestoreCalls.Load())

	// Act and Assert DrainInterrupted on v2 does not resend InterruptKey.
	drainedV2, err := svc.Recover(t.Context(), session.RecoveryRequest{
		Operation:  session.DrainInterrupted,
		Epoch:      1,
		BackendID:  "conv-1",
		Checkpoint: "",
		Resource: session.RetainedResource{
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
	inspected, err := svc.Recover(t.Context(), session.RecoveryRequest{
		Operation:  session.InspectRetained,
		Epoch:      0,
		BackendID:  "",
		Checkpoint: "",
		Resource: session.RetainedResource{
			Launch:  badLaunch,
			Runtime: string(runtimeJSON),
		},
	}, nil)
	require.NoError(t, err)
	require.NotNil(t, inspected.Handle)

	reattachBad, err := svc.Recover(t.Context(), session.RecoveryRequest{
		Operation:  session.ReattachSettled,
		Epoch:      1,
		BackendID:  "conv-1",
		Checkpoint: "",
		Resource: session.RetainedResource{
			Launch:  badLaunch,
			Runtime: string(runtimeJSON),
		},
	}, nil)
	require.EqualError(t, err, `unsupported saved handler "removed-term" for CLI version "2.0.0"`)
	require.NotNil(t, reattachBad.Handle)
	require.NoError(t, svc.ReleaseResource(t.Context(), session.RetainedResource{
		Launch:  badLaunch,
		Runtime: string(runtimeJSON),
	}))

	// Act and Assert dead pane formats diagnostic using registered profile label.
	require.NoError(t, os.WriteFile(f.paneDeadFile, []byte("1"), 0o600))
	deadRes, err := svc.Recover(t.Context(), session.RecoveryRequest{
		Operation:  session.InspectRetained,
		Epoch:      0,
		BackendID:  "",
		Checkpoint: "",
		Resource: session.RetainedResource{
			Launch:  badLaunch,
			Runtime: string(runtimeJSON),
		},
	}, nil)
	require.ErrorContains(t, err, "CustomTerm pane exited (status 1, signal TERM)")
	require.True(t, deadRes.Exited)

	// Act and Assert empty-table Materialize error and unregistered Launch/ValidateSaved errors.
	_, matErr := svc.Materialize(t.Context(), config.Config{
		Port:           0,
		MaxDepth:       0,
		IdleTTLSeconds: 0,
		LogLevel:       "",
		LogMaxSizeMiB:  0,
		LogMaxArchives: 0,
		StateDir:       "",
		Callers:        config.Callers{},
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
		ManagedAgents:        nil,
		ServerDriverSettings: nil,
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
			DataDir:               f.dir,
			AgentsDir:             f.dir,
		},
		Env:       f.env,
		ExtraArgs: nil,
		Model:     "",
		Effort:    "",
		Mode:      "",
		Agent:     "",
		CWD:       f.dir,
	})
	require.NoError(t, err)
	require.ErrorContains(t, svc.ValidateSaved(unregLaunch), `unknown saved terminal profile "missing"`)
	_, launchErr := svc.Launch(t.Context(), unregLaunch, session.LaunchRequest{
		ID:          "sf-unreg",
		Agent:       "worker",
		Depth:       1,
		Epoch:       1,
		PhysicalCWD: f.dir,
		BackendID:   "",
		Observation: "",
	}, events)
	require.ErrorContains(t, launchErr, `unknown terminal profile "missing"`)
}
