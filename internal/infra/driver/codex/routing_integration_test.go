//go:build integration

package codex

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

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/config/fields"
	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/launch"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/requests"
	"github.com/n-r-w/subfleet/internal/infra/driver/compat"
	"github.com/n-r-w/subfleet/internal/testutil/testfs"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestTwoRouteDispatch verifies Codex version routing across probing, cold resume, launch, and saved-binding checks.
func TestTwoRouteDispatch(t *testing.T) {
	t.Parallel()
	// Arrange a fake Codex executable whose reported version can switch between routes and speaks JSON-RPC.
	dir := t.TempDir()
	bin := filepath.Join(dir, "codex-cli")
	versionFile := filepath.Join(dir, "version")
	initFile := filepath.Join(dir, "initialize-request")
	serverReplyFile := filepath.Join(dir, "server-reply")
	require.NoError(t, os.WriteFile(versionFile, []byte("codex-cli 0.172.0\n"), 0o600))
	script := fmt.Sprintf(`#!/bin/sh
if [ "$1" = "--version" ]; then
  cat %q
  exit 0
fi
while IFS= read -r line; do
  printf '%%s\n' "$line" >> received
  id=$(printf '%%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"text":"hold"'*)
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"turn":{"id":"turn-2"}}}\n' "$id"
      ;;
    *'"text":"refuse"'*)
      printf '{"jsonrpc":"2.0","id":%%s,"error":{"code":-32600,"message":"busy"}}\n' "$id"
      ;;
    *'"text":"internal"'*)
      printf '{"id":%%s,"error":{"code":-32603,"message":"internal"}}\n' "$id"
      ;;
    *'"text":"malformed"'*)
      printf '{"id":%%s,"error":{"message":"no code"}}\n' "$id"
      ;;
    *'"text":"contradiction"'*)
      client=$(printf '%%s' "$line" | sed -n 's/.*"clientUserMessageId":"\([^"]*\)".*/\1/p')
      printf '{"method":"item/started","params":{"threadId":"thread-v2","turnId":"turn-2",'
      printf '"item":{"type":"userMessage","id":"u","clientId":"%%s",' "$client"
      printf '"content":[{"type":"text","text":"contradiction"}]}}}\n'
      printf '{"id":%%s,"error":{"code":-32600,"message":"busy"}}\n' "$id"
      ;;
    *'"method":"turn/steer"'*)
      client=$(printf '%%s' "$line" | sed -n 's/.*"clientUserMessageId":"\([^"]*\)".*/\1/p')
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"turnId":"turn-2"}}\n' "$id"
      printf '{"jsonrpc":"2.0","method":"item/started","params":{"threadId":"thread-v2","turnId":"turn-2",'
      printf '"item":{"type":"userMessage","id":"u","clientId":"%%s",' "$client"
      printf '"content":[{"type":"text","text":"redirect"}]}}}\n'
      ;;
    *'"method":"initialize"'*)
      printf '%%s\n' "$line" > %q
      printf '{"jsonrpc":"2.0","id":%%s,"result":{}}\n' "$id"
      ;;
    *'"method":"thread/start"'*|*'"method":"thread/resume"'*)
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"thread":{"id":"thread-v2"}}}\n' "$id"
      ;;
    *'"method":"turn/start"'*)
      printf '{"jsonrpc":"2.0","method":"item/started","params":{"threadId":"thread-v2","turnId":"turn-1",'
      printf '"item":{"type":"agentMessage","id":"item-1"}}}\n'
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"turn":{"id":"turn-1"}}}\n' "$id"
      printf '{"jsonrpc":"2.0","id":"srv-1","method":"custom/request"}\n'
      printf '{"jsonrpc":"2.0","method":"turn/completed","params":{"threadId":"thread-v2",'
      printf '"turn":{"id":"turn-1","status":"completed"}}}\n'
      ;;
    *'"id":"srv-1"'*)
      printf '%%s\n' "$line" > %q
      ;;
    *'"method":"turn/interrupt"'*)
      printf '{"jsonrpc":"2.0","id":%%s,"result":{}}\n' "$id"
      ;;
  esac
done
`, versionFile, initFile, serverReplyFile)
	require.NoError(t, testfs.WriteExecutable(bin, []byte(script)))

	var acquireCalls, submitCalls, interruptCalls, answerCalls atomic.Int32
	var mu sync.Mutex
	var observedMethods []string

	const clientVersion = "dev-9a8b7c6"
	v1Ops := defaultOperations(clientVersion)
	v2Ops := defaultOperations(clientVersion)
	v2Ops.validateExtraArgs = func(args []string) error {
		if err := launch.ValidateExtraArgs(args); err != nil {
			return err
		}
		if slices.Contains(args, "--v1-only") {
			return errors.New("extra_args --v1-only is not supported on 0.200.0")
		}
		return nil
	}
	v2Ops.acquire = func(s *protocol, ctx context.Context, saved string) error {
		acquireCalls.Add(1)
		return v1Ops.acquire(s, ctx, saved)
	}
	v2Ops.submit = func(s *protocol, handleCtx, ctx context.Context, input executionuc.Input) error {
		submitCalls.Add(1)
		return v1Ops.submit(s, handleCtx, ctx, input)
	}
	v2Ops.observe = func(s *protocol, ctx context.Context) func(framing.Envelope) error {
		base := v1Ops.observe(s, ctx)
		return func(frame framing.Envelope) error {
			mu.Lock()
			observedMethods = append(observedMethods, frame.Method)
			mu.Unlock()
			return base(frame)
		}
	}
	v2Ops.answerRequest = func(method string) map[string]any {
		answerCalls.Add(1)
		if method == "custom/request" {
			return map[string]any{"result": map[string]string{"v2": "ok"}}
		}
		return requests.ServerReply(method)
	}
	v2Ops.interrupt = func(_ *protocol, _ context.Context) error {
		interruptCalls.Add(1)
		return nil
	}

	table, err := compat.NewCompatibility(
		"0.136.0",
		[]string{"codex-cli", "codex"},
		[]compat.Route[operations]{
			{Since: "0.136.0", HandlerID: "v1-rpc", Verified: []string{"0.172.0"}, Operations: v1Ops},
			{Since: "0.200.0", HandlerID: "v2-rpc", Verified: []string{"0.200.0"}, Operations: v2Ops},
		},
	)
	require.NoError(t, err)
	svc := newWithCompatibility(table)

	backend := config.Backend{
		Driver:    "",
		Profile:   "",
		Bin:       bin,
		ExtraArgs: []string{"--v1-only"},
		Env:       map[string]string{"CODEX_HOME": dir},
		Settings:  []byte(`{}`),
	}
	settings := executionuc.LaunchSettings{
		Initiator:      "default",
		Agent:          "worker",
		Depth:          1,
		IdleTTLSeconds: 60,
		ServerSettings: nil,
		ManagedAgent:   "",
		Role: config.Agent{
			MemoryScope:      memory.ScopeNone,
			MaxWaitSeconds:   mo.None[int](),
			Permissions:      config.Permissions{},
			InitialWorkflow:  mo.None[string](),
			Backend:          "codex",
			Description:      "",
			Model:            "gpt-5",
			Thinking:         "",
			Instructions:     "",
			InstructionsFile: "",
			Tools:            nil,
			ExcludeTools:     nil,
			Tags:             nil,
			IdleTTLSeconds:   0,
			Settings:         []byte(`{"mode":"workspace-write"}`),
		},
		Backend: backend,
	}

	// Arrange missing session forwarding for both the availability probes and subsequent launches.
	const registration = "[mcp_servers.subfleet]\ncommand = 'subfleet'\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.toml"), []byte(registration), 0o600))

	// Act and Assert that only the forwarding warning survives both rejected and unverified versions.
	require.NoError(t, os.WriteFile(versionFile, []byte("codex 0.135.0\n"), 0o600))
	lowAvail := svc.CheckAvailability(t.Context(), backend)
	require.ErrorContains(t, lowAvail.Failure, "below the minimum supported version 0.136.0")
	require.Contains(t, lowAvail.Warning, "SUBFLEET_SESSION_ID")

	require.NoError(t, os.WriteFile(versionFile, []byte("codex 0.173.0\n"), 0o600))
	warnAvail := svc.CheckAvailability(t.Context(), backend)
	require.NoError(t, warnAvail.Failure)
	require.Equal(t, "v1-rpc", warnAvail.HandlerID)
	require.Equal(t, lowAvail.Warning, warnAvail.Warning)

	// Assert ConfigDecoder validates via the newest route without executing a version probe.
	probeMarker := filepath.Join(dir, "codex-decoder-probed")
	probeBin := filepath.Join(dir, "codex-decoder-marker")
	require.NoError(
		t,
		testfs.WriteExecutable(probeBin, []byte(fmt.Sprintf("#!/bin/sh\ntouch %q\necho 0.200.0\n", probeMarker))),
	)
	decodedBackend, decOkErr := newConfigDecoderWithCompatibility(
		table,
	).DecodeBackend(fields.Fields{}, config.Backend{
		Driver:    "",
		Profile:   "",
		Bin:       probeBin,
		ExtraArgs: []string{"--model", "gpt-5"},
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

	// Act and Assert PrepareLaunch rejects --v1-only on 0.200.0 before any child spawns.
	require.NoError(t, os.WriteFile(versionFile, []byte("codex-cli 0.200.0\n"), 0o600))
	_, err = svc.PrepareLaunch(t.Context(), settings, dir)
	require.ErrorContains(t, err, "--v1-only")

	// Act by preparing launch on 0.172.0 with --v1-only, then upgrading to 0.200.0 where --v1-only is rejected.
	require.NoError(t, os.WriteFile(versionFile, []byte("codex-cli 0.172.0\n"), 0o600))
	prepared, err := svc.PrepareLaunch(t.Context(), settings, dir)
	require.NoError(t, err)
	require.Equal(t, "v1-rpc", prepared.HandlerID)

	require.NoError(t, os.WriteFile(versionFile, []byte("codex-cli 0.200.0\n"), 0o600))
	_, err = svc.PrepareResume(t.Context(), prepared, dir)
	require.ErrorContains(t, err, "--v1-only")

	// Act with compatible args on 0.172.0 then compatible cold-resume rebinding on 0.200.0.
	require.NoError(t, os.WriteFile(versionFile, []byte("codex-cli 0.172.0\n"), 0o600))
	settings.Backend.ExtraArgs = nil
	preparedV1, err := svc.PrepareLaunch(t.Context(), settings, dir)
	require.NoError(t, err)
	require.Equal(t, "v1-rpc", preparedV1.HandlerID)
	require.NoError(t, os.WriteFile(versionFile, []byte("codex-cli 0.200.0\n"), 0o600))
	resumedV2, err := svc.PrepareResume(t.Context(), preparedV1, dir)
	require.NoError(t, err)
	require.Equal(t, "v2-rpc", resumedV2.HandlerID)
	require.Equal(t, "0.200.0", resumedV2.InstalledVersion)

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
	drainCtx, stopDrain := context.WithCancel(t.Context())
	defer stopDrain()
	go func() {
		var coldChecks int
		for {
			select {
			case <-drainCtx.Done():
				return
			case ev := <-events:
				if ev.Ack == nil {
					continue
				}
				barriers <- ev
				switch ev.AttemptID {
				case 23:
					ev.Ack <- fault
				case 31:
					cancel()
					ev.Ack <- nil
				case 57:
					coldChecks++
					if coldChecks == 2 {
						ev.Ack <- fault
					} else {
						ev.Ack <- nil
					}
				case 51:
					ev.Ack <- executionuc.ErrStaleHandle
				default:
					ev.Ack <- nil
				}
			}
		}
	}()

	// Act by launching fresh (BackendID == "") so Submit invokes ops.acquire, ops.observe, and ops.answerRequest.
	req := executionuc.LaunchRequest{
		ID:           "sf-1",
		AttemptID:    17,
		Agent:        "worker",
		Depth:        1,
		Epoch:        1,
		PhysicalCWD:  dir,
		BackendID:    "",
		Observation:  "",
		SessionUsage: mo.None[execution.SessionUsage](),
	}
	rawHandle, err := svc.Launch(t.Context(), resumedV2, req, events)
	require.NoError(t, err)
	h := rawHandle.(*handle)
	t.Cleanup(func() { _ = h.Close() })

	require.NoError(t, h.Submit(t.Context(), executionuc.Input{
		Trailing:  nil,
		AttemptID: 17,
		Images:    nil,
		Text:      "hello",
		Context:   "",
	}, false))
	require.Eventually(t, func() bool {
		replyData, readErr := os.ReadFile(serverReplyFile)
		if readErr != nil || !strings.Contains(string(replyData), `"v2":"ok"`) {
			return false
		}
		mu.Lock()
		defer mu.Unlock()
		return slices.Contains(observedMethods, framing.ItemStarted) &&
			slices.Contains(observedMethods, framing.TurnCompleted)
	}, 15*time.Second, 10*time.Millisecond)

	_, err = h.Interrupt(t.Context())
	require.NoError(t, err)
	require.Equal(t, int32(1), acquireCalls.Load())
	require.Equal(t, int32(1), submitCalls.Load())
	require.Equal(t, int32(1), answerCalls.Load())
	require.Equal(t, int32(1), interruptCalls.Load())
	initData, readInitErr := os.ReadFile(initFile)
	require.NoError(t, readInitErr)
	require.Contains(t, string(initData), `"version":"`+clientVersion+`"`)

	// Assert startup and initial dispatch use the acquiring attempt.
	expect(17, executionuc.PrepareEffect, executionuc.PrepareEffect, executionuc.BackendSessionBound,
		executionuc.InputSent, executionuc.TurnAccepted)

	// Act on the warm handle with a denied commit, cancellation at ACK and a new active turn.
	submit := func(ctx context.Context, id int64, prompt string) error {
		return h.Submit(ctx, executionuc.Input{
			Trailing:  nil,
			AttemptID: id,
			Images:    nil,
			Text:      prompt,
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
	expect(47, executionuc.InputSent, executionuc.TurnAccepted)
	wire, readErr := os.ReadFile(filepath.Join(dir, "received"))
	require.NoError(t, readErr)
	require.NotContains(t, string(wire), "denied")
	require.NotContains(t, string(wire), "canceled")
	require.Equal(t, 4, strings.Count(string(wire), `"method":"turn/`))
	for _, prompt := range []string{"hello", "hold", "refuse", "redirect"} {
		require.Equal(t, 1, strings.Count(string(wire), prompt))
	}

	for _, text := range []string{"internal", "malformed", "contradiction"} {
		// Arrange a fresh active turn since uncertain steering fences the handle.
		peer, launchErr := svc.Launch(t.Context(), resumedV2, req, events)
		require.NoError(t, launchErr)
		input := executionuc.Input{
			Trailing:  nil,
			AttemptID: 17,
			Text:      "hold",
			Images:    nil,
			Context:   "",
		}
		require.NoError(t, peer.Submit(t.Context(), input, false))
		expect(17, executionuc.PrepareEffect, executionuc.PrepareEffect, executionuc.BackendSessionBound,
			executionuc.InputSent, executionuc.TurnAccepted)
		// Act on a native steering error, with contradictory delivery evidence in the last case.
		input.AttemptID, input.Text = 48, text
		steerErr := peer.Submit(t.Context(), input, true)
		require.NoError(t, peer.Close())
		// Assert none is evidence of a definite refusal or a successful transfer.
		require.Error(t, steerErr)
		require.NotErrorAs(t, steerErr, &refusal)
		expect(48, executionuc.InputSent, executionuc.SubmissionRejected)
	}

	// Act and Assert a stale launch never returns a spawned process.
	stale := req
	stale.AttemptID = 51
	denied, denyErr := svc.Launch(t.Context(), resumedV2, stale, events)
	require.ErrorIs(t, denyErr, executionuc.ErrStaleHandle)
	require.Nil(t, denied)
	expect(51, executionuc.PrepareEffect)

	// Arrange a cold process whose first thread acquisition is denied after initialization.
	cold := req
	cold.AttemptID, cold.BackendID = 57, "thread-v2"
	reopened, err := svc.Launch(t.Context(), resumedV2, cold, events)
	require.NoError(t, err)
	t.Cleanup(func() { _ = reopened.Close() })
	// Act with a denied resume, then synchronize with the same peer via a permitted resume.
	require.ErrorIs(t, reopened.ConfirmResume(t.Context(), cold), fault)
	require.NoError(t, reopened.ConfirmResume(t.Context(), cold))
	// Assert only the permitted request reached the peer.
	expect(57, executionuc.PrepareEffect, executionuc.PrepareEffect, executionuc.PrepareEffect)
	wire, readErr = os.ReadFile(filepath.Join(dir, "received"))
	require.NoError(t, readErr)
	require.Equal(t, 1, strings.Count(string(wire), `"method":"thread/resume"`))

	// Act and Assert ValidateSaved and Launch reject invalid extra_args before spawning any child process.
	spawnMarker := filepath.Join(dir, "codex-spawned-bad")
	badBin := filepath.Join(dir, "codex-bad-marker")
	require.NoError(t, testfs.WriteExecutable(badBin, []byte(fmt.Sprintf("#!/bin/sh\ntouch %q\n", spawnMarker))))
	badSnap, err := json.Marshal(launch.Snapshot{
		Executable:   badBin,
		ExtraArgs:    []string{"--v1-only"},
		Env:          nil,
		Mode:         launch.WorkspaceWrite,
		Model:        "",
		Effort:       "",
		Instructions: "",
	})
	require.NoError(t, err)
	resumedV2.Snapshot = badSnap
	require.ErrorContains(t, svc.ValidateSaved(resumedV2), "--v1-only")
	_, launchErr := svc.Launch(t.Context(), resumedV2, req, events)
	require.ErrorContains(t, launchErr, "--v1-only")
	_, statErr := os.Stat(spawnMarker)
	require.ErrorIs(t, statErr, os.ErrNotExist)

	resumedV2.HandlerID = "removed-rpc"
	require.EqualError(
		t,
		svc.ValidateSaved(resumedV2),
		`unsupported saved handler "removed-rpc" for CLI version "0.200.0"`,
	)
}

// TestLaunchMissingExecutableReturnsUntypedNilHandle verifies a failed spawn returns an untyped nil handle.
func TestLaunchMissingExecutableReturnsUntypedNilHandle(t *testing.T) {
	t.Parallel()
	// Arrange a runnable Codex fixture, prepare a launch, and then remove the executable before Launch.
	dir := t.TempDir()
	bin := filepath.Join(dir, "codex-ephemeral")
	require.NoError(t, testfs.WriteExecutable(bin, []byte("#!/bin/sh\necho 'codex-cli 0.179.0'\n")))
	svc := New("test")
	prepared, err := svc.PrepareLaunch(t.Context(), executionuc.LaunchSettings{
		Initiator: "default",
		Agent:     "worker",
		Depth:     0,
		Backend: config.Backend{
			Driver:    "",
			Profile:   "",
			Bin:       bin,
			ExtraArgs: nil,
			Env:       nil,
			Settings:  []byte(`{}`),
		},
		Role: config.Agent{
			MemoryScope:      memory.ScopeNone,
			MaxWaitSeconds:   mo.None[int](),
			Permissions:      config.Permissions{},
			InitialWorkflow:  mo.None[string](),
			Backend:          "",
			Description:      "",
			Model:            "",
			Thinking:         "",
			Tools:            nil,
			ExcludeTools:     nil,
			Tags:             nil,
			IdleTTLSeconds:   0,
			Instructions:     "",
			InstructionsFile: "",
			Settings:         []byte(`{}`),
		},
		IdleTTLSeconds: 0,
		ServerSettings: nil,
		ManagedAgent:   "",
	}, dir)
	require.NoError(t, err)
	require.NoError(t, os.Remove(bin))

	// Act by launching against the removed executable.
	events := make(chan executionuc.DriverEvent, 4)
	go func() {
		select {
		case ev := <-events:
			ev.Ack <- nil
		case <-t.Context().Done():
		}
	}()
	handle, launchErr := svc.Launch(t.Context(), prepared, executionuc.LaunchRequest{
		ID:           "sf-missing",
		AttemptID:    61,
		Agent:        "worker",
		Depth:        0,
		Epoch:        1,
		PhysicalCWD:  dir,
		BackendID:    "",
		Observation:  "",
		SessionUsage: mo.None[execution.SessionUsage](),
	}, events)

	// Assert Launch returns an error and an untyped nil executionuc.AgentHandle interface.
	require.Error(t, launchErr)
	var wantNil executionuc.AgentHandle
	require.Equal(t, wantNil, handle)
}
