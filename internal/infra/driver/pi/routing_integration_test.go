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

	"github.com/n-r-w/subfleet/internal/domain/execution"

	"github.com/samber/mo"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/config/fields"
	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/memory"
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
  printf '%%s\n' "$line" >> received
  id=$(printf '%%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"message":"hold"'*)
      printf '{"type":"response","id":"%%s","command":"prompt","success":true}\n' "$id"
      ;;
    *'"message":"refuse"'*)
      printf '{"type":"response","id":"%%s","command":"prompt","success":false,"error":"busy"}\n' "$id"
      ;;
    *'"message":"drain"'*)
      printf '{"type":"queue_update","steering":["drain"],"followUp":[]}\n'
      printf '{"type":"response","id":"%%s","command":"prompt","success":true,"data":{"disposition":"queued"}}\n' "$id"
      ;;
    *'"message":"redirect"'*)
      printf '{"type":"queue_update","steering":["redirect"],"followUp":[]}\n'
      printf '{"type":"response","id":"%%s","command":"prompt","success":true,"data":{"disposition":"queued"}}\n' "$id"
      printf '{"type":"queue_update","steering":[],"followUp":[]}\n'
      printf '{"type":"message_start","message":{"role":"user","content":[{"type":"text","text":"redirect"}]}}\n'
      ;;
    *'"type":"prompt"'*)
      printf '{"type":"response","id":"%%s","command":"prompt","success":true}\n' "$id"
      printf '{"type":"message_end","message":{"role":"assistant",'
      printf '"content":[{"type":"text","text":"ok"}],"stopReason":"stop"}}\n'
      printf '{"type":"agent_settled"}\n'
      ;;
    *'"type":"abort"'*)
      printf '{"type":"queue_update","steering":[],"followUp":[]}\n'
      printf '{"type":"message_start","message":{"role":"user","content":[{"type":"text","text":"drain"}]}}\n'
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
	v2Ops.interrupt = func(ctx context.Context, tr *submission.Transport) ([]executionuc.DriverEvent, error) {
		interruptCalls.Add(1)
		return submission.InterruptTurn(ctx, tr)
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
		ExtraArgs: []string{"--append-system-prompt", "/tmp/rules.txt", "--provider", "openai"},
		Env:       nil,
		Settings:  []byte(`{"session_dir":"/tmp/pi-native"}`),
	}
	settings := executionuc.LaunchSettings{
		Initiator:      "default",
		Agent:          "worker",
		Depth:          1,
		IdleTTLSeconds: 60,
		ManagedAgent:   "",
		Role: config.Agent{
			MemoryScope:      memory.ScopeNone,
			MaxWaitSeconds:   mo.None[int](),
			Permissions:      config.Permissions{},
			InitialWorkflow:  mo.None[string](),
			Backend:          "pi",
			Description:      "",
			Model:            "gpt-4o",
			Thinking:         "",
			Instructions:     "resolved worker rules",
			InstructionsFile: "role.md",
			Tools:            nil,
			ExcludeTools:     nil,
			Tags:             nil,
			IdleTTLSeconds:   0,
			Settings:         []byte(`{}`),
		},
		Backend: backend,
	}

	// Act and Assert minimum rejection, silent best-effort routing, and newest-route ConfigDecoder validation.
	require.NoError(t, os.WriteFile(versionFile, []byte("1.5.0\n"), 0o600))
	lowAvail := svc.CheckAvailability(t.Context(), backend)
	require.ErrorContains(t, lowAvail.Failure, "below the minimum supported version 1.6.0")

	require.NoError(t, os.WriteFile(versionFile, []byte("1.7.1\n"), 0o600))
	warnAvail := svc.CheckAvailability(t.Context(), backend)
	require.NoError(t, warnAvail.Failure)
	require.Equal(t, "v1-rpc", warnAvail.HandlerID)
	require.Equal(t, "1.7.1", warnAvail.Version)
	require.Empty(t, warnAvail.Warning)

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
	}, mo.None[driver.ProfileKind]())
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
	}, mo.None[driver.ProfileKind]())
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
	barriers := make(chan executionuc.DriverEvent, 32)
	cancelCtx, cancel := context.WithCancel(t.Context())
	defer cancel()
	fault := errors.New("input commit failed")
	expect := func(id int64, kinds ...executionuc.DriverEventKind) {
		t.Helper()
		for _, kind := range kinds {
			select {
			case ev := <-barriers:
				require.Equal(t, kind, ev.Kind)
				require.Equal(t, id, ev.AttemptID)
				require.Equal(t, uint64(1), ev.HandleEpoch)
			case <-time.After(15 * time.Second):
				t.Fatalf("missing barrier %v", kind)
			}
		}
	}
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
					barriers <- ev
					switch ev.AttemptID {
					case 23:
						ev.Ack <- fault
					case 31:
						cancel()
						ev.Ack <- nil
					case 51:
						ev.Ack <- executionuc.ErrStaleHandle
					default:
						ev.Ack <- nil
					}
				}
			}
		}
	}()

	req := executionuc.LaunchRequest{
		ID:           "sf-1",
		AttemptID:    17,
		Agent:        "worker",
		Depth:        1,
		Epoch:        1,
		PhysicalCWD:  dir,
		BackendID:    uuid.NewString(),
		SessionUsage: mo.None[execution.SessionUsage](),
	}
	rawHandle, err := svc.Launch(t.Context(), resumed, req, events)
	require.NoError(t, err)
	h := rawHandle.(*handle)
	t.Cleanup(func() { _ = h.Close() })

	// Assert v2 operations (launch, confirmResume, submit, observeRecord, interrupt) execute and settle the turn.
	require.NoError(t, h.ConfirmResume(t.Context(), req))
	require.NoError(t, h.Submit(t.Context(), executionuc.Input{
		Trailing:  nil,
		AttemptID: 17,
		Images:    nil,
		Text:      "hello",
		Frozen:    "",
		Context:   "",
	}, false))
	require.Eventually(t, func() bool {
		got, ok := settledResponse.Load().(string)
		return observeCalls.Load() >= 2 && ok && got == "ok"
	}, 15*time.Second, 10*time.Millisecond)
	require.Equal(t, int32(1), launchCalls.Load())
	require.Equal(t, int32(1), confirmCalls.Load())
	require.Equal(t, int32(1), submitCalls.Load())

	var recordedArgv []byte
	require.Eventually(t, func() bool {
		data, readErr := os.ReadFile(argvFile)
		if readErr != nil {
			return false
		}
		recordedArgv = data
		return strings.Contains(string(data), "--v2-route")
	}, 15*time.Second, 10*time.Millisecond)
	lines := strings.Split(strings.TrimSpace(string(recordedArgv)), "\n")
	require.Contains(t, lines, "--v2-route")
	require.Contains(t, lines, "gpt-4o")
	require.Contains(
		t,
		string(recordedArgv),
		"--append-system-prompt\nresolved worker rules\n--append-system-prompt\n/tmp/rules.txt\n",
	)

	// Assert startup and initial dispatch use the acquiring attempt.
	expect(17, executionuc.PrepareEffect, executionuc.InputSent, executionuc.TurnAccepted)

	// Act on the warm handle with a denied commit, cancellation at ACK and a new active turn.
	submit := func(ctx context.Context, id int64, prompt string) error {
		return h.Submit(ctx, executionuc.Input{
			Trailing:  nil,
			AttemptID: id,
			Images:    nil,
			Text:      prompt,
			Frozen:    "",
			Context:   "",
		}, true)
	}
	require.ErrorIs(t, submit(t.Context(), 23, "denied"), fault)
	require.ErrorIs(t, submit(cancelCtx, 31, "canceled"), context.Canceled)
	require.NoError(t, submit(t.Context(), 42, "hold"))
	// Assert each disposition belongs to its own attempt, even on the same epoch.
	expect(23, executionuc.InputSent)
	expect(31, executionuc.InputSent)
	expect(42, executionuc.InputSent, executionuc.TurnAccepted)

	// Act with a refused steer and a subsequent delivered steer.
	var refusal executionuc.RefusalError
	require.ErrorAs(t, submit(t.Context(), 45, "refuse"), &refusal)
	require.NoError(t, submit(t.Context(), 47, "redirect"))
	// Assert the peer received each authorized prompt once and neither forbidden prompt.
	expect(45, executionuc.InputSent, executionuc.SubmissionRejected)
	expect(47, executionuc.InputSent, executionuc.SteeringQueued, executionuc.SteeringDelivered)
	wire, readErr := os.ReadFile(filepath.Join(dir, "received"))
	require.NoError(t, readErr)
	require.NotContains(t, string(wire), "denied")
	require.NotContains(t, string(wire), "canceled")
	require.Equal(t, 4, strings.Count(string(wire), `"type":"prompt"`))
	for _, prompt := range []string{"hello", "hold", "refuse", "redirect"} {
		require.Equal(t, 1, strings.Count(string(wire), prompt))
	}

	// Act with delivery withheld until the peer sees the abort.
	require.NoError(t, submit(t.Context(), 49, "drain"))
	expect(49, executionuc.InputSent, executionuc.SteeringQueued)
	drained, err := h.Interrupt(t.Context())
	// Assert the abort drain keeps attribution even after the RPC has returned.
	require.NoError(t, err)
	require.Equal(t, int32(1), interruptCalls.Load())
	require.Len(t, drained, 1)
	require.Equal(t, executionuc.SteeringDelivered, drained[0].Kind)
	require.Equal(t, int64(49), drained[0].AttemptID)

	// Act and Assert a stale launch never returns a spawned process.
	stale := req
	stale.AttemptID = 51
	denied, denyErr := svc.Launch(t.Context(), resumed, stale, events)
	require.ErrorIs(t, denyErr, executionuc.ErrStaleHandle)
	require.Nil(t, denied)
	expect(51, executionuc.PrepareEffect)

	// Act and Assert ValidateSaved and Launch reject invalid extra_args before spawning any child process.
	spawnMarker := filepath.Join(dir, "spawned-bad")
	badBin := filepath.Join(dir, "pi-bad-marker")
	badScript := fmt.Sprintf("#!/bin/sh\ntouch %q\n", spawnMarker)
	require.NoError(t, testfs.WriteExecutable(badBin, []byte(badScript)))
	badSnapshot := launch.Snapshot{
		Executable:          badBin,
		ExtraArgs:           []string{"--v1-only"},
		ManagedExtensions:   nil,
		Env:                 nil,
		SessionDir:          "",
		Model:               "",
		Thinking:            "",
		HasTools:            false,
		Tools:               nil,
		ExcludeTools:        nil,
		UseAgent:            "",
		Instructions:        "",
		InstructionsFile:    "",
		ReplaceSystemPrompt: false,
	}
	resumed.Snapshot, err = json.Marshal(badSnapshot)
	require.NoError(t, err)
	require.ErrorContains(t, svc.ValidateSaved(resumed), "--v1-only")
	_, launchErr := svc.Launch(t.Context(), resumed, req, events)
	require.ErrorContains(t, launchErr, "--v1-only")
	// Act with both a fresh and a restored managed request on the selected route.
	for _, native := range []string{"", req.BackendID} {
		open := executionuc.ManagedOpen{
			Request:        req,
			DaemonURL:      "http://127.0.0.1:1234",
			Proof:          "fixture",
			RetryProof:     nil,
			Guidance:       "initial",
			ListedTools:    func(context.Context) ([]string, error) { return nil, nil },
			LaunchOverride: mo.None[chat.Selection](),
		}
		open.Request.BackendID = native
		for _, tc := range []struct {
			args     []string
			conflict string
		}{
			{[]string{"--v1-only"}, "--v1-only"},
			{[]string{"--fork", "source"}, "--fork"},
			{[]string{"--"}, "--"},
			{[]string{"--mode=print"}, "--mode"},
			{[]string{"--session-id", "other"}, "--session-id"},
			{[]string{"--append-system-prompt=attached", "--fork"}, "--fork"},
		} {
			badSnapshot.ExtraArgs = tc.args
			resumed.Snapshot, err = json.Marshal(badSnapshot)
			require.NoError(t, err)
			managed, openErr := svc.OpenManaged(t.Context(), resumed, open, events)
			// Assert route-owned and managed-only conflicts both fail before spawn.
			require.Nil(t, managed)
			require.ErrorContains(t, openErr, tc.conflict)
		}
	}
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
			if bindErr := executionuc.NewBackendBoundEvent(altReq.Epoch, native).ForAttempt(altReq.AttemptID).
				Publish(ctx, altEvents); bindErr != nil {
				return nil, bindErr
			}
		}
		altLaunchIDs = append(altLaunchIDs, native)
		args := ops.buildArgs(snapshot, native, altReq.BackendID != "")
		spawn := executionuc.NewBarrierEvent(executionuc.PrepareEffect, altReq.Epoch).ForAttempt(altReq.AttemptID)
		if err := spawn.Publish(ctx, altEvents); err != nil {
			return nil, err
		}
		proc, startErr := proc.StartProcess(
			ctx, "Pi", "RPC", snapshot.Executable, altReq.PhysicalCWD, args, snapshot.Env,
			proc.AgentEnv(altReq.Agent, altReq.ID, altReq.Depth),
		)
		if proc == nil {
			return nil, startErr
		}
		return newHandle(ctx, proc, altReq.Epoch, altReq.BackendID != "", altEvents, ops), startErr
	}
	altTable, err := compat.NewCompatibility("", nil, []compat.Route[operations]{
		{Since: "3.0.0", HandlerID: "v3-custom-id", Verified: []string{"3.0.0"}, Operations: altOps},
	})
	require.NoError(t, err)
	altSvc := newWithCompatibility(altTable)
	altSnap, err := json.Marshal(launch.Snapshot{
		Executable:          bin,
		ExtraArgs:           nil,
		ManagedExtensions:   nil,
		Env:                 nil,
		SessionDir:          "",
		Model:               "",
		Thinking:            "",
		HasTools:            false,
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
		ID:           "sf-alt",
		AttemptID:    53,
		Agent:        "worker",
		Depth:        1,
		Epoch:        2,
		PhysicalCWD:  dir,
		BackendID:    "",
		SessionUsage: mo.None[execution.SessionUsage](),
	}, events)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		boundMu.Lock()
		defer boundMu.Unlock()
		return len(boundIDs) == 1 && boundIDs[0] == "custom-non-uuid-id"
	}, 15*time.Second, 10*time.Millisecond)
	require.NoError(t, altHandle.Close())

	// Act and Assert cold Launch with the same non-UUID BackendID reaches launch and child argv.
	require.NoError(t, os.Remove(argvFile))
	altColdHandle, err := altSvc.Launch(t.Context(), altPrepared, executionuc.LaunchRequest{
		ID:           "sf-alt-cold",
		AttemptID:    55,
		Agent:        "worker",
		Depth:        1,
		Epoch:        3,
		PhysicalCWD:  dir,
		BackendID:    "custom-non-uuid-id",
		SessionUsage: mo.None[execution.SessionUsage](),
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
	}, 15*time.Second, 10*time.Millisecond)
	boundMu.Lock()
	require.Equal(t, []string{"custom-non-uuid-id"}, boundIDs)
	boundMu.Unlock()

	resumed.HandlerID = "removed-rpc"
	require.EqualError(t, svc.ValidateSaved(resumed), `unsupported saved handler "removed-rpc" for CLI version "2.0.0"`)
}

// TestPrepareManagedForwardsTools verifies PrepareManaged and PrepareResume preserve HasTools, Tools, and ExcludeTools.
func TestPrepareManagedForwardsTools(t *testing.T) {
	t.Parallel()

	// Arrange a stub Pi executable advertising a supported version.
	dir := t.TempDir()
	bin := filepath.Join(dir, "pi-managed-tools")
	require.NoError(t, testfs.WriteExecutable(bin, []byte("#!/bin/sh\necho 0.67.68\n")))
	svc := New()
	backend := config.Backend{
		Driver:    driver.PiRPC,
		Profile:   "",
		Bin:       bin,
		ExtraArgs: nil,
		Env:       nil,
		Settings:  []byte(`{}`),
	}

	// Act by preparing and resuming filtered, explicit-empty, and unfiltered managed Pi launches.
	for _, tc := range []struct {
		name             string
		tools            mo.Option[[]string]
		excludeTools     mo.Option[[]string]
		wantHasTools     bool
		wantTools        []string
		wantExcludeTools []string
	}{
		{
			name:             "allowlist and exclude list",
			tools:            mo.Some([]string{"read", "bash"}),
			excludeTools:     mo.Some([]string{"edit"}),
			wantHasTools:     true,
			wantTools:        []string{"read", "bash"},
			wantExcludeTools: []string{"edit"},
		},
		{
			name:             "explicit empty allowlist",
			tools:            mo.Some([]string{}),
			excludeTools:     mo.None[[]string](),
			wantHasTools:     true,
			wantTools:        []string{},
			wantExcludeTools: []string{},
		},
		{
			name:             "unfiltered omitted",
			tools:            mo.None[[]string](),
			excludeTools:     mo.None[[]string](),
			wantHasTools:     false,
			wantTools:        []string{},
			wantExcludeTools: []string{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			prepared, err := svc.PrepareManaged(t.Context(), executionuc.ManagedSettings{
				Choice: config.ManagedOrchestrator{
					Backend:        "pi",
					Model:          "m1",
					Thinking:       "high",
					Instructions:   "managed rules",
					Tools:          tc.tools,
					ExcludeTools:   tc.excludeTools,
					MaxWaitSeconds: mo.None[int](),
				},
				Backend:        backend,
				IdleTTLSeconds: 0,
				ManagedAgent:   "",
				LaunchOverride: mo.None[chat.Selection](),
			}, dir)
			require.NoError(t, err)
			resumed, err := svc.PrepareResume(t.Context(), prepared, dir)
			require.NoError(t, err)

			// Assert both initial and resumed snapshots retain HasTools and tool lists accurately.
			for _, candidate := range []executionuc.PreparedLaunch{prepared, resumed} {
				snap, decodeErr := launch.DecodeSnapshot(candidate.Snapshot)
				require.NoError(t, decodeErr)
				require.Equal(t, tc.wantHasTools, snap.HasTools)
				require.Equal(t, tc.wantTools, snap.Tools)
				require.Equal(t, tc.wantExcludeTools, snap.ExcludeTools)
			}
		})
	}
}
