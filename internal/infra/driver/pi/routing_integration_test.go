//go:build integration

package pi

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/samber/mo"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/config/fields"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/infra/driver/compat"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/launch"
	"github.com/n-r-w/subfleet/internal/infra/driver/pi/submission"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
	"github.com/n-r-w/subfleet/internal/testutil/testfs"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestTwoRouteDispatch verifies Pi version routing across probing, cold resume, launch, and saved-binding checks.
func TestTwoRouteDispatch(t *testing.T) {
	t.Parallel()
	// Arrange a fake Pi executable whose reported version can be switched between routes and that speaks RPC on stdin.
	dir := t.TempDir()
	bin := filepath.Join(dir, "pi-cli")
	versionFile := filepath.Join(dir, "version")
	argvFile := filepath.Join(dir, "argv")
	require.NoError(t, os.WriteFile(versionFile, []byte("1.7.0\n"), 0o600))
	script := fmt.Sprintf(`#!/bin/sh
if [ "$1" = "--version" ]; then
  cat %q
  exit 0
fi
printf '%%s\n' "$@" > %q
while IFS= read -r line; do
  id=$(printf '%%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"prompt"'*)
      printf '{"type":"response","id":"%%s","command":"prompt","success":true}\n' "$id"
      printf '{"type":"message_end","message":{"role":"assistant",'
      printf '"content":[{"type":"text","text":"ok"}],"stopReason":"stop"}}\n'
      printf '{"type":"agent_settled"}\n'
      ;;
    *'"type":"abort"'*)
      printf '{"type":"response","id":"%%s","command":"abort","success":true}\n' "$id"
      printf '{"type":"agent_settled","aborted":true}\n'
      ;;
  esac
done
`, versionFile, argvFile)
	require.NoError(t, testfs.WriteExecutable(bin, []byte(script)))

	var launchCalls, confirmCalls, submitCalls, interruptCalls, observeCalls atomic.Int32
	v1Ops := defaultOperations()
	v2Ops := defaultOperations()
	v2Ops.validateExtraArgs = func(args []string) error {
		if err := launch.ValidateExtraArgs(args); err != nil {
			return err
		}
		if slices.Contains(args, "--v1-only") {
			return errors.New("extra_args --v1-only is not supported on 2.0.0")
		}
		return nil
	}
	v2Ops.buildArgs = func(snapshot launch.Snapshot, id string, cold bool) []string {
		return append(launch.BuildArgs(snapshot, id, cold), "--v2-route")
	}
	v2Ops.launch = func(
		ctx context.Context,
		snapshot launch.Snapshot,
		req executionuc.LaunchRequest,
		events chan<- executionuc.DriverEvent,
		ops operations,
	) (*handle, error) {
		launchCalls.Add(1)
		return launchHandle(ctx, snapshot, req, events, ops)
	}
	v2Ops.confirmResume = func(context.Context, *submission.Transport, executionuc.LaunchRequest) error {
		confirmCalls.Add(1)
		return nil
	}
	v2Ops.submit = func(ctx context.Context, t *submission.Transport, input executionuc.Input, followUp bool) error {
		submitCalls.Add(1)
		return submission.SubmitPrompt(ctx, t, input, followUp)
	}
	v2Ops.interrupt = func(_ context.Context, _ *submission.Transport) ([]executionuc.DriverEvent, error) {
		interruptCalls.Add(1)
		return nil, nil
	}
	v2Ops.observeRecord = func(
		ctx context.Context,
		s *submission.Stream,
		t *submission.Transport,
		record framing.Envelope,
	) error {
		observeCalls.Add(1)
		return s.ObserveRecord(ctx, t, record)
	}

	table, err := compat.NewCompatibility("1.6.0", nil, []compat.Route[operations]{
		{Since: "1.7.0", HandlerID: "v1-rpc", Verified: []string{"1.7.0"}, Operations: v1Ops},
		{Since: "2.0.0", HandlerID: "v2-rpc", Verified: []string{"2.0.0"}, Operations: v2Ops},
	})
	require.NoError(t, err)
	svc := newWithCompatibility(table)

	backend := config.Backend{
		Driver:    "",
		Profile:   "",
		Bin:       bin,
		ExtraArgs: []string{"--provider", "openai"},
		Env:       nil,
		Settings:  []byte(`{"session_dir":"/tmp/pi-native"}`),
	}
	settings := executionuc.LaunchSettings{
		Initiator:      "default",
		Agent:          "worker",
		Depth:          1,
		IdleTTLSeconds: 60,
		ServerSettings: nil,
		ManagedAgent:   "",
		Role: config.Agent{
			Permissions:      config.Permissions{},
			InitialWorkflow:  mo.None[string](),
			Backend:          "pi",
			Description:      "",
			Model:            "gpt-4o",
			Thinking:         "",
			Instructions:     "",
			InstructionsFile: "",
			Tools:            nil,
			ExcludeTools:     nil,
			Tags:             nil,
			IdleTTLSeconds:   0,
			Settings:         []byte(`{}`),
		},
		Backend: backend,
	}

	// Act and Assert minimum rejection, unverified warning, and newest-route ConfigDecoder validation.
	require.NoError(t, os.WriteFile(versionFile, []byte("1.5.0\n"), 0o600))
	lowAvail := svc.CheckAvailability(t.Context(), backend)
	require.ErrorContains(t, lowAvail.Failure, "below the minimum supported version 1.6.0")

	require.NoError(t, os.WriteFile(versionFile, []byte("1.7.1\n"), 0o600))
	warnAvail := svc.CheckAvailability(t.Context(), backend)
	require.NoError(t, warnAvail.Failure)
	require.Equal(t, "v1-rpc", warnAvail.HandlerID)
	require.Contains(t, warnAvail.Warning, "1.7.1")

	// Assert ConfigDecoder validates via the newest route without executing a version probe.
	probeMarker := filepath.Join(dir, "pi-decoder-probed")
	probeBin := filepath.Join(dir, "pi-decoder-marker")
	require.NoError(
		t,
		testfs.WriteExecutable(probeBin, []byte(fmt.Sprintf("#!/bin/sh\ntouch %q\necho 2.0.0\n", probeMarker))),
	)
	decodedBackend, decOkErr := newConfigDecoderWithCompatibility(
		table,
	).DecodeBackend(fields.Fields{}, config.Backend{
		Driver:    "",
		Profile:   "",
		Bin:       probeBin,
		ExtraArgs: []string{"--provider", "openai"},
		Env:       nil,
		Settings:  nil,
	})
	require.NoError(t, decOkErr)
	require.Equal(t, probeBin, decodedBackend.Bin)
	_, probeStatErr := os.Stat(probeMarker)
	require.ErrorIs(t, probeStatErr, os.ErrNotExist)

	_, decErr := newConfigDecoderWithCompatibility(table).DecodeBackend(fields.Fields{}, config.Backend{
		Driver:    "",
		Profile:   "",
		Bin:       probeBin,
		ExtraArgs: []string{"--v1-only"},
		Env:       nil,
		Settings:  nil,
	})
	require.ErrorContains(t, decErr, "--v1-only")

	// Act and Assert v2 validator rejects --v1-only in PrepareLaunch, PrepareResume, and Launch.
	require.NoError(t, os.WriteFile(versionFile, []byte("2.0.0\n"), 0o600))
	badSettings := settings
	badSettings.Backend.ExtraArgs = []string{"--v1-only"}
	_, err = svc.PrepareLaunch(t.Context(), badSettings, dir)
	require.ErrorContains(t, err, "--v1-only")

	// Act by preparing launch on 1.7.0 with --v1-only, then upgrading to 2.0.0 where PrepareResume rejects it.
	require.NoError(t, os.WriteFile(versionFile, []byte("1.7.0\n"), 0o600))
	preparedV1Only, err := svc.PrepareLaunch(t.Context(), badSettings, dir)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(versionFile, []byte("2.0.0\n"), 0o600))
	_, err = svc.PrepareResume(t.Context(), preparedV1Only, dir)
	require.ErrorContains(t, err, "--v1-only")

	// Act by preparing launch on 1.7.0, upgrading to 2.0.0, and cold-resuming across routes.
	require.NoError(t, os.WriteFile(versionFile, []byte("1.7.0\n"), 0o600))
	prepared, err := svc.PrepareLaunch(t.Context(), settings, dir)
	require.NoError(t, err)
	require.Equal(t, "v1-rpc", prepared.HandlerID)

	require.NoError(t, os.WriteFile(versionFile, []byte("2.0.0\n"), 0o600))
	resumed, err := svc.PrepareResume(t.Context(), prepared, dir)
	require.NoError(t, err)
	require.Equal(t, "v2-rpc", resumed.HandlerID)
	require.Equal(t, "2.0.0", resumed.InstalledVersion)

	events := make(chan executionuc.DriverEvent, 16)
	var settledResponse atomic.Value
	var boundMu sync.Mutex
	var boundIDs []string
	drainCtx, stopDrain := context.WithCancel(t.Context())
	defer stopDrain()
	go func() {
		for {
			select {
			case <-drainCtx.Done():
				return
			case ev := <-events:
				if ev.Kind == executionuc.TurnSettled {
					if settled, ok := ev.Result.Get(); ok {
						settledResponse.Store(settled.Response)
					}
				}
				if ev.Kind == executionuc.BackendSessionBound {
					if id, ok := ev.BackendID.Get(); ok {
						boundMu.Lock()
						boundIDs = append(boundIDs, id)
						boundMu.Unlock()
					}
				}
				if ev.Ack != nil {
					ev.Ack <- nil
				}
			}
		}
	}()

	req := executionuc.LaunchRequest{
		ID:          "sf-1",
		Agent:       "worker",
		Depth:       1,
		Epoch:       1,
		PhysicalCWD: dir,
		BackendID:   uuid.NewString(),
		Observation: "",
	}
	rawHandle, err := svc.Launch(t.Context(), resumed, req, events)
	require.NoError(t, err)
	h := rawHandle.(*handle)
	t.Cleanup(func() { _ = h.Close() })

	// Assert v2 operations (launch, confirmResume, submit, observeRecord, interrupt) execute and settle the turn.
	require.NoError(t, h.ConfirmResume(t.Context(), req))
	require.NoError(t, h.Submit(t.Context(), executionuc.Input{
		Text:    "hello",
		Context: "",
	}, false))
	require.Eventually(t, func() bool {
		got, ok := settledResponse.Load().(string)
		return observeCalls.Load() >= 2 && ok && got == "ok"
	}, 2*time.Second, 10*time.Millisecond)
	_, err = h.Interrupt(t.Context())
	require.NoError(t, err)
	require.Equal(t, int32(1), launchCalls.Load())
	require.Equal(t, int32(1), confirmCalls.Load())
	require.Equal(t, int32(1), submitCalls.Load())
	require.Equal(t, int32(1), interruptCalls.Load())

	var recordedArgv []byte
	require.Eventually(t, func() bool {
		data, readErr := os.ReadFile(argvFile)
		if readErr != nil {
			return false
		}
		recordedArgv = data
		return strings.Contains(string(data), "--v2-route")
	}, 2*time.Second, 10*time.Millisecond)
	lines := strings.Split(strings.TrimSpace(string(recordedArgv)), "\n")
	require.Contains(t, lines, "--v2-route")
	require.Contains(t, lines, "gpt-4o")

	// Act and Assert ValidateSaved and Launch reject invalid extra_args before spawning any child process.
	spawnMarker := filepath.Join(dir, "spawned-bad")
	badBin := filepath.Join(dir, "pi-bad-marker")
	badScript := fmt.Sprintf("#!/bin/sh\ntouch %q\n", spawnMarker)
	require.NoError(t, testfs.WriteExecutable(badBin, []byte(badScript)))
	badSnap, err := json.Marshal(launch.Snapshot{
		Executable:          badBin,
		ExtraArgs:           []string{"--v1-only"},
		Env:                 nil,
		SessionDir:          "",
		Model:               "",
		Thinking:            "",
		Tools:               nil,
		ExcludeTools:        nil,
		UseAgent:            "",
		Instructions:        "",
		InstructionsFile:    "",
		ReplaceSystemPrompt: false,
	})
	require.NoError(t, err)
	resumed.Snapshot = badSnap
	require.ErrorContains(t, svc.ValidateSaved(resumed), "--v1-only")
	_, launchErr := svc.Launch(t.Context(), resumed, req, events)
	require.ErrorContains(t, launchErr, "--v1-only")
	_, statErr := os.Stat(spawnMarker)
	require.ErrorIs(t, statErr, os.ErrNotExist)

	// Act and Assert an alternate route's launch operation can bind and resume a non-UUID native identity.
	var altLaunchIDs []string
	altOps := defaultOperations()
	altOps.launch = func(
		ctx context.Context,
		snapshot launch.Snapshot,
		altReq executionuc.LaunchRequest,
		altEvents chan<- executionuc.DriverEvent,
		ops operations,
	) (*handle, error) {
		native := altReq.BackendID
		if native == "" {
			native = "custom-non-uuid-id"
			if bindErr := executionuc.NewBackendBoundEvent(altReq.Epoch, native).
				Publish(ctx, altEvents); bindErr != nil {
				return nil, bindErr
			}
		}
		altLaunchIDs = append(altLaunchIDs, native)
		args := ops.buildArgs(snapshot, native, altReq.BackendID != "")
		proc, startErr := proc.StartProcess(
			ctx, "Pi", "RPC", snapshot.Executable, altReq.PhysicalCWD, args, snapshot.Env,
			proc.AgentEnv(altReq.Agent, altReq.ID, altReq.Depth),
		)
		if proc == nil {
			return nil, startErr
		}
		return newHandle(ctx, proc, altReq.Epoch, altEvents, ops), startErr
	}
	altTable, err := compat.NewCompatibility("", nil, []compat.Route[operations]{
		{Since: "3.0.0", HandlerID: "v3-custom-id", Verified: []string{"3.0.0"}, Operations: altOps},
	})
	require.NoError(t, err)
	altSvc := newWithCompatibility(altTable)
	altSnap, err := json.Marshal(launch.Snapshot{
		Executable:          bin,
		ExtraArgs:           nil,
		Env:                 nil,
		SessionDir:          "",
		Model:               "",
		Thinking:            "",
		Tools:               nil,
		ExcludeTools:        nil,
		UseAgent:            "",
		Instructions:        "",
		InstructionsFile:    "",
		ReplaceSystemPrompt: false,
	})
	require.NoError(t, err)
	altPrepared := executionuc.PreparedLaunch{
		Driver:           "",
		HandlerID:        "v3-custom-id",
		InstalledVersion: "3.0.0",
		Snapshot:         altSnap,
		ManagedAgent:     "",
	}
	altHandle, err := altSvc.Launch(t.Context(), altPrepared, executionuc.LaunchRequest{
		ID:          "sf-alt",
		Agent:       "worker",
		Depth:       1,
		Epoch:       2,
		PhysicalCWD: dir,
		BackendID:   "",
		Observation: "",
	}, events)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		boundMu.Lock()
		defer boundMu.Unlock()
		return len(boundIDs) == 1 && boundIDs[0] == "custom-non-uuid-id"
	}, 2*time.Second, 10*time.Millisecond)
	require.NoError(t, altHandle.Close())

	// Act and Assert cold Launch with the same non-UUID BackendID reaches launch and child argv.
	require.NoError(t, os.Remove(argvFile))
	altColdHandle, err := altSvc.Launch(t.Context(), altPrepared, executionuc.LaunchRequest{
		ID:          "sf-alt-cold",
		Agent:       "worker",
		Depth:       1,
		Epoch:       3,
		PhysicalCWD: dir,
		BackendID:   "custom-non-uuid-id",
		Observation: "",
	}, events)
	require.NoError(t, err)
	t.Cleanup(func() { _ = altColdHandle.Close() })
	require.Equal(t, []string{"custom-non-uuid-id", "custom-non-uuid-id"}, altLaunchIDs)
	require.Eventually(t, func() bool {
		data, readErr := os.ReadFile(argvFile)
		if readErr != nil {
			return false
		}
		tokens := strings.Split(strings.TrimSpace(string(data)), "\n")
		return len(tokens) >= 2 && tokens[0] == launch.ArgSessionID && tokens[1] == "custom-non-uuid-id"
	}, 2*time.Second, 10*time.Millisecond)
	boundMu.Lock()
	require.Equal(t, []string{"custom-non-uuid-id"}, boundIDs)
	boundMu.Unlock()

	resumed.HandlerID = "removed-rpc"
	require.EqualError(t, svc.ValidateSaved(resumed), `unsupported saved handler "removed-rpc" for CLI version "2.0.0"`)
}
